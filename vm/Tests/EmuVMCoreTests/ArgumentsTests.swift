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
        for args in [["help"], ["--help"], ["-h"], ["run", "--help"], ["clone", "a", "-h"], ["ipsw-url", "--help"]] {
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
