@testable import EmuVMCore
import XCTest

final class HostTests: XCTestCase {
    var dir: URL!

    override func setUpWithError() throws {
        dir = FileManager.default.temporaryDirectory.appendingPathComponent("emu-vm-tests-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        try FileManager.default.removeItem(at: dir)
    }

    /// Starts /bin/sleep with `fd` as its descriptor 3, the way emu passes the slot through ExtraFiles.
    func spawnHolding(_ fd: Int32) throws -> pid_t {
        var actions: posix_spawn_file_actions_t?
        posix_spawn_file_actions_init(&actions)
        defer { posix_spawn_file_actions_destroy(&actions) }
        // dup2 onto itself keeps close-on-exec, so a descriptor that already is 3 is inherited explicitly.
        if fd == 3 {
            posix_spawn_file_actions_addinherit_np(&actions, fd)
        } else {
            posix_spawn_file_actions_adddup2(&actions, fd, 3)
        }
        let argv: [UnsafeMutablePointer<CChar>?] = [strdup("/bin/sleep"), strdup("60"), nil]
        defer { argv.forEach { free($0) } }
        var pid: pid_t = 0
        let rc = posix_spawn(&pid, "/bin/sleep", &actions, nil, argv, environ)
        guard rc == 0 else { throw HostError("posix_spawn: \(rc)") }
        return pid
    }

    func reap(_ pid: pid_t) {
        kill(pid, SIGKILL)
        var status: Int32 = 0
        waitpid(pid, &status, 0)
    }

    func testLockIsExclusiveUntilClosed() throws {
        let path = dir.appendingPathComponent("lock").path
        let fd = try lockFile(path)
        XCTAssertThrowsError(try lockFile(path)) { XCTAssertTrue("\($0)".contains("is locked")) }
        close(fd)
        close(try lockFile(path))
    }

    func testLockFailsWithoutDirectory() {
        XCTAssertThrowsError(try lockFile(dir.appendingPathComponent("missing/lock").path)) {
            XCTAssertTrue("\($0)".hasPrefix("open "))
        }
    }

    /// The slot semantics of 4.5: once the parent closes its copy, the lock lives exactly as long as the process that
    /// inherited the descriptor. The bundle lock rests on the same rule, the kernel dropping a dead process's locks.
    func testInheritedLockLivesWithTheChild() throws {
        let path = dir.appendingPathComponent("slot").path
        let fd = try lockFile(path)
        let pid = try spawnHolding(fd)
        close(fd)
        XCTAssertThrowsError(try lockFile(path), "the child still holds the slot")
        reap(pid)
        close(try lockFile(path))
    }

    func testHoldInherited() throws {
        let path = dir.appendingPathComponent("slot").path
        let fd = try lockFile(path)
        try holdInherited(fd)
        XCTAssertNotEqual(fcntl(fd, F_GETFD) & FD_CLOEXEC, 0)

        let other = open(path, O_RDWR)
        defer { close(other) }
        XCTAssertThrowsError(try holdInherited(other)) { XCTAssertTrue("\($0)".contains("locked by another process")) }
        close(fd)
        try holdInherited(other)
    }

    func testHoldInheritedRejectsBadDescriptors() throws {
        XCTAssertThrowsError(try holdInherited(9999)) { XCTAssertTrue("\($0)".hasPrefix("--slot-fd 9999: ")) }
        let d = open(dir.path, O_RDONLY)
        defer { close(d) }
        XCTAssertThrowsError(try holdInherited(d)) { XCTAssertTrue("\($0)".hasSuffix("is not a regular file")) }
    }

    func testVolumeFree() {
        XCTAssertGreaterThan(volumeFree(dir.path) ?? 0, 0)
        XCTAssertNil(volumeFree(dir.appendingPathComponent("missing").path))
    }

    func testStartLine() throws {
        let line = startLine(pid: 42, mac: "02:00:00:00:00:01", bundle: "/v/s \"x\".bundle")
        XCTAssertEqual(line, #"{"bundle":"/v/s \"x\".bundle","mac":"02:00:00:00:00:01","pid":42,"proto":"\#(startProtocol)"}"#)
        XCTAssertFalse(line.contains("\n"))
    }

    func testStartLineCarriesStageDurations() throws {
        let line = startLine(pid: 42, mac: "02:00:00:00:00:01", bundle: "/v/s.bundle",
                             stages: RunStages(config: 1_500, call: 20, callback: 3_000_000_000))
        XCTAssertEqual(line, #"{"bundle":"/v/s.bundle","mac":"02:00:00:00:00:01","pid":42,"proto":"\#(startProtocol)","stages":{"call_ns":20,"callback_ns":3000000000,"config_ns":1500}}"#)
        XCTAssertFalse(line.contains("\n"))
    }

    func testCloneStagesLine() {
        XCTAssertEqual(CloneStages(copy: 5, identity: 6, restrict: 7).line, "clone stages copy_ns=5 identity_ns=6 restrict_ns=7")
    }

    func testMonotonicNSDoesNotGoBack() {
        let a = monotonicNS()
        XCTAssertGreaterThanOrEqual(monotonicNS(), a)
    }

    // Supervisor wiring, with a FakeMachine for the VM and a child process for the parent.

    func startChild() throws -> Process {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sleep")
        p.arguments = ["60"]
        try p.run()
        return p
    }

    func testSupervisorSeesParentExit() throws {
        let child = try startChild()
        let q = DispatchQueue(label: "test")
        let machine = FakeMachine()
        let asked = expectation(description: "requestStop")
        machine.onCall = { if $0 == "requestStop" { asked.fulfill() } }
        let c = Controller(machine: machine, limits: Limits(), after: { _, _ in }, finish: { _ in }, log: { _ in })
        // parentAlive always true: only the process source can report the exit.
        let s = Supervisor(controller: c, queue: q, parent: child.processIdentifier, parentAlive: { true },
                           measure: { (0, nil) }, every: .seconds(3600))
        child.terminate()
        wait(for: [asked], timeout: 5)
        withExtendedLifetime(s) {}
    }

    func testSupervisorPollCatchesAnEarlierExit() throws {
        let q = DispatchQueue(label: "test")
        let machine = FakeMachine()
        let asked = expectation(description: "requestStop")
        machine.onCall = { if $0 == "requestStop" { asked.fulfill() } }
        let c = Controller(machine: machine, limits: Limits(), after: { _, _ in }, finish: { _ in }, log: { _ in })
        let s = Supervisor(controller: c, queue: q, parent: getpid(), parentAlive: { false }, measure: { (0, nil) })
        wait(for: [asked], timeout: 5)
        withExtendedLifetime(s) {}
    }

    func testSupervisorEnforcesTheDeadline() throws {
        let q = DispatchQueue(label: "test")
        let machine = FakeMachine()
        let exited = expectation(description: "finish")
        var code: Int32?
        let deadline = Int64(Date().timeIntervalSince1970) + 2
        let c = Controller(machine: machine, limits: Limits(deadline: deadline), after: { _, _ in },
                           finish: { code = $0; exited.fulfill() }, log: { _ in })
        let s = Supervisor(controller: c, queue: q, parent: getpid(), parentAlive: { true },
                           measure: { (Date().timeIntervalSince1970, nil) }, every: .milliseconds(100))
        wait(for: [exited], timeout: 5)
        q.sync {
            XCTAssertEqual(code, ExitCode.deadline)
            XCTAssertEqual(machine.calls, ["pause", "stop"])
        }
        XCTAssertGreaterThanOrEqual(Date().timeIntervalSince1970, Double(deadline))
        withExtendedLifetime(s) {}
    }

    func testSupervisorEnforcesTheFloor() throws {
        let q = DispatchQueue(label: "test")
        let exited = expectation(description: "finish")
        var code: Int32?
        let c = Controller(machine: FakeMachine(), limits: Limits(minFree: 1000), after: { _, _ in },
                           finish: { code = $0; exited.fulfill() }, log: { _ in })
        var free: UInt64 = 2000
        let s = Supervisor(controller: c, queue: q, parent: getpid(), parentAlive: { true },
                           measure: { free = free > 500 ? free - 500 : 0; return (0, free) }, every: .milliseconds(50))
        wait(for: [exited], timeout: 5)
        q.sync { XCTAssertEqual(code, ExitCode.diskFloor) }
        withExtendedLifetime(s) {}
    }

    func testRestrictBundleIsOwnerOnly() throws {
        let fm = FileManager.default
        let bundle = dir.appendingPathComponent("x.bundle")
        try fm.createDirectory(at: bundle.appendingPathComponent("sub"), withIntermediateDirectories: true,
                               attributes: [.posixPermissions: 0o755])
        let file = bundle.appendingPathComponent("Disk.img"), nested = bundle.appendingPathComponent("sub/f")
        for f in [file, nested] {
            fm.createFile(atPath: f.path, contents: nil, attributes: [.posixPermissions: 0o644])
        }
        try restrictBundle(bundle)
        func mode(_ u: URL) throws -> Int { (try fm.attributesOfItem(atPath: u.path)[.posixPermissions] as! NSNumber).intValue }
        XCTAssertEqual(try mode(bundle), 0o700)
        XCTAssertEqual(try mode(bundle.appendingPathComponent("sub")), 0o700)
        XCTAssertEqual(try mode(file), 0o600)
        XCTAssertEqual(try mode(nested), 0o600)
    }
}

final class AuxiliaryStorageBusyTests: XCTestCase {
    private func vz(under: NSError?) -> NSError {
        NSError(domain: "VZErrorDomain", code: 2,
                userInfo: under.map { [NSUnderlyingErrorKey: $0] } ?? [:])
    }

    func testRetriesOnlyTheAuxLockEAGAIN() {
        XCTAssertTrue(isAuxiliaryStorageBusy(vz(under: NSError(domain: NSPOSIXErrorDomain, code: 35))))
        XCTAssertFalse(isAuxiliaryStorageBusy(vz(under: NSError(domain: NSPOSIXErrorDomain, code: 13))))
        XCTAssertFalse(isAuxiliaryStorageBusy(vz(under: nil)))
        XCTAssertFalse(isAuxiliaryStorageBusy(NSError(domain: NSPOSIXErrorDomain, code: 35)))
        XCTAssertFalse(isAuxiliaryStorageBusy(NSError(domain: "VZErrorDomain", code: 2, userInfo: [
            NSUnderlyingErrorKey: NSError(domain: NSCocoaErrorDomain, code: 35)])))
    }
}
