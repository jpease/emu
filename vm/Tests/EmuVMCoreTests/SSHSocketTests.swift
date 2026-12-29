@testable import EmuVMCore
import XCTest

/// The ssh socket (D-565) with a fake guest: each dial makes a socket pair, whose far end is the guest's.
final class SSHSocketTests: XCTestCase {
    var dir: URL!
    let queue = DispatchQueue(label: "vm")
    /// The guest's ends of the connections dialled, and how many of them the server has closed its copy of. On `queue`.
    var guestEnds: [Int32] = []
    var closed = 0
    var dials = 0

    override func setUpWithError() throws {
        // A Unix socket's path is short; the temporary directory's is not.
        dir = URL(fileURLWithPath: "/tmp/emu-vm-tests-\(getpid())-\(UInt32.random(in: 0...UInt32.max))")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    }

    override func tearDownWithError() throws {
        queue.sync { guestEnds.forEach { close($0) } }
        try FileManager.default.removeItem(at: dir)
    }

    var path: String { dir.appendingPathComponent("ssh.sock").path }

    /// A server whose guest refuses the first `refusals` dials.
    func server(refusals: Int = 0) throws -> SSHSocket {
        try SSHSocket(path: path, queue: queue) { done in
            self.dials += 1
            guard self.dials > refusals else { return done(.failure(HostError("reset"))) }
            var fds: [Int32] = [0, 0]
            XCTAssertEqual(socketpair(AF_UNIX, SOCK_STREAM, 0, &fds), 0)
            self.guestEnds.append(fds[1])
            done(.success(GuestConnection(fd: fds[0], close: { self.closed += 1; close(fds[0]) })))
        }
    }

    /// Runs `ssh-connect` as ssh does: with one end of a socket pair as its output. Returns the descriptor ssh gets.
    func connectAsSSH() throws -> (fd: Int32, finish: () throws -> Void) {
        var ssh: [Int32] = [0, 0]
        XCTAssertEqual(socketpair(AF_UNIX, SOCK_STREAM, 0, &ssh), 0)
        var failure: Error?
        let done = DispatchSemaphore(value: 0)
        DispatchQueue.global().async { [path] in
            do { try sshConnect(path, ssh: ssh[1]) } catch { failure = error }
            close(ssh[1])
            done.signal()
        }
        let fd = receiveDescriptor(from: ssh[0])
        return (fd ?? -1, {
            close(ssh[0]) // ssh has the descriptor
            done.wait()
            if let failure { throw failure }
        })
    }

    func eventually(_ what: String, _ ok: () -> Bool) {
        for _ in 0..<200 where !ok() { usleep(10_000) }
        XCTAssertTrue(ok(), what)
    }

    func testHandsOutTheGuestsConnectionAndHoldsItUntilSSHHasIt() throws {
        let s = try server()
        let mode = try FileManager.default.attributesOfItem(atPath: path)[.posixPermissions] as! NSNumber
        XCTAssertEqual(mode.intValue, 0o600)
        let c = try connectAsSSH()
        XCTAssertGreaterThanOrEqual(c.fd, 0)
        usleep(50_000)
        XCTAssertEqual(queue.sync { closed }, 0, "emu-vm keeps its copy while the client has not closed")
        try c.finish()
        eventually("the server closes its copy once the client has gone") { queue.sync { self.closed } == 1 }
        // The connection outlives both processes that carried it.
        XCTAssertEqual(write(c.fd, "hi", 2), 2)
        var buf = [UInt8](repeating: 0, count: 2)
        XCTAssertEqual(read(queue.sync { guestEnds[0] }, &buf, 2), 2)
        XCTAssertEqual(buf, Array("hi".utf8))
        close(c.fd)
        withExtendedLifetime(s) {}
    }

    /// The client can leave just as the server goes, on another thread.
    func testTheServerCanGoAsAClientLeaves() throws {
        for i in 0..<2000 {
            var s: SSHSocket? = try server()
            var ends: [Int32] = [0, 0]
            XCTAssertEqual(socketpair(AF_UNIX, SOCK_STREAM, 0, &ends), 0)
            queue.sync { s!.hold(ends[0], GuestConnection(fd: -1, close: { self.closed += 1 })) }
            let start = DispatchTime.now().uptimeNanoseconds
            close(ends[1])
            while DispatchTime.now().uptimeNanoseconds - start < UInt64(i % 400) * 100 {}
            s = nil
            unlink(path)
        }
        eventually("every connection is closed") { queue.sync { self.closed } == 2000 }
    }

    func testTriesARefusedDialAgain() throws {
        let s = try server(refusals: SSHSocket.dialTries - 1)
        let c = try connectAsSSH()
        XCTAssertGreaterThanOrEqual(c.fd, 0)
        try c.finish()
        close(c.fd)
        XCTAssertEqual(queue.sync { dials }, SSHSocket.dialTries)
        withExtendedLifetime(s) {}
    }

    func testAGuestThatNeverAnswersFailsTheClient() throws {
        let s = try server(refusals: .max)
        let c = try connectAsSSH()
        XCTAssertEqual(c.fd, -1)
        XCTAssertThrowsError(try c.finish()) { XCTAssertTrue("\($0)".contains("does not answer on vsock port 22"), "\($0)") }
        XCTAssertEqual(queue.sync { dials }, SSHSocket.dialTries)
        withExtendedLifetime(s) {}
    }

    func testRefusesAPathThatExistsOrDoesNotFit() throws {
        let s = try server()
        XCTAssertThrowsError(try server())
        XCTAssertThrowsError(try SSHSocket(path: "/tmp/" + String(repeating: "x", count: 120), queue: queue) { _ in })
        XCTAssertThrowsError(try sshConnect(dir.appendingPathComponent("none").path, ssh: -1))
        withExtendedLifetime(s) {}
    }
}
