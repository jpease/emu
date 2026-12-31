import Foundation

public struct HostError: Error, CustomStringConvertible {
    public let description: String
    public init(_ d: String) { description = d }
}

func errnoText(_ e: Int32 = errno) -> String { String(cString: strerror(e)) }

/// Writes "emu-vm: msg" to stderr, dropping a write that fails. stderr may be a pipe whose reader died with the
/// parent, and FileHandle.write raises an Objective-C exception on EPIPE, which aborts emu-vm (SIGABRT) before it
/// has stopped the guest.
public func log(_ msg: String) {
    var rest = Array("emu-vm: \(msg)\n".utf8)[...]
    while !rest.isEmpty {
        let n = rest.withUnsafeBytes { write(STDERR_FILENO, $0.baseAddress, $0.count) }
        if n < 0, errno == EINTR { continue }
        guard n > 0 else { return }
        rest = rest.dropFirst(n)
    }
}

/// Sets up `run`'s process before it opens a file or starts the VM. Returns the parent's pid, read before anything
/// else so that a parent dying meanwhile is the one watched, or nil when the parent has already exited.
///
/// Unless emu-vm already leads its process group (an interactive shell's job, or a launcher that set Setpgid or
/// Setsid), it moves to a session of its own. Signals sent to the parent's process group then reach the parent
/// only: a terminal's ^C or hangup, or a launcher that kills its job's group once the job's first process has died.
/// emu-vm stops the guest when the parent exits, instead of dying with the group and taking the VM down unstopped.
/// SIGPIPE and SIGHUP are ignored: stdout and stderr may be pipes that close when the parent dies, and a hangup is
/// left to the parent, whose exit stops the guest.
public func prepareRun() -> pid_t? {
    let parent = getppid()
    if getpgrp() != getpid() { _ = setsid() }
    signal(SIGPIPE, SIG_IGN)
    signal(SIGHUP, SIG_IGN)
    return parent == 1 ? nil : parent
}

/// Runs handler on queue for every delivery of sig, instead of the signal's default action: two signals that arrive
/// before the handler runs call it twice. Keep the source alive.
public func onSignal(_ sig: Int32, queue: DispatchQueue = .main,
                     _ handler: @escaping () -> Void) -> DispatchSourceSignal {
    signal(sig, SIG_IGN)
    let src = DispatchSource.makeSignalSource(signal: sig, queue: queue)
    src.setEventHandler { [unowned src] in
        for _ in 0..<max(src.data, 1) { handler() }
    }
    src.resume()
    return src
}

/// Opens path, creating it, and takes an exclusive flock without blocking. The returned descriptor is never closed
/// by emu-vm, so the lock lasts exactly as long as the process: the kernel drops it at exit, however that happens.
public func lockFile(_ path: String) throws -> Int32 {
    let fd = open(path, O_RDWR | O_CREAT | O_CLOEXEC, 0o600)
    guard fd >= 0 else { throw HostError("open \(path): \(errnoText())") }
    guard flock(fd, LOCK_EX | LOCK_NB) == 0 else {
        let e = errno
        close(fd)
        if e == EWOULDBLOCK { throw HostError("\(path) is locked: another process runs this bundle") }
        throw HostError("flock \(path): \(errnoText(e))")
    }
    return fd
}

/// Takes over a slot descriptor emu passed down (Go's ExtraFiles). flock locks belong to the open file description,
/// which emu and emu-vm share, so locking it again succeeds when emu holds the slot and fails when another process
/// does. Held open until exit, the slot stays taken until emu-vm has exited, even when emu died first.
public func holdInherited(_ fd: Int32) throws {
    var st = stat()
    guard fstat(fd, &st) == 0 else { throw HostError("--slot-fd \(fd): \(errnoText())") }
    guard st.st_mode & S_IFMT == S_IFREG else { throw HostError("--slot-fd \(fd) is not a regular file") }
    guard flock(fd, LOCK_EX | LOCK_NB) == 0 else {
        let e = errno
        if e == EWOULDBLOCK { throw HostError("--slot-fd \(fd): the slot is locked by another process") }
        throw HostError("flock --slot-fd \(fd): \(errnoText(e))")
    }
    _ = fcntl(fd, F_SETFD, FD_CLOEXEC)
}

/// The bytes unprivileged writers can still use on the volume holding path (as emu's sys.VolumeFree), or nil.
public func volumeFree(_ path: String) -> UInt64? {
    var st = statfs()
    guard statfs(path, &st) == 0 else { return nil }
    return UInt64(st.f_bavail) * UInt64(st.f_bsize)
}

/// Names the start line's format. It is written into every line and sits whole in the binary, so emu's drift check
/// can read it from the file and detect an emu-vm built with another format. Bump it with the line's fields,
/// together with `startLineProtocol` in internal/driver/vm/stages.go.
public let startProtocol = "emu-vm-start-line/4"

/// The monotonic clock stage durations and --deadline are counted on, in nanoseconds. Unlike Date it does not step
/// with the wall clock, and it stands still while the host sleeps (mach_absolute_time, as CLOCK_UPTIME_RAW). For the
/// durations it is the only reading: emu places them on its own clock.
public func monotonicNS() -> UInt64 { DispatchTime.now().uptimeNanoseconds }

/// The time `run` holds --deadline against, in epoch seconds: the time of day when it was made, plus the time the host
/// has been awake since. A sleep of the host does not count against the deadline, as it does not against emu's own
/// (DECISIONS D-800).
public struct AwakeClock {
    let start: Double
    let began: UInt64
    let awake: () -> UInt64

    public init(wall: () -> Double = { Date().timeIntervalSince1970 }, awake: @escaping () -> UInt64 = monotonicNS) {
        (start, began, self.awake) = (wall(), awake(), awake)
    }

    public func now() -> Double { start + Double(awake() - began) / 1e9 }
}

/// How long `run`'s stages took, in nanoseconds: building the configuration and the machine, the call that starts
/// (or restores) it, and the wait from that call's return to its completion callback. They run one after another.
public struct RunStages: Equatable {
    public var config: UInt64, call: UInt64, callback: UInt64
    public init(config: UInt64, call: UInt64, callback: UInt64) {
        (self.config, self.call, self.callback) = (config, call, callback)
    }
}

/// The line `run` prints on stdout once the VM runs; `platform` is the bundle's guest platform, and `mac` a macOS
/// guest's (a Linux guest has no network device).
public func startLine(pid: Int32, mac: String?, bundle: String, platform: Platform, stages: RunStages? = nil) -> String {
    struct Stages: Encodable { let callbackNS: UInt64, callNS: UInt64, configNS: UInt64 }
    struct Start: Encodable {
        let bundle: String, mac: String?, pid: Int32, platform: String, proto: String, stages: Stages?
    }
    let enc = JSONEncoder()
    enc.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
    enc.keyEncodingStrategy = .convertToSnakeCase
    let st = stages.map { Stages(callbackNS: $0.callback, callNS: $0.call, configNS: $0.config) }
    // Encoding plain fields cannot fail.
    let start = Start(bundle: bundle, mac: mac, pid: pid, platform: platform.rawValue, proto: startProtocol, stages: st)
    return String(decoding: try! enc.encode(start), as: UTF8.self)
}

/// How long `clone`'s stages took, in nanoseconds.
public struct CloneStages: Equatable {
    public var copy: UInt64, identity: UInt64, restrict: UInt64
    public init(copy: UInt64, identity: UInt64, restrict: UInt64) {
        (self.copy, self.identity, self.restrict) = (copy, identity, restrict)
    }

    /// The one stderr line `clone` prints, in the order the stages ran; emu reads it back.
    public var line: String { "clone stages copy_ns=\(copy) identity_ns=\(identity) restrict_ns=\(restrict)" }
}

/// Feeds a Controller from the host: the parent's exit, and a poll of the clock, the parent and the bundle's
/// volume. Everything runs on `queue`, the controller's queue.
public final class Supervisor {
    let sources: [DispatchSourceProtocol]

    /// `parentAlive` backs up the process source, which cannot report a parent that exited before it was armed.
    public init(controller: Controller, queue: DispatchQueue, parent: pid_t, parentAlive: @escaping () -> Bool,
                measure: @escaping () -> (now: Double, free: UInt64?), every interval: DispatchTimeInterval = .seconds(1)) {
        let parentExit = DispatchSource.makeProcessSource(identifier: parent, eventMask: .exit, queue: queue)
        parentExit.setEventHandler { controller.parentDied() }
        let timer = DispatchSource.makeTimerSource(queue: queue)
        timer.schedule(deadline: .now(), repeating: interval)
        timer.setEventHandler {
            if !parentAlive() { controller.parentDied() }
            let m = measure()
            controller.tick(now: m.now, free: m.free)
        }
        sources = [parentExit, timer]
        parentExit.resume()
        timer.resume()
    }

    deinit { sources.forEach { $0.cancel() } }
}

/// `run`'s watch from the host, on the main queue: SIGINT and SIGTERM, the exit of parent, clock (which --deadline is
/// held against) and the free space on the volume holding path. emu-vm and the tests' emu-vm-fake share it. Keep the
/// result alive.
public func watchHost(_ c: Controller, parent: pid_t, volume path: String, clock: AwakeClock) -> [AnyObject] {
    let supervisor = Supervisor(controller: c, queue: .main, parent: parent, parentAlive: { getppid() == parent },
                                measure: { (clock.now(), volumeFree(path)) })
    let signals = [(SIGINT, "SIGINT"), (SIGTERM, "SIGTERM")].map { sig, name in
        onSignal(sig) { c.signal(name) } as AnyObject
    }
    return [supervisor] + signals
}

/// Makes a VM bundle owner-only: 0700 directories and 0600 files, `url` itself included. Bundles hold the guest's disk
/// (its host key, the agent's login password), and a bundle made with the umask's modes would be readable by every
/// account on the host.
public func restrictBundle(_ url: URL) throws {
    let fm = FileManager.default
    var paths = [url.path]
    if let walk = fm.enumerator(atPath: url.path) {
        for case let rel as String in walk { paths.append(url.appendingPathComponent(rel).path) }
    }
    for p in paths {
        var isDir: ObjCBool = false
        guard fm.fileExists(atPath: p, isDirectory: &isDir) else { continue }
        try fm.setAttributes([.posixPermissions: isDir.boolValue ? 0o700 : 0o600], ofItemAtPath: p)
    }
}

/// Whether `error` is the framework failing to start or restore a VM because another process still holds the
/// bundle's platform storage: for macOS, VZErrorDomain "Failed to lock auxiliary storage" with an underlying POSIX
/// EAGAIN; for Linux, VZErrorDomain "The boot loader is invalid" with an underlying VZErrorDomain 50002 "The EFI
/// variable store is already in use", at any depth. The holder is the framework's XPC VM service, which releases the
/// storage a moment after the VM that held it has stopped, so a start right after an install, a save or a crashed
/// emu-vm can meet it. emu-vm has already taken the bundle's own lock by then, so no other live emu-vm is the holder.
/// Any other error is not transient.
public func isStorageBusy(_ error: Error) -> Bool {
    let e = error as NSError
    guard e.domain == "VZErrorDomain" else { return false }
    var under = e.userInfo[NSUnderlyingErrorKey] as? NSError
    while let u = under {
        if u.domain == NSPOSIXErrorDomain && u.code == Int(EAGAIN) { return true }
        if u.domain == "VZErrorDomain" && u.code == 50002 { return true }
        under = u.userInfo[NSUnderlyingErrorKey] as? NSError
    }
    return false
}

/// How many times `retryWhileBusy` tries again, one second apart. A restore right after a save met a busy EFI
/// variable store for longer than a start after an install meets a busy auxiliary storage.
public let busyRetries = 30

/// Runs attempt, and while it fails with `isStorageBusy` runs it again after a second, up to `busyRetries` times;
/// then calls done with the last result. `after` schedules on the caller's queue.
public func retryWhileBusy(_ what: String, after: @escaping (TimeInterval, @escaping () -> Void) -> Void,
                           log: @escaping (String) -> Void,
                           attempt: @escaping (@escaping (Error?) -> Void) -> Void,
                           done: @escaping (Error?) -> Void) {
    var retries = 0
    func go() {
        attempt { e in
            guard let e, isStorageBusy(e), retries < busyRetries else { return done(e) }
            retries += 1
            if retries == 1 { log("\(what): the bundle's platform storage is still in use; retrying") }
            after(1) { go() }
        }
    }
    go()
}
