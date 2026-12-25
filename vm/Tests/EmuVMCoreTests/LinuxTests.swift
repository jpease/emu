@testable import EmuVMCore
import XCTest

final class ConsoleLogTests: XCTestCase {
    var dir: URL!
    let fm = FileManager.default

    override func setUpWithError() throws {
        dir = fm.temporaryDirectory.appendingPathComponent("emu-vm-tests-\(UUID().uuidString)")
        try fm.createDirectory(at: dir, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        try fm.removeItem(at: dir)
    }

    func text(_ p: String) -> String? { fm.contents(atPath: p).map { String(decoding: $0, as: UTF8.self) } }

    func testRotatesAtTheCapKeepingTheNewest() throws {
        let p = dir.appendingPathComponent("console.log").path
        var logs: [String] = []
        let c = try ConsoleLog(path: p, cap: 10, log: { logs.append($0) })
        c.write(Data("0123456".utf8))
        XCTAssertEqual(text(p), "0123456")
        XCTAssertNil(text(p + ".1"))
        c.write(Data("789abcdefghijklmnopqrstu".utf8))
        // 0123456789, then abcdefghij, then klmnopqrst filled the file and moved to .1, each over the one before.
        XCTAssertEqual(text(p + ".1"), "klmnopqrst")
        XCTAssertEqual(text(p), "u")
        c.write(Data("v".utf8))
        XCTAssertEqual(text(p + ".1"), "klmnopqrst")
        XCTAssertEqual(text(p), "uv")
        XCTAssertEqual(logs, [])
        let attrs = try fm.attributesOfItem(atPath: p)
        XCTAssertEqual((attrs[.posixPermissions] as! NSNumber).intValue, 0o600)
    }

    func testAppendsToAnEarlierRunAndRotatesAFullOne() throws {
        let p = dir.appendingPathComponent("console.log").path
        fm.createFile(atPath: p, contents: Data("boot1\n".utf8))
        let c = try ConsoleLog(path: p, cap: 8, log: { _ in })
        c.write(Data("ab".utf8))
        XCTAssertEqual(text(p), "boot1\nab")
        _ = c
        let full = try ConsoleLog(path: p, cap: 8, log: { _ in })
        full.write(Data("x".utf8))
        XCTAssertEqual(text(p + ".1"), "boot1\nab")
        XCTAssertEqual(text(p), "x")
    }

    func testAFailureDropsTheRestOnce() throws {
        let p = dir.appendingPathComponent("console.log").path
        var logs: [String] = []
        let c = try ConsoleLog(path: p, cap: 4, log: { logs.append($0) })
        c.write(Data("1234".utf8))
        try fm.removeItem(at: dir)
        try fm.createDirectory(at: dir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o500])
        c.write(Data("5678".utf8))
        c.write(Data("9".utf8))
        XCTAssertEqual(logs.count, 1)
        XCTAssertTrue(logs[0].hasPrefix("warning: console: rename "), logs[0])
        try fm.setAttributes([.posixPermissions: 0o700], ofItemAtPath: dir.path)
    }

    func testOpenFailure() {
        XCTAssertThrowsError(try ConsoleLog(path: dir.appendingPathComponent("missing/c").path, cap: 1, log: { _ in }))
    }
}

final class BalloonTests: XCTestCase {
    let mib: UInt64 = 1 << 20

    func testParseBalloonTarget() throws {
        XCTAssertEqual(try parseBalloonTarget("512\n", min: 128 * mib, max: 2048 * mib), 512 * mib)
        XCTAssertEqual(try parseBalloonTarget(" 1024 ", min: 128 * mib, max: 2048 * mib), 1024 * mib)
        XCTAssertEqual(try parseBalloonTarget("1", min: 128 * mib, max: 2048 * mib), 128 * mib, "kept at the minimum")
        XCTAssertEqual(try parseBalloonTarget("4096", min: 128 * mib, max: 2048 * mib), 2048 * mib, "kept at the VM's memory")
        XCTAssertEqual(try parseBalloonTarget("99999999999999999999", min: 128 * mib, max: 2048 * mib), 2048 * mib)
        XCTAssertEqual(try parseBalloonTarget("18446744073709551615", min: 128 * mib, max: 2048 * mib), 2048 * mib)
        XCTAssertEqual(try parseBalloonTarget("1", min: 128 * mib + 1, max: 2048 * mib), 129 * mib, "whole MiB")
        XCTAssertEqual(try parseBalloonTarget("4096", min: 128 * mib, max: 2048 * mib + 5), 2048 * mib)
        for bad in ["", "0", "-5", "1.5", "512M", "x", "٣"] {
            XCTAssertThrowsError(try parseBalloonTarget(bad, min: 128 * mib, max: 2048 * mib), bad)
        }
    }

    func testControlSetsTheFileTargetOnEachApply() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("emu-vm-tests-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let file = dir.appendingPathComponent("balloon")
        var set: [UInt64] = [], logs: [String] = []
        var failure: Error?
        let c = BalloonControl(path: file.path, min: 128 * mib, max: 2048 * mib, set: {
            if let failure { throw failure }
            set.append($0)
        }, log: { logs.append($0) })

        c.apply()
        XCTAssertEqual(set, [], "no file, no change")
        try Data("512\n".utf8).write(to: file)
        c.apply()
        try Data("2048".utf8).write(to: file)
        c.apply()
        try Data("lots".utf8).write(to: file)
        c.apply()
        failure = Boom()
        try Data("256".utf8).write(to: file)
        c.apply()
        XCTAssertEqual(set, [512 * mib, 2048 * mib])
        XCTAssertEqual(logs, [
            "warning: balloon: cannot read \(file.path); target unchanged",
            "balloon: target 512 MiB of 2048 MiB",
            "balloon: target 2048 MiB of 2048 MiB",
            "warning: balloon: \(file.path) wants a positive whole number of MiB, got \"lots\"; target unchanged",
            "warning: balloon: boom; target unchanged",
        ])
    }
}
