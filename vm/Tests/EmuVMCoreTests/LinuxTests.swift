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
