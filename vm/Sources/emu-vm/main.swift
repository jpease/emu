// emu-vm: runs one macOS or Linux VM on Virtualization.framework for emu's VM driver (docs/design/vm-driver.md 4.1).
// `emu-vm help` lists the commands. The logic that needs no VM is in EmuVMCore, where the tests cover it.
import AppKit
import EmuVMCore
import Foundation
import Virtualization

func die(_ msg: String, _ code: Int32 = ExitCode.error) -> Never {
    log("error: \(msg)")
    exit(code)
}

func elapsed(_ since: Date) -> String { String(format: "%.1fs", Date().timeIntervalSince(since)) }

extension VMBundle {
    func macAddress() throws -> VZMACAddress {
        let s = try String(contentsOf: mac, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)
        guard let m = VZMACAddress(string: s) else { throw Failure("bad MAC address \(s) in \(mac.path)") }
        return m
    }
}

/// A fresh machine identifier of the platform's kind.
func newMachineID(_ p: Platform) -> Data {
    switch p {
    case .macOS: return VZMacMachineIdentifier().dataRepresentation
    case .linux: return VZGenericMachineIdentifier().dataRepresentation
    }
}

func randomMAC() -> String { VZMACAddress.randomLocallyAdministered().string }

struct Failure: Error, CustomStringConvertible {
    let description: String
    init(_ d: String) { description = d }
}

/// A macOS guest's network: NAT with the bundle's fixed MAC.
func network(_ b: VMBundle) throws -> VZVirtioNetworkDeviceConfiguration {
    let net = VZVirtioNetworkDeviceConfiguration()
    net.attachment = VZNATNetworkDeviceAttachment()
    net.macAddress = try b.macAddress()
    return net
}

/// A virtio-blk disk attached as `platform`'s `diskAttachmentMode` says (DECISIONS D-500).
func disk(_ url: URL, readOnly: Bool = false, platform: Platform) throws -> VZVirtioBlockDeviceConfiguration {
    let attachment: VZDiskImageStorageDeviceAttachment
    switch platform.diskAttachmentMode {
    case .frameworkDefault:
        attachment = try VZDiskImageStorageDeviceAttachment(url: url, readOnly: readOnly)
    case .cachedFullSync:
        attachment = try VZDiskImageStorageDeviceAttachment(url: url, readOnly: readOnly, cachingMode: .cached,
                                                            synchronizationMode: .full)
    }
    return VZVirtioBlockDeviceConfiguration(attachment: attachment)
}

func macConfiguration(_ b: VMBundle, cpus: Int, memGB: UInt64, shares: [Share] = [],
                      saveRestore: Bool = false) throws -> VZVirtualMachineConfiguration {
    let platform = VZMacPlatformConfiguration()
    guard let hw = VZMacHardwareModel(dataRepresentation: try Data(contentsOf: b.hardwareModel)) else {
        throw Failure("unreadable hardware model in \(b.url.path)")
    }
    guard hw.isSupported else { throw Failure("this host cannot run the bundle's hardware model") }
    guard let id = VZMacMachineIdentifier(dataRepresentation: try Data(contentsOf: b.machineID)) else {
        throw Failure("unreadable machine identifier in \(b.url.path)")
    }
    platform.hardwareModel = hw
    platform.machineIdentifier = id
    platform.auxiliaryStorage = VZMacAuxiliaryStorage(url: b.aux)

    let c = VZVirtualMachineConfiguration()
    c.platform = platform
    c.bootLoader = VZMacOSBootLoader()
    c.cpuCount = cpus
    c.memorySize = memGB << 30
    let graphics = VZMacGraphicsDeviceConfiguration()
    graphics.displays = [VZMacGraphicsDisplayConfiguration(widthInPixels: 1920, heightInPixels: 1200, pixelsPerInch: 80)]
    c.graphicsDevices = [graphics]
    c.storageDevices = [try disk(b.disk, platform: .macOS)]
    c.networkDevices = [try network(b)]
    c.keyboards = [VZMacKeyboardConfiguration()]
    c.pointingDevices = [VZMacTrackpadConfiguration()]
    c.entropyDevices = [VZVirtioEntropyDeviceConfiguration()]
    c.directorySharingDevices = try shares.map { s in
        do { try VZVirtioFileSystemDeviceConfiguration.validateTag(s.tag) } catch { throw Failure("share tag \(s.tag): \(error)") }
        let fs = VZVirtioFileSystemDeviceConfiguration(tag: s.tag)
        fs.share = VZSingleDirectoryShare(directory: VZSharedDirectory(url: URL(fileURLWithPath: s.path), readOnly: s.readOnly))
        return fs
    }
    try c.validate()
    if saveRestore { try c.validateSaveRestoreSupport() }
    return c
}

/// An arm64 Linux guest on the generic platform: EFI boot with the bundle's variable store from its raw disk, the
/// NoCloud seed read-only when `seed` is set, entropy, a memory balloon, a virtio socket device when `vsock` is set
/// (ssh's only way in, D-565), and the virtio console written to `console` when given (output only). No network device,
/// so the guest has no route out whatever runs in it; no shares, graphics, keyboard or pointer.
func linuxConfiguration(_ b: VMBundle, cpus: Int, memGB: UInt64, seed: Bool, vsock: Bool, console: FileHandle?,
                        saveRestore: Bool = false) throws -> VZVirtualMachineConfiguration {
    let platform = VZGenericPlatformConfiguration()
    guard let id = VZGenericMachineIdentifier(dataRepresentation: try Data(contentsOf: b.machineID)) else {
        throw Failure("unreadable machine identifier in \(b.url.path)")
    }
    platform.machineIdentifier = id
    let boot = VZEFIBootLoader()
    boot.variableStore = VZEFIVariableStore(url: b.efiStore)

    let c = VZVirtualMachineConfiguration()
    c.platform = platform
    c.bootLoader = boot
    c.cpuCount = cpus
    c.memorySize = memGB << 30
    c.storageDevices = [try disk(b.disk, platform: .linux)]
        + (seed ? [try disk(b.seed, readOnly: true, platform: .linux)] : [])
    if vsock { c.socketDevices = [VZVirtioSocketDeviceConfiguration()] }
    c.entropyDevices = [VZVirtioEntropyDeviceConfiguration()]
    c.memoryBalloonDevices = [VZVirtioTraditionalMemoryBalloonDeviceConfiguration()]
    if let console {
        let serial = VZVirtioConsoleDeviceSerialPortConfiguration()
        serial.attachment = VZFileHandleSerialPortAttachment(fileHandleForReading: nil, fileHandleForWriting: console)
        c.serialPorts = [serial]
    }
    try c.validate()
    if saveRestore { try c.validateSaveRestoreSupport() }
    return c
}

// The guest provisioning API came with the macOS 27 SDK. Virtualization is version 308 in the 27.3 SDK and 259 in the
// 26.5 one. The compiler's version would not do: a new compiler can build against an older SDK.
#if canImport(Virtualization, _version: 260)
let builtWithProvisioning = true

/// Start options that have the guest's Setup Assistant make the administrator `user`, with Remote Login on, and log it in
/// to the desktop at every boot when `autoLogin` is set.
func provisioningOptions(user: String, password: String, autoLogin: Bool) throws -> VZMacOSVirtualMachineStartOptions {
    guard #available(macOS 27, *) else { throw Failure("--provision needs macOS 27 on the host") }
    let account = VZMacGuestProvisioningOptions()
    account.fullName = user
    account.username = user
    account.password = password
    account.logsInAutomatically = autoLogin
    account.enablesRemoteLogin = true
    let options = VZMacOSVirtualMachineStartOptions()
    try options.setGuestProvisioning(account)
    return options
}
#else
let builtWithProvisioning = false

func provisioningOptions(user: String, password: String, autoLogin: Bool) throws -> VZMacOSVirtualMachineStartOptions {
    throw Failure("--provision: this emu-vm was built without the macOS 27 SDK")
}
#endif

/// Why `run --provision` cannot set up the bundle at `path` (without one: any bundle), or nil when it can.
func provisioningProblem(_ path: String?) throws -> String? {
    let host = ProcessInfo.processInfo.operatingSystemVersion.majorVersion
    guard let path else { return EmuVMCore.provisioningProblem(built: builtWithProvisioning, host: host) }
    return try VMBundle(path).provisioningProblem(built: builtWithProvisioning, host: host)
}

func canProvision(_ path: String?) -> Never {
    do {
        print(try provisioningProblem(path).map { "no: \($0)" } ?? "yes")
    } catch {
        die("\(error)")
    }
    exit(0)
}

func ipswURL() -> Never {
    VZMacOSRestoreImage.fetchLatestSupported { result in
        switch result {
        case .success(let image):
            print(image.url.absoluteString)
            exit(0)
        case .failure(let error): die("fetching the restore image catalog: \(error)")
        }
    }
    dispatchMain()
}

var keepAlive: [AnyObject] = []

func install(_ o: InstallOptions) -> Never {
    let b = VMBundle(o.bundle)
    let ipsw = URL(fileURLWithPath: o.ipsw)
    if FileManager.default.fileExists(atPath: b.url.path) { die("\(b.url.path) exists") }
    VZMacOSRestoreImage.load(from: ipsw) { result in
        DispatchQueue.main.async {
            do {
                let image = try result.get()
                guard let req = image.mostFeaturefulSupportedConfiguration else {
                    throw Failure("no configuration of \(ipsw.lastPathComponent) is supported on this host")
                }
                try FileManager.default.createDirectory(at: b.url, withIntermediateDirectories: true,
                                                        attributes: [.posixPermissions: 0o700])
                try b.writePlatform(.macOS)
                let os = image.operatingSystemVersion
                let version = "\(os.majorVersion).\(os.minorVersion).\(os.patchVersion)"
                try Data("\(version) \(image.buildVersion)\n".utf8).write(to: b.installedOS)
                try req.hardwareModel.dataRepresentation.write(to: b.hardwareModel)
                try b.writeIdentity(machineID: newMachineID(.macOS), mac: randomMAC())
                _ = try VZMacAuxiliaryStorage(creatingStorageAt: b.aux, hardwareModel: req.hardwareModel, options: [])
                FileManager.default.createFile(atPath: b.disk.path, contents: nil, attributes: [.posixPermissions: 0o600])
                try restrictBundle(b.url)
                let disk = try FileHandle(forWritingTo: b.disk)
                try disk.truncate(atOffset: o.diskGB << 30)
                try disk.close()
                let cpus = max(o.cpus ?? 0, req.minimumSupportedCPUCount)
                let memGB = max(o.memGB ?? 0, (req.minimumSupportedMemorySize + (1 << 30) - 1) >> 30)
                let vm = VZVirtualMachine(configuration: try macConfiguration(b, cpus: cpus, memGB: memGB))
                let installer = VZMacOSInstaller(virtualMachine: vm, restoringFromImageAt: ipsw)
                let start = Date()
                var last = -1
                let observer = installer.progress.observe(\.fractionCompleted) { p, _ in
                    let pct = Int(p.fractionCompleted * 100)
                    if pct / 5 != last / 5 {
                        last = pct
                        log("install \(pct)% (\(elapsed(start)))")
                    }
                }
                keepAlive = [vm, installer, observer]
                log("installing macOS \(version) build \(image.buildVersion) into \(b.url.path) (\(cpus) vCPU, \(memGB) GB, \(o.diskGB) GB disk)")
                installer.install { r in
                    if case .failure(let e) = r { die("install failed after \(elapsed(start)): \(e)") }
                    log("installed in \(elapsed(start))")
                    // The VM outlives the installer. Stop it and wait, so the framework releases the bundle's
                    // auxiliary storage before the next emu-vm opens the bundle. The install has succeeded either way.
                    var done = false
                    let finish = {
                        if done { return }
                        done = true
                        exit(0)
                    }
                    DispatchQueue.main.asyncAfter(deadline: .now() + 10) {
                        log("stopping the VM after install timed out (state \(vm.state.rawValue))")
                        finish()
                    }
                    guard vm.canStop else {
                        log("VM state \(vm.state.rawValue) after install; not stopping")
                        return finish()
                    }
                    vm.stop { e in
                        if let e { log("warning: stopping the VM after install: \(e)") }
                        // The service releases the lock a moment after the stop completes.
                        DispatchQueue.main.asyncAfter(deadline: .now() + 1) { finish() }
                    }
                }
            } catch {
                die("\(error)")
            }
        }
    }
    dispatchMain()
}

func linuxCreate(_ o: LinuxCreateOptions) -> Never {
    let start = Date()
    do {
        try createLinuxBundle(o, machineID: newMachineID(.linux)) { url in
            _ = try VZEFIVariableStore(creatingVariableStoreAt: url, options: [])
        }
    } catch {
        die("\(error)")
    }
    log("created Linux bundle \(o.bundle) in \(elapsed(start))")
    exit(0)
}

func clone(_ o: CloneOptions) -> Never {
    let src = VMBundle(o.golden), dst = VMBundle(o.session)
    let start = Date()
    let stages: CloneStages
    do {
        stages = try cloneBundle(src, to: dst, mac: o.mac, randomMAC: randomMAC, newMachineID: newMachineID)
    } catch let e as UsageError {
        die("\(e)", ExitCode.usage)
    } catch {
        die("\(error)")
    }
    log("cloned \(src.url.path) to \(dst.url.path) in \(elapsed(start))")
    log(stages.line)
    exit(0)
}

final class Delegate: NSObject, VZVirtualMachineDelegate {
    let controller: Controller
    /// Runs when the guest has shut down, before the controller hears of it.
    let onGuestStop: () -> Void
    init(_ c: Controller, onGuestStop: @escaping () -> Void) { (controller, self.onGuestStop) = (c, onGuestStop) }
    func guestDidStop(_ vm: VZVirtualMachine) {
        onGuestStop()
        controller.guestStopped()
    }
    func virtualMachine(_ vm: VZVirtualMachine, didStopWithError error: Error) { controller.failed(error) }
}

/// Closing the window of `run --gui` ends the VM as a signal does: nobody can see or reach the guest's desktop again.
final class WindowCloser: NSObject, NSWindowDelegate {
    let controller: Controller
    init(_ c: Controller) { controller = c }
    func windowWillClose(_ note: Notification) { controller.signal("the window was closed") }
}

/// VZVirtualMachine as the Controller drives it. Pause and stop report an error rather than call into the framework
/// in a state that does not allow them.
final class VZMachine: Machine {
    let vm: VZVirtualMachine
    init(_ vm: VZVirtualMachine) { self.vm = vm }
    var canRequestStop: Bool { vm.canRequestStop }
    func requestStop() throws { try vm.requestStop() }
    func pause(_ done: @escaping (Error?) -> Void) {
        guard vm.canPause else { return done(Failure("the VM cannot be paused in its current state")) }
        vm.pause { r in
            if case .failure(let e) = r { done(e) } else { done(nil) }
        }
    }
    func stop(_ done: @escaping (Error?) -> Void) {
        guard vm.canStop else { return done(Failure("the VM cannot be stopped in its current state")) }
        vm.stop(completionHandler: done)
    }
}

/// Sends the guest's console through a pipe into a capped ConsoleLog. Returns the pipe's write end for the serial
/// port; the reader runs on the handle's own queue.
func consolePipe(_ path: String, cap: UInt64) throws -> FileHandle {
    let console = try ConsoleLog(path: path, cap: cap, log: log)
    let pipe = Pipe()
    pipe.fileHandleForReading.readabilityHandler = { h in
        let d = h.availableData
        if d.isEmpty { h.readabilityHandler = nil } else { console.write(d) }
    }
    keepAlive += [console, pipe]
    return pipe.fileHandleForWriting
}

/// Serves `path` with connections to the sshd of vm's guest.
func serveSSH(_ vm: VZVirtualMachine, at path: String) throws -> SSHSocket {
    try SSHSocket(path: path) { done in
        guard vm.state == .running, let device = vm.socketDevices.first as? VZVirtioSocketDevice else {
            return done(.failure(Failure("the VM is not running")))
        }
        device.connect(toPort: guestSSHPort) { r in
            done(r.map { c in GuestConnection(fd: c.fileDescriptor, close: c.close) })
        }
    }
}

func run(_ o: RunOptions) -> Never {
    // The checks that need no VM come first, so a refused run never touches the framework. The slot descriptor is
    // checked before emu-vm opens a file of its own, which could otherwise take its number.
    guard let parent = prepareRun() else { die("the parent process has already exited", ExitCode.parentExited) }
    if let fd = o.slotFD {
        do { try holdInherited(fd) } catch { die("\(error)") }
    }
    let b = VMBundle(o.bundle)
    var isDir: ObjCBool = false
    guard FileManager.default.fileExists(atPath: b.url.path, isDirectory: &isDir), isDir.boolValue else {
        die("\(b.url.path) is not a VM bundle")
    }
    let platform: Platform
    do {
        platform = try b.platform()
        try checkPlatformFlags(o, platform)
    } catch let e as UsageError {
        die("\(e)", ExitCode.usage)
    } catch {
        die("\(error)")
    }
    var provisioning: VZMacOSVirtualMachineStartOptions?
    if let user = o.provision {
        do {
            if let problem = try provisioningProblem(o.bundle) { die("--provision: \(problem)") }
            guard let password = readLine(strippingNewline: true), !password.isEmpty else {
                die("--provision needs the account's password on standard input", ExitCode.usage)
            }
            provisioning = try provisioningOptions(user: user, password: password, autoLogin: o.autoLogin)
        } catch {
            die("--provision: \(error)")
        }
    }
    do { _ = try lockFile(b.lock.path) } catch { die("\(error)") }
    if let trip = check(o.limits, now: Date().timeIntervalSince1970, free: volumeFree(b.url.path)) {
        die("not starting: \(trip.message(o.limits))", trip.exitCode)
    }

    let configStart = monotonicNS()
    let vm: VZVirtualMachine
    let mac: String?
    let seeded = platform == .linux && FileManager.default.fileExists(atPath: b.seed.path)
    do {
        let saveRestore = o.save != nil || o.restore != nil
        switch platform {
        case .macOS:
            vm = VZVirtualMachine(configuration: try macConfiguration(b, cpus: o.cpus, memGB: o.memGB, shares: o.shares,
                                                                      saveRestore: saveRestore))
            mac = try b.macAddress().string
        case .linux:
            let console = try o.console.map { try consolePipe($0, cap: o.consoleMax) }
            vm = VZVirtualMachine(configuration: try linuxConfiguration(b, cpus: o.cpus, memGB: o.memGB, seed: seeded,
                                                                        vsock: o.sshSocket != nil, console: console,
                                                                        saveRestore: saveRestore))
            mac = nil
        }
        if let path = o.sshSocket { keepAlive.append(try serveSSH(vm, at: path)) }
    } catch {
        die("\(error)")
    }
    let configNS = monotonicNS() - configStart
    let after = { (delay: TimeInterval, f: @escaping () -> Void) in
        DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: f)
    }
    let controller = Controller(machine: VZMachine(vm), limits: o.limits, after: after, finish: { exit($0) }, log: log)
    // The seed is for the first boot only: once the guest has shut down by itself, it is deleted (D-384).
    let delegate = Delegate(controller) {
        guard removesSeed(seeded: seeded, controller.stopCause) else {
            if seeded { log("kept the NoCloud seed: the guest did not shut down by itself") }
            return
        }
        do {
            try FileManager.default.removeItem(at: b.seed)
            log("removed the NoCloud seed \(b.seed.path)")
        } catch {
                log("warning: removing the NoCloud seed: \(error)")
        }
    }
    vm.delegate = delegate
    let path = b.url.path
    keepAlive += [vm, delegate] + watchHost(controller, parent: parent, volume: path)

    if let file = o.balloon {
        let balloon = BalloonControl(path: file, min: VZVirtualMachineConfiguration.minimumAllowedMemorySize,
                                     max: o.memGB << 30, set: { target in
            guard vm.state == .running,
                  let device = vm.memoryBalloonDevices.first as? VZVirtioTraditionalMemoryBalloonDevice else {
                throw Failure("the VM is not running")
            }
            device.targetVirtualMachineMemorySize = target
        }, log: log)
        keepAlive += [balloon, onSignal(SIGUSR2) { balloon.apply() }]
    }

    if let save = o.save {
        let url = URL(fileURLWithPath: save)
        keepAlive.append(onSignal(SIGUSR1) {
            guard controller.takeOver() else { return }
            let t = Date()
            vm.pause { r in
                if case .failure(let e) = r {
                    log("error: pause: \(e)")
                    return controller.end(ExitCode.error)
                }
                vm.saveMachineStateTo(url: url) { e in
                    if let e {
                        log("error: save: \(e)")
                        return controller.end(ExitCode.error)
                    }
                    log("saved state to \(url.path) in \(elapsed(t))")
                    controller.end(ExitCode.ok)
                }
            }
        } as AnyObject)
    }

    let start = Date()
    // Set once the start (or restore) call has returned; the callback runs on the main queue, after run's setup.
    var callEnd: UInt64 = 0, callNS: UInt64 = 0
    let started = { (what: String) in
        let stages = RunStages(config: configNS, call: callNS, callback: monotonicNS() - callEnd)
        print(startLine(pid: getpid(), mac: mac, bundle: path, platform: platform, stages: stages))
        fflush(stdout)
        log("\(what) in \(elapsed(start))")
    }
    let callStart = monotonicNS()
    if let restore = o.restore {
        retryWhileBusy("restore", after: after, log: log, attempt: { done in
            vm.restoreMachineStateFrom(url: URL(fileURLWithPath: restore), completionHandler: done)
        }, done: { e in
            if let e { die("restore: \(e)") }
            vm.resume { r in
                if case .failure(let e) = r { die("resume: \(e)") }
                started("restored and resumed")
            }
        })
    } else {
        retryWhileBusy("start", after: after, log: log, attempt: { done in
            if let provisioning { return vm.start(options: provisioning, completionHandler: done) }
            vm.start { r in
                if case .failure(let e) = r { done(e) } else { done(nil) }
            }
        }, done: { e in
            if let e { die("start: \(e)") }
            started("started")
        })
    }
    callEnd = monotonicNS()
    callNS = callEnd - callStart

    guard o.gui else { dispatchMain() }
    let app = NSApplication.shared
    app.setActivationPolicy(.regular)
    let view = VZVirtualMachineView()
    view.virtualMachine = vm
    view.capturesSystemKeys = true
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1280, height: 800),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: false)
    window.title = "emu-vm: \(b.url.lastPathComponent)"
    window.contentView = view
    window.center()
    let closer = WindowCloser(controller)
    window.delegate = closer
    window.isReleasedWhenClosed = false
    window.makeKeyAndOrderFront(nil)
    keepAlive += [view, window, closer]
    app.activate(ignoringOtherApps: true)
    app.run()
    exit(0)
}

let command: Command
do {
    command = try parse(Array(CommandLine.arguments.dropFirst()))
} catch {
    die("\(error)", ExitCode.usage)
}
switch command {
case .help:
    print(usage, terminator: "")
    exit(0)
case .ipswURL: ipswURL()
case .install(let o): install(o)
case .linuxCreate(let o): linuxCreate(o)
case .clone(let o): clone(o)
case .run(let o): run(o)
case .canProvision(let path): canProvision(path)
case .sshConnect(let path):
    do { try sshConnect(path) } catch { die("ssh-connect: \(error)") }
    exit(0)
}
