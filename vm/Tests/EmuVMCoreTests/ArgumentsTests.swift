@testable import EmuVMCore
import XCTest

final class ArgumentsTests: XCTestCase {
    func usageError(_ args: [String], file: StaticString = #filePath, line: UInt = #line) -> String {
        do {
            let c = try parse(args)
            XCTFail("parsed \(args) as \(c)", file: file, line: line)
            return ""
        } catch let e as UsageError {
            return e.description
        } catch {
            XCTFail("\(error)", file: file, line: line)
            return ""
        }
    }

    func testHelp() throws {
        for args in [["help"], ["--help"], ["-h"], ["run", "--help"], ["clone", "a", "-h"], ["ipsw-url", "--help"],
                     ["linux-create", "--help"]] {
            XCTAssertEqual(try parse(args), .help, "\(args)")
        }
        XCTAssertTrue(usage.contains("--deadline UNIX"))
    }

    func testRunAllFlags() throws {
        let c = try parse(["run", "/b/s.bundle", "--cpus", "4", "--mem-gb", "16", "--deadline", "1790000000",
                           "--min-free", "10737418240", "--grace", "45", "--slot-fd", "3", "--share", "src=/x:ro",
                           "--share", "out=/y", "--save", "/s", "--restore", "/r", "--gui"])
        var want = RunOptions(bundle: "/b/s.bundle", cpus: 4, memGB: 16)
        want.limits = Limits(deadline: 1_790_000_000, minFree: 10 << 30, grace: 45)
        want.slotFD = 3
        want.shares = [Share(tag: "src", path: "/x", readOnly: true), Share(tag: "out", path: "/y", readOnly: false)]
        want.save = "/s"
        want.restore = "/r"
        want.gui = true
        XCTAssertEqual(c, .run(want))
    }

    func testRunProvision() throws {
        guard case .run(let o) = try parse(["run", "b", "--cpus", "1", "--mem-gb", "1", "--provision", "admin"]) else {
            return XCTFail()
        }
        XCTAssertEqual(o.provision, "admin")
        XCTAssertFalse(o.autoLogin, "a desktop login leaves the password in the guest: only on request")
        guard case .run(let l) = try parse(["run", "b", "--cpus", "1", "--mem-gb", "1", "--provision", "admin", "--auto-login"])
        else { return XCTFail() }
        XCTAssertTrue(l.autoLogin)
    }

    func testRunLinuxFlags() throws {
        let c = try parse(["run", "b", "--cpus", "2", "--mem-gb", "2", "--console", "/l/console.log",
                           "--console-max", "65536", "--balloon", "/l/balloon", "--ssh-socket", "/t/ssh.sock"])
        var want = RunOptions(bundle: "b", cpus: 2, memGB: 2)
        want.console = "/l/console.log"
        want.consoleMax = 65536
        want.balloon = "/l/balloon"
        want.sshSocket = "/t/ssh.sock"
        XCTAssertEqual(c, .run(want))
        guard case .run(let o) = try parse(["run", "b", "--cpus", "2", "--mem-gb", "2", "--console", "c"]) else {
            return XCTFail()
        }
        XCTAssertEqual(o.consoleMax, 8 << 20)
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--console-max", "10"]),
                       "--console-max needs --console")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--console", "c", "--console-max", "0"]),
                       "--console-max needs a positive integer, got 0")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--balloon"]), "--balloon needs a value")
    }

    func testPlatformFlags() throws {
        var mac = RunOptions(bundle: "b", cpus: 1, memGB: 1)
        mac.shares = [Share(tag: "src", path: "/x", readOnly: true)]
        mac.gui = true
        XCTAssertNoThrow(try checkPlatformFlags(mac, .macOS))
        mac.provision = "admin"
        XCTAssertNoThrow(try checkPlatformFlags(mac, .macOS))
        XCTAssertThrowsError(try checkPlatformFlags(mac, .linux)) {
            XCTAssertEqual("\($0)", "a Linux bundle takes no --share, --gui, --provision")
        }

        var linux = RunOptions(bundle: "b", cpus: 1, memGB: 1)
        linux.console = "c"
        linux.balloon = "f"
        linux.sshSocket = "s"
        XCTAssertNoThrow(try checkPlatformFlags(linux, .linux))
        XCTAssertThrowsError(try checkPlatformFlags(linux, .macOS)) {
            XCTAssertEqual("\($0)", "a macOS bundle takes no --console, --balloon, --ssh-socket")
        }
        // The flags both platforms take.
        var both = RunOptions(bundle: "b", cpus: 1, memGB: 1)
        both.limits = Limits(deadline: 1, minFree: 1, grace: 1)
        both.slotFD = 3
        both.save = "s"
        both.restore = "r"
        XCTAssertNoThrow(try checkPlatformFlags(both, .linux))
        XCTAssertNoThrow(try checkPlatformFlags(both, .macOS))
    }

    func testLinuxCreate() throws {
        XCTAssertEqual(try parse(["linux-create", "b", "disk.raw"]),
                       .linuxCreate(LinuxCreateOptions(bundle: "b", raw: "disk.raw")))
        XCTAssertEqual(try parse(["linux-create", "b", "disk.raw", "--disk-gb", "20", "--seed", "seed.iso"]),
                       .linuxCreate(LinuxCreateOptions(bundle: "b", raw: "disk.raw", diskGB: 20, seed: "seed.iso")))
        XCTAssertEqual(usageError(["linux-create", "b"]),
                       "usage: emu-vm linux-create BUNDLE RAW [--disk-gb N] [--seed ISO]")
        XCTAssertEqual(usageError(["linux-create", "b", "r", "--disk-gb", "0"]), "--disk-gb needs a positive integer, got 0")
        XCTAssertEqual(usageError(["linux-create", "b", "r", "--mac", "02:00:00:00:00:01"]), "linux-create: unknown flag --mac")
        XCTAssertEqual(usageError(["linux-create", "b", "r", "--cpus", "1"]), "linux-create: unknown flag --cpus")
    }

    func testRunDefaults() throws {
        guard case .run(let o) = try parse(["run", "b", "--mem-gb", "8", "--cpus", "2"]) else { return XCTFail() }
        XCTAssertEqual(o.limits, Limits(deadline: nil, minFree: nil, grace: 30))
        XCTAssertNil(o.slotFD)
        XCTAssertFalse(o.gui)
    }

    func testRunErrors() {
        XCTAssertTrue(usageError(["run", "b"]).hasPrefix("run needs --cpus and --mem-gb"))
        XCTAssertTrue(usageError(["run", "--cpus", "1", "--mem-gb", "1"]).hasPrefix("usage: emu-vm run BUNDLE"))
        XCTAssertTrue(usageError(["run", "a", "b", "--cpus", "1", "--mem-gb", "1"]).hasPrefix("usage: emu-vm run"))
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--bogus"]), "run: unknown flag --bogus")
        XCTAssertEqual(usageError(["run", "b", "--cpus"]), "--cpus needs a value")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "x", "--mem-gb", "1"]), "--cpus needs a positive integer, got x")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "0", "--mem-gb", "1"]), "--cpus needs a positive integer, got 0")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "-1", "--mem-gb", "1"]), "--cpus needs a positive integer, got -1")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--deadline", "1.5"]),
                       "--deadline needs a positive integer, got 1.5")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--slot-fd", "2"]),
                       "--slot-fd 2 is standard input, output or error")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--cpus", "2", "--mem-gb", "1"]),
                       "--cpus is given more than once")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--share", "=/x"]),
                       "--share wants TAG=PATH[:ro], got =/x")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--min-free", "99999999999999999999999"]),
                       "--min-free needs a positive integer, got 99999999999999999999999")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--provision", "a", "--restore", "s"]),
                       "--provision is for a first boot; it does not go with --restore")
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--auto-login"]), "--auto-login needs --provision")
        // A flag of another command is unknown here.
        XCTAssertEqual(usageError(["run", "b", "--cpus", "1", "--mem-gb", "1", "--mac", "02:00:00:00:00:01"]),
                       "run: unknown flag --mac")
    }

    func testCommands() throws {
        XCTAssertEqual(try parse(["ipsw-url"]), .ipswURL)
        XCTAssertEqual(try parse(["install", "b", "x.ipsw"]), .install(InstallOptions(bundle: "b", ipsw: "x.ipsw")))
        XCTAssertEqual(try parse(["install", "b", "x.ipsw", "--disk-gb", "200", "--cpus", "6", "--mem-gb", "12"]),
                       .install(InstallOptions(bundle: "b", ipsw: "x.ipsw", diskGB: 200, cpus: 6, memGB: 12)))
        XCTAssertEqual(try parse(["clone", "g", "s"]), .clone(CloneOptions(golden: "g", session: "s", mac: nil)))
        XCTAssertEqual(try parse(["clone", "g", "s", "--mac", "0A:00:00:00:00:1F"]),
                       .clone(CloneOptions(golden: "g", session: "s", mac: "0a:00:00:00:00:1f")))
        XCTAssertEqual(usageError([]), "no command (emu-vm help lists them)")
        XCTAssertEqual(usageError(["boot"]), "unknown command boot (emu-vm help lists them)")
        XCTAssertEqual(usageError(["ipsw-url", "x"]), "usage: emu-vm ipsw-url")
        XCTAssertTrue(usageError(["install", "b"]).hasPrefix("usage: emu-vm install"))
        XCTAssertTrue(usageError(["clone", "g"]).hasPrefix("usage: emu-vm clone"))
        XCTAssertEqual(usageError(["clone", "g", "s", "--cpus", "1"]), "clone: unknown flag --cpus")
        XCTAssertEqual(try parse(["ssh-connect", "/t/ssh.sock"]), .sshConnect("/t/ssh.sock"))
        XCTAssertEqual(try parse(["can-provision"]), .canProvision(nil))
        XCTAssertEqual(try parse(["can-provision", "b"]), .canProvision("b"))
        XCTAssertEqual(usageError(["can-provision", "a", "b"]), "usage: emu-vm can-provision [BUNDLE]")
        XCTAssertEqual(usageError(["ssh-connect"]), "usage: emu-vm ssh-connect PATH")
        XCTAssertEqual(usageError(["clone", "g", "s", "--mac", "01:00:00:00:00:01"]), "--mac 01:00:00:00:00:01 is a multicast address")
    }

    func testSessionMAC() throws {
        XCTAssertEqual(try parseSessionMAC("02:00:00:00:00:01"), "02:00:00:00:00:01")
        XCTAssertEqual(try parseSessionMAC("FE:ab:CD:00:10:ff"), "fe:ab:cd:00:10:ff")
        for bad in ["02:00:00:00:00", "02:00:00:00:00:01:02", "2:00:00:00:00:01", "02-00-00-00-00-01", "02:00:00:00:00:0g",
                    "02:00:00:00:00:+1", "", "02:00:00:00:00:"] {
            XCTAssertThrowsError(try parseSessionMAC(bad), bad)
        }
        XCTAssertThrowsError(try parseSessionMAC("03:00:00:00:00:01")) {
            XCTAssertEqual("\($0)", "--mac 03:00:00:00:00:01 is a multicast address")
        }
        XCTAssertThrowsError(try parseSessionMAC("00:1c:42:00:00:01")) {
            XCTAssertTrue("\($0)".contains("not locally administered"))
        }
    }
}
