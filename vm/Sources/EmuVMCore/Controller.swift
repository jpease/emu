import Foundation

/// emu-vm's exit statuses; `emu-vm help` documents them.
public enum ExitCode {
    public static let ok: Int32 = 0
    public static let error: Int32 = 1
    public static let usage: Int32 = 2
    public static let deadline: Int32 = 3
    public static let diskFloor: Int32 = 4
    public static let forced: Int32 = 5
    public static let parentExited: Int32 = 6
}

/// The caps `run` enforces itself, so they hold after the emu process that set them has died.
public struct Limits: Equatable {
    /// Epoch seconds. emu sets it to the session deadline plus the time an export may take. It is held against run's
    /// AwakeClock, so the time the host sleeps after run started does not count.
    public var deadline: Int64?
    /// Bytes that must stay free on the bundle's volume.
    public var minFree: UInt64?
    /// Seconds a requested guest shutdown may take before the stop is forced. A macOS guest with nobody logged in to
    /// its desktop ignores the request, so for emu's guests the stop is forced once this has passed.
    public var grace: TimeInterval = 30

    public init(deadline: Int64? = nil, minFree: UInt64? = nil, grace: TimeInterval = 30) {
        self.deadline = deadline
        self.minFree = minFree
        self.grace = grace
    }
}

/// A cap that has tripped. Either one pauses the VM at once, then stops it.
public enum Trip: Equatable {
    case deadline
    case diskFloor(free: UInt64)

    public var exitCode: Int32 {
        switch self {
        case .deadline: return ExitCode.deadline
        case .diskFloor: return ExitCode.diskFloor
        }
    }

    public func message(_ l: Limits) -> String {
        switch self {
        case .deadline: return "the deadline (\(l.deadline ?? 0)) has passed"
        case .diskFloor(let free):
            return "the bundle's volume has \(gib(free)) free, below --min-free \(gib(l.minFree ?? 0))"
        }
    }
}

/// Which cap, if any, has tripped at `now` (epoch seconds, as AwakeClock gives them) with `free` bytes on the bundle's
/// volume (nil: the measurement failed, which never trips). The deadline wins when both have.
public func check(_ l: Limits, now: Double, free: UInt64?) -> Trip? {
    if let d = l.deadline, now >= Double(d) { return .deadline }
    if let floor = l.minFree, let free, free < floor { return .diskFloor(free: free) }
    return nil
}

func gib(_ bytes: UInt64) -> String { String(format: "%.1f GiB", Double(bytes) / Double(1 << 30)) }

/// How a VM's stop began: the guest shut down by itself; emu-vm asked it to (a signal or the parent's exit); emu-vm
/// forced the stop; a cap paused and stopped it (or a state save took it over); or the VM stopped with an error.
public enum StopCause: Equatable {
    case guest, requested, forced, halted, crashed
}

/// Whether `run` deletes a Linux bundle's NoCloud seed when the VM stops (DECISIONS D-384): only when the seed was
/// attached and the guest shut down by itself, which the image build's first boot does once provisioning is done.
/// Any stop emu-vm began or an error keeps it, so an interrupted first boot runs again with its datasource.
public func removesSeed(seeded: Bool, _ cause: StopCause) -> Bool {
    seeded && cause == .guest
}

/// The time since `since`, as the log says it.
public func elapsed(_ since: Date) -> String { String(format: "%.1fs", Date().timeIntervalSince(since)) }

/// The VM as the controller drives it. VZVirtualMachine in emu-vm, a fake in the tests.
public protocol Machine: AnyObject {
    var canRequestStop: Bool { get }
    /// Asks the guest to shut down; the guest's stop is reported through Controller.guestStopped.
    func requestStop() throws
    func pause(_ done: @escaping (Error?) -> Void)
    /// Saves the paused VM's state to url; a failed save leaves the VM paused and unchanged.
    func save(to url: URL, _ done: @escaping (Error?) -> Void)
    func resume(_ done: @escaping (Error?) -> Void)
    /// Stops the VM without the guest's cooperation.
    func stop(_ done: @escaping (Error?) -> Void)
}

/// Decides how a running VM ends: a guest shutdown that is requested, forced after the grace period, or a pause
/// and stop when a cap trips. Every method runs on one queue (the main queue in emu-vm); `finish` is called once.
/// The cause of a requested stop sets the exit status: a signal ends with 0 when the guest shuts down and 5 when
/// the stop is forced, the parent's exit with 6 either way.
public final class Controller {
    public enum Phase: Equatable {
        case running
        /// A guest shutdown was requested; the grace timer runs.
        case stopping
        /// A forced stop, a pause and stop, or a state save is under way.
        case halting(Int32)
        case done
    }

    public private(set) var phase = Phase.running
    let machine: Machine
    let limits: Limits
    let after: (TimeInterval, @escaping () -> Void) -> Void
    let finish: (Int32) -> Void
    let log: (String) -> Void
    var parentGone = false
    /// The statuses of the requested stop: the guest shut down, or the stop was forced.
    var stopCodes = (shutdown: ExitCode.ok, forced: ExitCode.forced)
    var measureFailing = false

    /// `after` runs a closure on the controller's queue after a delay; `finish` ends the process with the status.
    public init(machine: Machine, limits: Limits, after: @escaping (TimeInterval, @escaping () -> Void) -> Void,
                finish: @escaping (Int32) -> Void, log: @escaping (String) -> Void) {
        self.machine = machine
        self.limits = limits
        self.after = after
        self.finish = finish
        self.log = log
    }

    /// SIGINT or SIGTERM: the first asks the guest to shut down, the second forces the stop.
    public func signal(_ name: String) {
        if phase == .stopping {
            force("\(name) again")
        } else {
            requestShutdown(name)
        }
    }

    /// The emu process that started the VM has exited. No VM outlives it: the guest is asked to shut down, unless an
    /// ending is already under way, and the stop is forced after the grace period.
    public func parentDied() {
        guard !parentGone else { return }
        parentGone = true
        guard phase == .running else { return log("the parent process exited") }
        stopCodes = (ExitCode.parentExited, ExitCode.parentExited)
        requestShutdown("the parent process exited")
    }

    /// The 1-second poll: `now` in epoch seconds, `free` bytes on the bundle's volume or nil if unmeasurable.
    public func tick(now: Double, free: UInt64?) {
        guard phase == .running || phase == .stopping else { return }
        if limits.minFree != nil {
            if free == nil, !measureFailing { log("warning: cannot measure free space on the bundle's volume") }
            measureFailing = free == nil
        }
        guard let trip = check(limits, now: now, free: free) else { return }
        halt(trip.exitCode, "\(trip.message(limits)): pausing the VM, then stopping it")
        machine.pause { [self] e in
            if let e { log("warning: pause: \(e)") }
            machine.stop { [self] e in
                if let e { log("warning: stop: \(e)") }
                end(trip.exitCode)
            }
        }
    }

    /// How the stop under way began, read when the guest reports its stop (before `guestStopped`).
    public var stopCause: StopCause {
        switch phase {
        case .running: return .guest
        case .stopping: return .requested
        case .halting(let code): return code == stopCodes.forced ? .forced : .halted
        case .done: return .halted
        }
    }

    /// The guest shut down on its own or after a request.
    public func guestStopped() {
        switch phase {
        case .running, .stopping:
            log("the guest shut down")
            end(stopCodes.shutdown)
        case .halting(let code): end(code)
        case .done: return
        }
    }

    /// The VM stopped with an error.
    public func failed(_ error: Error) {
        log("error: the VM stopped with an error: \(error)")
        end(ExitCode.error)
    }

    /// SIGUSR1: pauses the VM, saves its state to url and ends the process, unless an ending is already under way.
    /// A VM that could not be paused or saved runs on. With no url (run without --save) the signal does nothing.
    public func save(to url: URL?) {
        guard let url else { return log("ignored SIGUSR1: run was not given --save") }
        guard phase == .running else { return }
        phase = .halting(ExitCode.ok)
        let t = Date()
        machine.pause { [self] e in
            if let e {
                log("error: pause: \(e)")
                return runOn()
            }
            machine.save(to: url) { [self] e in
                guard let e else {
                    log("saved state to \(url.path) in \(elapsed(t))")
                    return end(ExitCode.ok)
                }
                log("error: save: \(e)")
                machine.resume { [self] e in
                    if let e {
                        log("error: resume: \(e)")
                        return end(ExitCode.error)
                    }
                    runOn()
                }
            }
        }
    }

    /// Goes back to running after a save that failed. The parent may have exited meanwhile.
    func runOn() {
        guard phase == .halting(ExitCode.ok) else { return }
        phase = .running
        guard parentGone else { return }
        stopCodes = (ExitCode.parentExited, ExitCode.parentExited)
        requestShutdown("the parent process exited")
    }

    /// Ends the process with code, once.
    public func end(_ code: Int32) {
        guard phase != .done else { return }
        phase = .done
        finish(code)
    }

    func requestShutdown(_ why: String) {
        guard phase == .running else { return }
        guard machine.canRequestStop else {
            force("\(why), and the guest cannot take a shutdown request now")
            return
        }
        do {
            try machine.requestStop()
        } catch {
            force("\(why), and the shutdown request failed: \(error)")
            return
        }
        phase = .stopping
        let grace = limits.grace
        log("\(why): asking the guest to shut down (forced after \(Int(grace))s)")
        after(grace) { [self] in
            if phase == .stopping { force("the guest did not shut down within \(Int(grace))s") }
        }
    }

    func force(_ why: String) {
        let code = stopCodes.forced
        halt(code, "\(why): stopping the VM")
        machine.stop { [self] e in
            if let e { log("warning: stop: \(e)") }
            end(code)
        }
    }

    /// Enters the halting phase. If the framework never completes the pause or the stop, the process exits anyway
    /// after the grace period, and the VM ends with it.
    func halt(_ code: Int32, _ why: String) {
        phase = .halting(code)
        log(why)
        let grace = limits.grace
        after(grace) { [self] in
            guard phase == .halting(code) else { return }
            log("warning: the VM did not stop within \(Int(grace))s; exiting")
            end(code)
        }
    }
}
