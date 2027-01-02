// emu-vm-fake: emu-vm run's host wiring (EmuVMCore's prepareRun and watchHost) around a fake VM. ParentDeathTests
// start it in the launch shapes emu-vm meets and kill its parent, without booting a VM. A test helper: `just build`
// neither copies nor signs it.
//
// usage: emu-vm-fake [--grace SECONDS] [--honor-stop] [--start-after SECONDS] [--arm-after SECONDS] [--events FILE]
//   --grace        Limits.grace (default 1)
//   --honor-stop   the guest shuts down 0.1 s after a stop request; by default it ignores the request, as a macOS
//                  guest with nobody logged in does
//   --start-after  sleep this long before the process setup, so the parent can exit while emu-vm starts
//   --arm-after    sleep this long between the process setup and arming the watch, as emu-vm configures the VM
//   --events FILE  append each log line and the exit status to FILE, which outlives the parent's pipes
import EmuVMCore
import Foundation

final class FakeVM: Machine {
    let honorStop: Bool
    weak var controller: Controller?
    init(honorStop: Bool) { self.honorStop = honorStop }

    var canRequestStop: Bool { true }
    func requestStop() throws {
        guard honorStop else { return }
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) { self.controller?.guestStopped() }
    }
    func pause(_ done: @escaping (Error?) -> Void) { DispatchQueue.main.async { done(nil) } }
    func save(to url: URL, _ done: @escaping (Error?) -> Void) { DispatchQueue.main.async { done(nil) } }
    func resume(_ done: @escaping (Error?) -> Void) { DispatchQueue.main.async { done(nil) } }
    func stop(_ done: @escaping (Error?) -> Void) {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) { done(nil) }
    }
}

var grace: TimeInterval = 1
var honorStop = false
var startAfter: TimeInterval = 0
var armAfter: TimeInterval = 0
var eventsPath: String?
var args = CommandLine.arguments.dropFirst()
while let a = args.popFirst() {
    switch a {
    case "--honor-stop": honorStop = true
    case "--grace", "--start-after", "--arm-after", "--events":
        guard let v = args.popFirst() else { log("error: \(a) needs a value"); exit(ExitCode.usage) }
        if a == "--events" {
            eventsPath = v
            continue
        }
        guard let n = TimeInterval(v), n >= 0 else { log("error: \(a) \(v): not a number of seconds"); exit(ExitCode.usage) }
        switch a {
        case "--grace": grace = n
        case "--start-after": startAfter = n
        default: armAfter = n
        }
    default:
        log("error: unknown argument \(a)")
        exit(ExitCode.usage)
    }
}

Thread.sleep(forTimeInterval: startAfter)
let watched = prepareRun()
let events = eventsPath.map { open($0, O_WRONLY | O_APPEND | O_CREAT | O_CLOEXEC, 0o644) } ?? -1

func report(_ msg: String) {
    log(msg)
    let line = Array("\(msg)\n".utf8)
    _ = line.withUnsafeBytes { write(events, $0.baseAddress, $0.count) }
}

func finish(_ code: Int32) -> Never {
    report("exit status \(code)")
    exit(code)
}

guard let parent = watched else {
    report("the parent process has already exited")
    finish(ExitCode.parentExited)
}
report("parent \(parent)")
Thread.sleep(forTimeInterval: armAfter)

let vm = FakeVM(honorStop: honorStop)
let controller = Controller(machine: vm, limits: Limits(grace: grace),
                            after: { delay, f in DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: f) },
                            finish: { finish($0) }, log: report)
vm.controller = controller
let watch = watchHost(controller, parent: parent, volume: NSTemporaryDirectory(), clock: AwakeClock())
print(startLine(pid: getpid(), mac: "02:00:00:00:00:01", bundle: "fake", platform: .macOS))
fflush(stdout)
report("started")
withExtendedLifetime(watch) { dispatchMain() }
