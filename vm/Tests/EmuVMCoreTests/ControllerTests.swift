@testable import EmuVMCore
import XCTest

struct Boom: Error, CustomStringConvertible { var description: String { "boom" } }

/// Stands in for VZVirtualMachine: records calls and completes them at once, or never when `hang` is set.
final class FakeMachine: Machine {
    var canRequestStop = true
    var requestError: Error?
    var pauseError: Error?
    var stopError: Error?
    var saveError: Error?
    var resumeError: Error?
    var hang = false
    var calls: [String] = []
    var onCall: ((String) -> Void)?

    func record(_ c: String) {
        calls.append(c)
        onCall?(c)
    }
    func requestStop() throws {
        record("requestStop")
        if let requestError { throw requestError }
    }
    func pause(_ done: @escaping (Error?) -> Void) {
        record("pause")
        if !hang { done(pauseError) }
    }
    func save(to url: URL, _ done: @escaping (Error?) -> Void) {
        record("save")
        if !hang { done(saveError) }
    }
    func resume(_ done: @escaping (Error?) -> Void) {
        record("resume")
        if !hang { done(resumeError) }
    }
    func stop(_ done: @escaping (Error?) -> Void) {
        record("stop")
        if !hang { done(stopError) }
    }
}

/// A Controller over a FakeMachine with a manual clock for `after`.
final class Rig {
    let machine = FakeMachine()
    var timers: [(delay: TimeInterval, f: () -> Void)] = []
    var exits: [Int32] = []
    var logs: [String] = []
    lazy var controller = Controller(machine: machine, limits: limits, after: { [unowned self] d, f in timers.append((d, f)) },
                                     finish: { [unowned self] in exits.append($0) }, log: { [unowned self] in logs.append($0) })
    let limits: Limits

    init(_ limits: Limits = Limits(deadline: 1000, minFree: 100, grace: 30)) { self.limits = limits }

    /// Runs the timers scheduled so far, as if their delay had passed.
    func fire() {
        let due = timers
        timers = []
        due.forEach { $0.f() }
    }
}

final class ControllerTests: XCTestCase {
    let state = URL(fileURLWithPath: "/nowhere/state")

    func testCheck() {
        let l = Limits(deadline: 1000, minFree: 100)
        XCTAssertNil(check(l, now: 999.9, free: 100))
        XCTAssertEqual(check(l, now: 1000, free: 100), .deadline)
        XCTAssertEqual(check(l, now: 1, free: 99), .diskFloor(free: 99))
        XCTAssertNil(check(l, now: 1, free: nil), "a failed measurement never trips")
        XCTAssertEqual(check(l, now: 2000, free: 0), .deadline, "the deadline wins")
        XCTAssertNil(check(Limits(), now: 1e12, free: 0), "no caps, no trip")
        XCTAssertEqual(Trip.deadline.exitCode, ExitCode.deadline)
        XCTAssertEqual(Trip.diskFloor(free: 0).exitCode, ExitCode.diskFloor)
        XCTAssertEqual(Trip.diskFloor(free: 3 << 29).message(Limits(minFree: 10 << 30)),
                       "the bundle's volume has 1.5 GiB free, below --min-free 10.0 GiB")
    }

    func testRemovesSeedOnlyWhenTheGuestStopsByItself() {
        XCTAssertTrue(removesSeed(seeded: true, .guest))
        for cause in [StopCause.requested, .forced, .halted, .crashed] {
            XCTAssertFalse(removesSeed(seeded: true, cause), "\(cause)")
        }
        for cause in [StopCause.guest, .requested, .forced, .halted, .crashed] {
            XCTAssertFalse(removesSeed(seeded: false, cause), "no seed to remove: \(cause)")
        }
    }

    /// The stop cause the guest's own stop report sees, for each way a stop begins.
    func testStopCause() {
        XCTAssertEqual(Rig().controller.stopCause, .guest, "nothing under way: the guest powered off by itself")

        let signalled = Rig()
        signalled.controller.signal("SIGTERM")
        XCTAssertEqual(signalled.controller.stopCause, .requested)

        let orphaned = Rig()
        orphaned.machine.hang = true
        orphaned.controller.parentDied()
        XCTAssertEqual(orphaned.controller.stopCause, .requested)
        orphaned.fire()
        XCTAssertEqual(orphaned.controller.stopCause, .forced, "forced after the grace")

        let twice = Rig()
        twice.machine.hang = true
        twice.controller.signal("SIGTERM")
        twice.controller.signal("SIGTERM")
        XCTAssertEqual(twice.controller.stopCause, .forced)

        let deadline = Rig()
        deadline.machine.hang = true
        deadline.controller.tick(now: 1000, free: nil)
        XCTAssertEqual(deadline.controller.stopCause, .halted)

        let saved = Rig()
        saved.machine.hang = true
        saved.controller.save(to: state)
        XCTAssertEqual(saved.controller.stopCause, .halted)
    }

    func testDeadlinePausesThenStops() {
        let r = Rig()
        r.controller.tick(now: 999, free: 500)
        XCTAssertEqual(r.machine.calls, [])
        r.controller.tick(now: 1000, free: 500)
        XCTAssertEqual(r.machine.calls, ["pause", "stop"])
        XCTAssertEqual(r.exits, [ExitCode.deadline])
        r.controller.tick(now: 1001, free: 0)
        r.controller.guestStopped()
        r.fire()
        XCTAssertEqual(r.exits, [ExitCode.deadline], "finish runs once")
    }

    func testDiskFloorPausesThenStops() {
        let r = Rig()
        r.controller.tick(now: 1, free: 99)
        XCTAssertEqual(r.machine.calls, ["pause", "stop"])
        XCTAssertEqual(r.exits, [ExitCode.diskFloor])
    }

    func testFailedPauseStillStops() {
        let r = Rig()
        r.machine.pauseError = Boom()
        r.machine.stopError = Boom()
        r.controller.tick(now: 1000, free: nil)
        XCTAssertEqual(r.machine.calls, ["pause", "stop"])
        XCTAssertEqual(r.exits, [ExitCode.deadline])
        XCTAssertTrue(r.logs.contains("warning: pause: boom") && r.logs.contains("warning: stop: boom"))
    }

    func testHungHaltExitsAfterGrace() {
        let r = Rig()
        r.machine.hang = true
        r.controller.tick(now: 1000, free: nil)
        XCTAssertEqual(r.exits, [])
        XCTAssertEqual(r.timers.map(\.delay), [30])
        r.fire()
        XCTAssertEqual(r.exits, [ExitCode.deadline])
    }

    func testUnmeasurableVolumeWarnsOncePerRun() {
        let r = Rig()
        r.controller.tick(now: 1, free: nil)
        r.controller.tick(now: 2, free: nil)
        r.controller.tick(now: 3, free: 500)
        r.controller.tick(now: 4, free: nil)
        XCTAssertEqual(r.logs.filter { $0.hasPrefix("warning") }.count, 2)
        XCTAssertEqual(r.machine.calls, [])
    }

    func testParentDeathRequestsShutdown() {
        let r = Rig()
        r.controller.parentDied()
        r.controller.parentDied()
        XCTAssertEqual(r.machine.calls, ["requestStop"], "a second report of the same death does not force")
        XCTAssertEqual(r.controller.phase, .stopping)
        XCTAssertEqual(r.timers.map(\.delay), [30])
        XCTAssertEqual(r.logs, ["the parent process exited: asking the guest to shut down (forced after 30s)"])
        r.controller.guestStopped()
        XCTAssertEqual(r.exits, [ExitCode.parentExited])
        r.fire()
        XCTAssertEqual(r.machine.calls, ["requestStop"], "the grace timer does nothing once the guest stopped")
    }

    func testParentDeathForcedAfterGrace() {
        let r = Rig()
        r.controller.parentDied()
        r.fire()
        XCTAssertEqual(r.machine.calls, ["requestStop", "stop"])
        XCTAssertEqual(r.exits, [ExitCode.parentExited])
    }

    func testParentDeathWhileStartingForcesAtOnce() {
        let r = Rig()
        r.machine.canRequestStop = false
        r.controller.parentDied()
        XCTAssertEqual(r.machine.calls, ["stop"])
        XCTAssertEqual(r.exits, [ExitCode.parentExited])
    }

    func testFailedRequestForces() {
        let r = Rig()
        r.machine.requestError = Boom()
        r.controller.signal("SIGTERM")
        XCTAssertEqual(r.machine.calls, ["requestStop", "stop"])
        XCTAssertEqual(r.exits, [ExitCode.forced])
    }

    func testSignalShutdownAndForcedStop() {
        let shut = Rig()
        shut.controller.signal("SIGTERM")
        shut.controller.guestStopped()
        XCTAssertEqual(shut.exits, [ExitCode.ok])

        let forced = Rig()
        forced.controller.signal("SIGTERM")
        forced.fire()
        XCTAssertEqual(forced.machine.calls, ["requestStop", "stop"])
        XCTAssertEqual(forced.exits, [ExitCode.forced])
    }

    func testSecondSignalForces() {
        let r = Rig()
        r.controller.signal("SIGTERM")
        XCTAssertEqual(r.exits, [])
        r.controller.signal("SIGINT")
        XCTAssertEqual(r.machine.calls, ["requestStop", "stop"])
        XCTAssertEqual(r.exits, [ExitCode.forced])
    }

    func testSignalAfterParentDeathKeepsTheParentStatus() {
        let r = Rig()
        r.controller.parentDied()
        r.controller.signal("SIGTERM")
        XCTAssertEqual(r.machine.calls, ["requestStop", "stop"])
        XCTAssertEqual(r.exits, [ExitCode.parentExited])
    }

    func testParentDeathDuringRequestedShutdownKeepsTheGrace() {
        let r = Rig()
        r.controller.signal("SIGTERM")
        r.controller.parentDied()
        XCTAssertEqual(r.machine.calls, ["requestStop"])
        XCTAssertEqual(r.controller.phase, .stopping)
        XCTAssertEqual(r.logs.last, "the parent process exited")
        r.fire()
        XCTAssertEqual(r.exits, [ExitCode.forced], "the signal that started the stop sets the status")
    }

    func testDeadlineDuringRequestedShutdownHalts() {
        let r = Rig()
        r.controller.signal("SIGTERM")
        r.controller.tick(now: 1000, free: 500)
        XCTAssertEqual(r.machine.calls, ["requestStop", "pause", "stop"])
        XCTAssertEqual(r.exits, [ExitCode.deadline])
    }

    func testGuestStopsOnItsOwn() {
        let r = Rig()
        r.controller.guestStopped()
        XCTAssertEqual(r.exits, [ExitCode.ok])
        XCTAssertEqual(r.machine.calls, [])
    }

    func testVMError() {
        let r = Rig()
        r.controller.failed(Boom())
        XCTAssertEqual(r.exits, [ExitCode.error])
    }

    func testSaveExitsAndBlocksOtherEndings() {
        let r = Rig()
        r.machine.hang = true
        r.controller.save(to: state)
        r.controller.save(to: state)
        r.controller.tick(now: 1000, free: 0)
        r.controller.signal("SIGTERM")
        XCTAssertEqual(r.machine.calls, ["pause"])

        let done = Rig()
        done.controller.save(to: state)
        XCTAssertEqual(done.machine.calls, ["pause", "save"])
        XCTAssertEqual(done.exits, [ExitCode.ok])
    }

    func testFailedSaveResumesTheVM() {
        let r = Rig()
        r.machine.saveError = Boom()
        r.controller.save(to: state)
        XCTAssertEqual(r.machine.calls, ["pause", "save", "resume"])
        XCTAssertEqual(r.exits, [])
        XCTAssertEqual(r.controller.phase, .running)
    }

    func testFailedPauseLeavesTheVMRunning() {
        let r = Rig()
        r.machine.pauseError = Boom()
        r.controller.save(to: state)
        XCTAssertEqual(r.machine.calls, ["pause"])
        XCTAssertEqual(r.exits, [])
        XCTAssertEqual(r.controller.phase, .running)
    }

    func testFailedResumeAfterFailedSaveExits() {
        let r = Rig()
        r.machine.saveError = Boom()
        r.machine.resumeError = Boom()
        r.controller.save(to: state)
        XCTAssertEqual(r.exits, [ExitCode.error])
    }

    func testParentExitDuringAFailedSaveStillStopsTheVM() {
        let r = Rig()
        r.machine.saveError = Boom()
        r.machine.onCall = { if $0 == "save" { r.controller.parentDied() } }
        r.controller.save(to: state)
        XCTAssertEqual(r.machine.calls, ["pause", "save", "resume", "requestStop"])
    }

    func testSaveWithoutAStateFileIsIgnored() {
        let r = Rig()
        r.controller.save(to: nil)
        XCTAssertEqual(r.machine.calls, [])
        XCTAssertEqual(r.controller.phase, .running)
    }

    func testSaveRefusedWhileStopping() {
        let r = Rig()
        r.controller.signal("SIGTERM")
        r.controller.save(to: state)
        XCTAssertEqual(r.machine.calls, ["requestStop"])
    }
}
