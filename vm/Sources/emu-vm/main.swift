// emu-vm: runs one macOS VM on Virtualization.framework for emu's VM driver (docs/design-vm-driver.md 4.1).
// `emu-vm help` lists the commands. The logic that needs no VM is in EmuVMCore, where the tests cover it.
import AppKit
import EmuVMCore
import Foundation
import Virtualization

func die(_ msg: String, _ code: Int32 = ExitCode.error) -> Never {
    log(msg)
    exit(code)
}

func elapsed(_ since: Date) -> String { String(format: "%.1fs", Date().timeIntervalSince(since)) }

struct VMBundle {
    let url: URL
    init(_ path: String) { url = URL(fileURLWithPath: path) }
    var hardwareModel: URL { url.appendingPathComponent("HardwareModel.bin") }
    var machineID: URL { url.appendingPathComponent("MachineIdentifier.bin") }
    var aux: URL { url.appendingPathComponent("AuxiliaryStorage") }
    var disk: URL { url.appendingPathComponent("Disk.img") }
    var mac: URL { url.appendingPathComponent("MACAddress.txt") }
    var lock: URL { url.appendingPathComponent("lock") }

    /// A fresh machine identifier, and the given MAC or a random locally administered one.
    func writeIdentity(mac fixed: String? = nil) throws {
        try VZMacMachineIdentifier().dataRepresentation.write(to: machineID)
        let m = fixed ?? VZMACAddress.randomLocallyAdministered().string
        try m.write(to: mac, atomically: true, encoding: .utf8)
    }

    func macAddress() throws -> VZMACAddress {
        let s = try String(contentsOf: mac, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)
        guard let m = VZMACAddress(string: s) else { throw Failure("bad MAC address \(s) in \(mac.path)") }
        return m
    }
}

struct Failure: Error, CustomStringConvertible {
    let description: String
    init(_ d: String) { description = d }
}

func configuration(_ b: VMBundle, cpus: Int, memGB: UInt64, shares: [Share] = [],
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
    c.storageDevices = [VZVirtioBlockDeviceConfiguration(attachment: try VZDiskImageStorageDeviceAttachment(url: b.disk, readOnly: false))]
    let net = VZVirtioNetworkDeviceConfiguration()
    net.attachment = VZNATNetworkDeviceAttachment()
    net.macAddress = try b.macAddress()
    c.networkDevices = [net]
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
                try req.hardwareModel.dataRepresentation.write(to: b.hardwareModel)
                try b.writeIdentity()
                _ = try VZMacAuxiliaryStorage(creatingStorageAt: b.aux, hardwareModel: req.hardwareModel, options: [])
                FileManager.default.createFile(atPath: b.disk.path, contents: nil, attributes: [.posixPermissions: 0o600])
                try restrictBundle(b.url)
                let disk = try FileHandle(forWritingTo: b.disk)
                try disk.truncate(atOffset: o.diskGB << 30)
                try disk.close()
                let cpus = max(o.cpus ?? 0, req.minimumSupportedCPUCount)
                let memGB = max(o.memGB ?? 0, (req.minimumSupportedMemorySize + (1 << 30) - 1) >> 30)
                let vm = VZVirtualMachine(configuration: try configuration(b, cpus: cpus, memGB: memGB))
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
                log("installing macOS \(image.operatingSystemVersion.majorVersion).\(image.operatingSystemVersion.minorVersion) build \(image.buildVersion) into \(b.url.path) (\(cpus) vCPU, \(memGB) GB, \(o.diskGB) GB disk)")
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
                        if let e { log("stopping the VM after install: \(e)") }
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

func clone(_ o: CloneOptions) -> Never {
    let src = VMBundle(o.golden), dst = VMBundle(o.session)
    let start = Date()
    let stages: CloneStages
    do {
        // On APFS copyItem clones (clonefile), so this costs metadata only until the session writes.
        let t0 = monotonicNS()
        try FileManager.default.copyItem(at: src.url, to: dst.url)
        let t1 = monotonicNS()
        try dst.writeIdentity(mac: o.mac)
        let t2 = monotonicNS()
        try restrictBundle(dst.url)
        stages = CloneStages(copy: t1 - t0, identity: t2 - t1, restrict: monotonicNS() - t2)
    } catch {
        die("\(error)")
    }
    log("cloned \(src.url.path) to \(dst.url.path) in \(elapsed(start))")
    log(stages.line)
    exit(0)
}

final class Delegate: NSObject, VZVirtualMachineDelegate {
    let controller: Controller
    init(_ c: Controller) { controller = c }
    func guestDidStop(_ vm: VZVirtualMachine) { controller.guestStopped() }
    func virtualMachine(_ vm: VZVirtualMachine, didStopWithError error: Error) { controller.failed(error) }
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
    do { _ = try lockFile(b.lock.path) } catch { die("\(error)") }
    if let trip = check(o.limits, now: Date().timeIntervalSince1970, free: volumeFree(b.url.path)) {
        die("not starting: \(trip.message(o.limits))", trip.exitCode)
    }

    let configStart = monotonicNS()
    let vm: VZVirtualMachine
    let mac: String
    do {
        vm = VZVirtualMachine(configuration: try configuration(b, cpus: o.cpus, memGB: o.memGB, shares: o.shares,
                                                               saveRestore: o.save != nil || o.restore != nil))
        mac = try b.macAddress().string
    } catch {
        die("\(error)")
    }
    let configNS = monotonicNS() - configStart
    let controller = Controller(machine: VZMachine(vm), limits: o.limits,
                                after: { delay, f in DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: f) },
                                finish: { exit($0) }, log: log)
    let delegate = Delegate(controller)
    vm.delegate = delegate
    let path = b.url.path
    keepAlive += [vm, delegate] + watchHost(controller, parent: parent, volume: path)

    if let save = o.save {
        let url = URL(fileURLWithPath: save)
        keepAlive.append(onSignal(SIGUSR1) {
            guard controller.takeOver() else { return }
            let t = Date()
            vm.pause { r in
                if case .failure(let e) = r {
                    log("pause: \(e)")
                    return controller.end(ExitCode.error)
                }
                vm.saveMachineStateTo(url: url) { e in
                    if let e {
                        log("save: \(e)")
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
        print(startLine(pid: getpid(), mac: mac, bundle: path, stages: stages))
        fflush(stdout)
        log("\(what) in \(elapsed(start))")
    }
    let callStart = monotonicNS()
    if let restore = o.restore {
        vm.restoreMachineStateFrom(url: URL(fileURLWithPath: restore)) { e in
            if let e { die("restore: \(e)") }
            vm.resume { r in
                if case .failure(let e) = r { die("resume: \(e)") }
                started("restored and resumed")
            }
        }
    } else {
        var attempts = 0
        func startVM() {
            vm.start { r in
                if case .failure(let e) = r {
                    attempts += 1
                    if attempts <= 5 && isAuxiliaryStorageBusy(e) {
                        if attempts == 1 { log("start: auxiliary storage still locked; retrying") }
                        return DispatchQueue.main.asyncAfter(deadline: .now() + 1) { startVM() }
                    }
                    die("start: \(e)")
                }
                started("started")
            }
        }
        startVM()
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
    window.makeKeyAndOrderFront(nil)
    keepAlive += [view, window]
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
case .clone(let o): clone(o)
case .run(let o): run(o)
}
