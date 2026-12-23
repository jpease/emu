@testable import EmuVMCore
import XCTest

final class BundleTests: XCTestCase {
    var dir: URL!
    let fm = FileManager.default

    override func setUpWithError() throws {
        dir = fm.temporaryDirectory.appendingPathComponent("emu-vm-tests-\(UUID().uuidString)")
        try fm.createDirectory(at: dir, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        try fm.removeItem(at: dir)
    }

    func path(_ name: String) -> String { dir.appendingPathComponent(name).path }

    func mode(_ u: URL) throws -> Int { (try fm.attributesOfItem(atPath: u.path)[.posixPermissions] as! NSNumber).intValue }

    /// A golden of the platform (nil: one without a Platform file), with a seed.
    func golden(_ p: Platform?) throws -> VMBundle {
        let b = VMBundle(path("golden.bundle"))
        try fm.createDirectory(at: b.url, withIntermediateDirectories: true)
        if let p { try b.writePlatform(p) }
        try b.writeIdentity(machineID: Data("golden-id".utf8), mac: p == .linux ? nil : "02:00:00:00:00:01")
        fm.createFile(atPath: b.disk.path, contents: Data("disk".utf8))
        fm.createFile(atPath: b.seed.path, contents: Data("seed".utf8))
        return b
    }

    func testPlatform() throws {
        XCTAssertEqual(try golden(nil).platform(), .macOS, "a bundle from before the marker is macOS")
        let b = VMBundle(path("golden.bundle"))
        try b.writePlatform(.linux)
        XCTAssertEqual(try String(contentsOf: b.platformFile, encoding: .utf8), "linux\n")
        XCTAssertEqual(try b.platform(), .linux)
        try b.writePlatform(.macOS)
        XCTAssertEqual(try b.platform(), .macOS)
        try Data("windows\n".utf8).write(to: b.platformFile)
        XCTAssertThrowsError(try b.platform()) { XCTAssertTrue("\($0)".contains("unknown platform \"windows\"")) }
        XCTAssertThrowsError(try VMBundle(path("missing")).platform()) { XCTAssertTrue("\($0)".hasSuffix("does not exist")) }
    }

    func testProvisioningProblem() throws {
        let b = VMBundle(path("golden.bundle"))
        _ = try golden(.macOS)
        func why(built: Bool = true, host: Int = 27) throws -> String? { try b.provisioningProblem(built: built, host: host) }
        XCTAssertTrue(try why()?.contains("does not say which macOS") == true, "a bundle of an older emu-vm")
        for (os, ok) in [("27.0.0 26A1", true), ("28.1.0 27A1", true), ("26.5.0 25F1", false)] {
            try Data("\(os)\n".utf8).write(to: b.installedOS)
            XCTAssertEqual(try why() == nil, ok, os)
        }
        XCTAssertTrue(try why()?.contains("26.5.0 25F1 is older") == true)
        try Data("27.0.0 26A1\n".utf8).write(to: b.installedOS)
        XCTAssertTrue(try why(built: false, host: 26)?.contains("built without the macOS 27 SDK") == true)
        XCTAssertEqual(try why(host: 26), "the host runs macOS 26, and provisioning needs macOS 27")
        try Data("x\n".utf8).write(to: b.installedOS)
        XCTAssertThrowsError(try why())
        try b.writePlatform(.linux)
        XCTAssertTrue(try why()?.hasSuffix("is a Linux bundle") == true)
    }

    func testCloneGivesALinuxBundleAGenericIdentity() throws {
        let g = try golden(.linux)
        let s = VMBundle(path("session.bundle"))
        var asked: [Platform] = []
        _ = try cloneBundle(g, to: s, mac: nil, randomMAC: { "02:00:00:00:00:09" }) { asked.append($0); return Data("new-\($0.rawValue)".utf8) }
        XCTAssertEqual(asked, [.linux])
        XCTAssertEqual(try Data(contentsOf: s.machineID), Data("new-linux".utf8))
        XCTAssertFalse(fm.fileExists(atPath: s.mac.path), "a Linux VM has no network device")
        XCTAssertEqual(try s.platform(), .linux)
        XCTAssertEqual(try Data(contentsOf: s.disk), Data("disk".utf8))
        XCTAssertFalse(fm.fileExists(atPath: s.seed.path), "a clone never gets the seed")
        XCTAssertTrue(fm.fileExists(atPath: g.seed.path), "the golden keeps it")
        XCTAssertEqual(try Data(contentsOf: g.machineID), Data("golden-id".utf8))
        XCTAssertEqual(try mode(s.url), 0o700)
        XCTAssertEqual(try mode(s.machineID), 0o600)
    }

    func testCloneOfAnUnmarkedBundleIsMacOS() throws {
        let g = try golden(nil)
        let s = VMBundle(path("session.bundle"))
        var asked: [Platform] = []
        _ = try cloneBundle(g, to: s, mac: nil, randomMAC: { "02:00:00:00:00:09" }) { asked.append($0); return Data() }
        XCTAssertEqual(asked, [.macOS])
        XCTAssertEqual(try String(contentsOf: s.mac, encoding: .utf8), "02:00:00:00:00:09")
        let t = VMBundle(path("slot.bundle"))
        _ = try cloneBundle(g, to: t, mac: "02:00:00:00:00:03", randomMAC: { "" }) { _ in Data() }
        XCTAssertEqual(try String(contentsOf: t.mac, encoding: .utf8), "02:00:00:00:00:03")
    }

    func testCloneRefusesAMACForALinuxBundle() throws {
        let g = try golden(.linux)
        let s = VMBundle(path("session.bundle"))
        XCTAssertThrowsError(try cloneBundle(g, to: s, mac: "02:00:00:00:00:03", randomMAC: { "" }) { _ in Data() }) {
            XCTAssertTrue($0 is UsageError, "\($0)")
        }
        XCTAssertFalse(fm.fileExists(atPath: s.url.path))
    }

    func testCloneRefusesAnUnknownPlatformBeforeCopying() throws {
        let g = try golden(.linux)
        try Data("bsd".utf8).write(to: g.platformFile)
        let s = VMBundle(path("session.bundle"))
        XCTAssertThrowsError(try cloneBundle(g, to: s, mac: nil, randomMAC: { "02:00:00:00:00:09" }) { _ in Data() })
        XCTAssertFalse(fm.fileExists(atPath: s.url.path))
    }

    func raw(_ size: UInt64) throws -> String {
        let p = path("disk.raw")
        fm.createFile(atPath: p, contents: Data("boot".utf8), attributes: [.posixPermissions: 0o644])
        let h = try FileHandle(forWritingTo: URL(fileURLWithPath: p))
        try h.truncate(atOffset: size)
        try h.close()
        return p
    }

    // Linux disks are cached with full synchronization (#135); macOS disks keep the framework's default (D-500).
    func testDiskAttachmentModeByPlatform() {
        XCTAssertEqual(Platform.linux.diskAttachmentMode, .cachedFullSync)
        XCTAssertEqual(Platform.macOS.diskAttachmentMode, .frameworkDefault)
    }

    func testCreateLinuxBundle() throws {
        let image = try raw(1 << 20)
        fm.createFile(atPath: path("seed.iso"), contents: Data("cidata".utf8))
        let o = LinuxCreateOptions(bundle: path("new.bundle"), raw: image, diskGB: 2, seed: path("seed.iso"))
        var stores: [URL] = []
        try createLinuxBundle(o, machineID: Data("generic".utf8)) { url in
            stores.append(url)
            try Data("efi".utf8).write(to: url)
        }
        let b = VMBundle(o.bundle)
        XCTAssertEqual(stores, [b.efiStore])
        XCTAssertEqual(try b.platform(), .linux)
        XCTAssertEqual(try Data(contentsOf: b.machineID), Data("generic".utf8))
        XCTAssertFalse(fm.fileExists(atPath: b.mac.path))
        XCTAssertEqual(try Data(contentsOf: b.seed), Data("cidata".utf8))
        let attrs = try fm.attributesOfItem(atPath: b.disk.path)
        XCTAssertEqual((attrs[.size] as! NSNumber).uint64Value, 2 << 30, "grown to --disk-gb")
        let h = try FileHandle(forReadingFrom: b.disk)
        XCTAssertEqual(try h.read(upToCount: 4), Data("boot".utf8), "the image's contents are kept")
        try h.close()
        var st = stat()
        XCTAssertEqual(stat(b.disk.path, &st), 0)
        XCTAssertLessThan(UInt64(st.st_blocks) * 512, 1 << 30, "the growth is sparse")
        for f in [b.url, b.disk, b.efiStore, b.seed, b.platformFile] { XCTAssertEqual(try mode(f), f == b.url ? 0o700 : 0o600) }
    }

    func testCreateLinuxBundleRefusals() throws {
        let image = try raw(3 << 30)
        let small = LinuxCreateOptions(bundle: path("new.bundle"), raw: image, diskGB: 2)
        XCTAssertThrowsError(try createLinuxBundle(small, machineID: Data()) { _ in }) {
            XCTAssertTrue("\($0)".hasSuffix("is 3.0 GiB, larger than --disk-gb 2"), "\($0)")
        }
        XCTAssertThrowsError(try createLinuxBundle(LinuxCreateOptions(bundle: path("new.bundle"), raw: path("none")),
                                                   machineID: Data()) { _ in })
        XCTAssertThrowsError(try createLinuxBundle(LinuxCreateOptions(bundle: path("new.bundle"), raw: image, diskGB: 4,
                                                                      seed: path("none.iso")),
                                                   machineID: Data()) { _ in }) {
            XCTAssertTrue("\($0)".hasPrefix("the seed "), "\($0)")
        }
        XCTAssertFalse(fm.fileExists(atPath: path("new.bundle")), "nothing is created for a refused image")

        // A failure once the bundle exists removes it.
        let ok = LinuxCreateOptions(bundle: path("new.bundle"), raw: image, diskGB: 4)
        XCTAssertThrowsError(try createLinuxBundle(ok, machineID: Data()) { _ in throw Boom() })
        XCTAssertFalse(fm.fileExists(atPath: path("new.bundle")))

        try fm.createDirectory(atPath: path("new.bundle"), withIntermediateDirectories: false)
        XCTAssertThrowsError(try createLinuxBundle(ok, machineID: Data()) { _ in }) {
            XCTAssertTrue("\($0)".hasSuffix("exists"))
        }
        XCTAssertTrue(fm.fileExists(atPath: path("new.bundle")), "an existing bundle is left alone")
    }
}
