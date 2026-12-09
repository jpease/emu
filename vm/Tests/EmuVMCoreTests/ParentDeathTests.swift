@testable import EmuVMCore
import XCTest

/// emu-vm-fake runs `run`'s host wiring (prepareRun, watchHost, a Controller) around a fake guest that ignores stop
/// requests, as emu's macOS guests do. These tests start it in the launch shapes emu-vm meets, kill its parent, and
/// read its events file, which outlives the parent's pipes: emu-vm must log the parent's exit, force the stop after
/// the grace period and exit 6, whoever launched it.
final class ParentDeathTests: XCTestCase {
    var dir: URL!
    var spawned: [pid_t] = []

    override func setUpWithError() throws {
        dir = FileManager.default.temporaryDirectory.appendingPathComponent("emu-vm-tests-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    }

    /// Kills the test's children that still run. A fake whose parent was one of them then stops on its own.
    override func tearDownWithError() throws {
        for pid in spawned {
            var status: Int32 = 0
            if waitpid(pid, &status, WNOHANG) == 0 {
                kill(pid, SIGKILL)
                waitpid(pid, &status, 0)
            }
        }
        try FileManager.default.removeItem(at: dir)
    }

    var fake: String {
        Bundle(for: Self.self).bundleURL.deletingLastPathComponent().appendingPathComponent("emu-vm-fake").path
    }
    var eventsPath: String { dir.appendingPathComponent("events").path }
    var pidPath: String { dir.appendingPathComponent("pid").path }
    var events: String { (try? String(contentsOfFile: eventsPath, encoding: .utf8)) ?? "" }
    var fakePID: pid_t? {
        let text = try? String(contentsOfFile: pidPath, encoding: .utf8)
        return text.flatMap { pid_t($0.trimmingCharacters(in: .whitespacesAndNewlines)) }
    }

    enum Group { case inherit, own, session }

    /// Starts argv as a launcher would: in the test's process group, a group of its own, or a session of its own
    /// (the agent tool shell starts each command as a session leader), with default signal handling.
    func spawn(_ argv: [String], _ group: Group = .own) throws -> pid_t {
        var attr: posix_spawnattr_t?
        posix_spawnattr_init(&attr)
        defer { posix_spawnattr_destroy(&attr) }
        var all = sigset_t(), none = sigset_t()
        sigfillset(&all)
        sigemptyset(&none)
        posix_spawnattr_setsigdefault(&attr, &all)
        posix_spawnattr_setsigmask(&attr, &none)
        var flags = Int32(POSIX_SPAWN_SETSIGDEF | POSIX_SPAWN_SETSIGMASK)
        switch group {
        case .inherit: break
        case .own:
            flags |= Int32(POSIX_SPAWN_SETPGROUP)
            posix_spawnattr_setpgroup(&attr, 0)
        case .session: flags |= Int32(POSIX_SPAWN_SETSID)
        }
        posix_spawnattr_setflags(&attr, Int16(flags))
        let cargv = argv.map { strdup($0) } + [nil]
        defer { cargv.forEach { free($0) } }
        var pid: pid_t = 0
        let rc = posix_spawn(&pid, argv[0], nil, &attr, cargv, environ)
        guard rc == 0 else { throw HostError("posix_spawn \(argv[0]): \(rc)") }
        spawned.append(pid)
        return pid
    }

    /// Polls cond every 50 ms for up to timeout seconds.
    func eventually(_ timeout: TimeInterval, _ cond: () -> Bool) -> Bool {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if cond() { return true }
            usleep(50_000)
        }
        return cond()
    }

    func alive(_ pid: pid_t) -> Bool { kill(pid, 0) == 0 }

    /// Kills a parent that is the test's child and reaps it.
    func killAndReap(_ pid: pid_t, group: Bool = false) {
        kill(group ? -pid : pid, SIGKILL)
        var status: Int32 = 0
        waitpid(pid, &status, 0)
    }

    /// Waits for a child of the test to exit; its exit status, or nil after timeout seconds.
    func exitStatus(_ pid: pid_t, within timeout: TimeInterval) -> Int32? {
        var status: Int32 = 0
        guard eventually(timeout, { waitpid(pid, &status, WNOHANG) == pid }) else { return nil }
        return status & 0x7f == 0 ? (status >> 8) & 0xff : -(status & 0x7f)
    }

    /// The fake, once its parent is gone, must stop the guest by force after the grace period and exit 6.
    func assertStoppedForTheParent(file: StaticString = #filePath, line: UInt = #line) {
        guard let pid = fakePID else { return XCTFail("no pid for emu-vm-fake", file: file, line: line) }
        XCTAssertTrue(eventually(10) { !alive(pid) }, "emu-vm-fake still runs", file: file, line: line)
        let e = events
        XCTAssertTrue(e.contains("the parent process exited: asking the guest to shut down (forced after 1s)\n"),
                      e, file: file, line: line)
        XCTAssertTrue(e.contains("the guest did not shut down within 1s: stopping the VM\n"), e, file: file, line: line)
        XCTAssertTrue(e.hasSuffix("exit status 6\n"), e, file: file, line: line)
    }

    /// A non-interactive shell starts emu-vm in the background, in the shell's process group; the shell is killed.
    func testBackgroundChildOfAKilledShell() throws {
        let sh = try spawn(["/bin/sh", "-c", #""$0" --events "$1" >/dev/null 2>&1 & echo $! >"$2"; exec sleep 60"#,
                            fake, eventsPath, pidPath])
        XCTAssertTrue(eventually(5) { events.contains("started\n") }, events)
        killAndReap(sh)
        assertStoppedForTheParent()
    }

    /// The launcher kills the whole process group of its job once the job's first process has died, as the agent
    /// tool shell does, even a process with HUP and TERM handlers. emu-vm left the group at start, so it outlives the
    /// kill and stops the guest instead of dying with the VM unstopped.
    func testLauncherKillsTheParentsGroup() throws {
        let sh = try spawn(["/bin/sh", "-c", #""$0" --events "$1" >/dev/null 2>&1 & echo $! >"$2"; exec sleep 60"#,
                            fake, eventsPath, pidPath], .session)
        XCTAssertTrue(eventually(5) { events.contains("started\n") }, events)
        killAndReap(sh, group: true)
        assertStoppedForTheParent()
    }

    /// A terminal's ^C goes to the foreground process group: the parent's, which emu-vm left. The parent decides.
    func testInterruptOfTheParentsGroupReachesTheParentOnly() throws {
        let script = #"trap '' INT; "$0" --events "$1" >/dev/null 2>&1 & echo $! >"$2"; exec sleep 60"#
        let sh = try spawn(["/bin/sh", "-c", script, fake, eventsPath, pidPath])
        XCTAssertTrue(eventually(5) { events.contains("started\n") }, events)
        kill(-sh, SIGINT)
        usleep(300_000)
        XCTAssertFalse(events.contains("SIGINT"), events)
        killAndReap(sh)
        assertStoppedForTheParent()
    }

    /// emu run's exec.Cmd: emu-vm is the direct child, and its stdout and stderr are pipes the parent reads. When the
    /// parent dies, every later log line hits EPIPE; FileHandle.write must not abort on it.
    func testDirectChildWhosePipesDieWithTheParent() throws {
        let perl = """
            pipe(R, W) or die; my $pid = fork() // die;
            if ($pid == 0) { open(STDOUT, '>&', \\*W); open(STDERR, '>&', \\*W); close R; exec { $ARGV[0] } @ARGV; die }
            close W; open(P, '>', $ENV{PIDFILE}) or die; print P $pid; close P; 1 while <R>; sleep 60;
            """
        setenv("PIDFILE", pidPath, 1)
        defer { unsetenv("PIDFILE") }
        let parent = try spawn(["/usr/bin/perl", "-e", perl, fake, "--events", eventsPath])
        XCTAssertTrue(eventually(5) { events.contains("started\n") }, events)
        killAndReap(parent)
        assertStoppedForTheParent()
    }

    /// The parent dies between emu-vm's getppid() and arming the process source (configuring the VM takes time): the
    /// source watches a dead pid, and the 1-second poll reports it.
    func testParentKilledBeforeTheWatchIsArmed() throws {
        let script = #""$0" --arm-after 1 --events "$1" >/dev/null 2>&1 & echo $! >"$2"; exec sleep 60"#
        let sh = try spawn(["/bin/sh", "-c", script, fake, eventsPath, pidPath])
        XCTAssertTrue(eventually(5) { events.contains("parent \(sh)\n") }, events)
        killAndReap(sh)
        XCTAssertFalse(events.contains("started"), "the watch was armed before the parent died")
        assertStoppedForTheParent()
    }

    /// The parent is gone before emu-vm reads it: run refuses to start, with status 6.
    func testParentGoneBeforeStart() throws {
        let sh = try spawn(["/bin/sh", "-c", #""$0" --start-after 0.5 --events "$1" >/dev/null 2>&1 & echo $! >"$2""#,
                            fake, eventsPath, pidPath])
        XCTAssertEqual(exitStatus(sh, within: 5), 0)
        let pid = try XCTUnwrap(fakePID)
        XCTAssertTrue(eventually(5) { !alive(pid) })
        XCTAssertEqual(events, "the parent process has already exited\nexit status 6\n")
    }

    // Signals, with the test as the parent so it reads the exit status.

    func startFake(_ args: [String]) throws -> pid_t {
        let pid = try spawn([fake, "--events", eventsPath] + args, .inherit)
        XCTAssertTrue(eventually(5) { events.contains("started\n") }, events)
        return pid
    }

    func testTermShutsDownAGuestThatTakesTheRequest() throws {
        let pid = try startFake(["--honor-stop", "--grace", "30"])
        kill(pid, SIGTERM)
        XCTAssertEqual(exitStatus(pid, within: 5), ExitCode.ok)
        XCTAssertTrue(events.contains("the guest shut down\n"), events)
    }

    func testTermIsForcedAfterTheGrace() throws {
        let pid = try startFake([])
        kill(pid, SIGTERM)
        XCTAssertEqual(exitStatus(pid, within: 5), ExitCode.forced)
        XCTAssertTrue(events.contains("the guest did not shut down within 1s: stopping the VM\n"), events)
    }

    /// Two signals sent back to back may reach the handler as one delivery; the second must still force the stop.
    func testBackToBackTermsForceAtOnce() throws {
        let pid = try startFake(["--grace", "30"])
        kill(pid, SIGTERM)
        kill(pid, SIGTERM)
        XCTAssertEqual(exitStatus(pid, within: 5), ExitCode.forced)
        XCTAssertTrue(events.contains("SIGTERM again: stopping the VM\n"), events)
    }

    func testHangupIsIgnored() throws {
        let pid = try startFake(["--grace", "30"])
        kill(pid, SIGHUP)
        usleep(300_000)
        XCTAssertTrue(alive(pid))
        XCTAssertFalse(events.contains("SIGHUP"), events)
        kill(pid, SIGINT)
        usleep(100_000)
        kill(pid, SIGINT)
        XCTAssertEqual(exitStatus(pid, within: 5), ExitCode.forced)
    }
}
