import Foundation

/// The guest platform a bundle holds, named by its `Platform` file (DECISIONS D-380). Every command branches on it.
public enum Platform: String, Equatable {
    case macOS = "macos"
    case linux
}

/// The first macOS whose Setup Assistant takes an account from the host, and whose framework can pass one.
public let provisioningMacOS = 27

/// Why this emu-vm on this host cannot provision any guest, or nil when it can. `built` says whether it was compiled
/// with an SDK that has the API; that comes first, because a newer host does not help such a build.
public func provisioningProblem(built: Bool, host: Int) -> String? {
    guard built else {
        return "this emu-vm was built without the macOS \(provisioningMacOS) SDK; build emu from source with Xcode \(provisioningMacOS) or newer"
    }
    return host >= provisioningMacOS ? nil : "the host runs macOS \(host), and provisioning needs macOS \(provisioningMacOS)"
}

/// How a guest's disk images are attached (DECISIONS D-500). `frameworkDefault` is the attachment without a caching
/// or synchronization mode; `cachedFullSync` is `cachingMode: .cached`, `synchronizationMode: .full`.
public enum DiskAttachmentMode: Equatable {
    case frameworkDefault
    case cachedFullSync
}

public extension Platform {
    /// Linux guests corrupted their ext4 root under host swap with the framework's default caching (#135); macOS
    /// guests keep the default, which has not been measured to fail.
    var diskAttachmentMode: DiskAttachmentMode {
        switch self {
        case .macOS: return .frameworkDefault
        case .linux: return .cachedFullSync
        }
    }
}

/// The files of a VM bundle. Both platforms have a disk, a machine identifier and the lock. A macOS bundle adds its MAC,
/// hardware model and auxiliary storage; a Linux bundle, whose VM has no network device, its EFI variable store, and a
/// NoCloud seed until the guest first shuts down.
public struct VMBundle {
    public let url: URL
    public init(_ path: String) { url = URL(fileURLWithPath: path) }
    func file(_ name: String) -> URL { url.appendingPathComponent(name) }
    public var platformFile: URL { file("Platform") }
    public var hardwareModel: URL { file("HardwareModel.bin") }
    public var machineID: URL { file("MachineIdentifier.bin") }
    public var aux: URL { file("AuxiliaryStorage") }
    public var efiStore: URL { file("EFIVariableStore") }
    public var disk: URL { file("Disk.img") }
    public var seed: URL { file("Seed.iso") }
    public var mac: URL { file("MACAddress.txt") }
    public var lock: URL { file("lock") }
    /// "VERSION BUILD" of the macOS `install` put on the disk. Bundles of an emu-vm before can-provision lack it.
    public var installedOS: URL { file("InstalledOS") }

    /// The bundle's platform. A bundle without a `Platform` file predates the marker and is macOS.
    public func platform() throws -> Platform {
        guard let data = FileManager.default.contents(atPath: platformFile.path) else {
            guard FileManager.default.fileExists(atPath: url.path) else { throw HostError("\(url.path) does not exist") }
            if FileManager.default.fileExists(atPath: platformFile.path) {
                throw HostError("cannot read \(platformFile.path)")
            }
            return .macOS
        }
        let s = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        guard let p = Platform(rawValue: s) else {
            throw HostError("\(platformFile.path) names an unknown platform \"\(s)\" (macos or linux)")
        }
        return p
    }

    public func writePlatform(_ p: Platform) throws {
        try Data("\(p.rawValue)\n".utf8).write(to: platformFile)
    }

    /// Why this emu-vm on this host cannot provision the bundle's macOS on its first boot, or nil when it can.
    public func provisioningProblem(built: Bool, host: Int) throws -> String? {
        if let p = EmuVMCore.provisioningProblem(built: built, host: host) { return p }
        guard try platform() == .macOS else { return "\(url.path) is a Linux bundle" }
        guard FileManager.default.fileExists(atPath: installedOS.path) else {
            return "\(url.path) does not say which macOS it holds (an older emu-vm installed it)"
        }
        let os = try String(contentsOf: installedOS, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)
        guard let major = os.split(separator: ".").first.flatMap({ Int($0) }) else {
            throw HostError("\(installedOS.path) names no macOS version: \"\(os)\"")
        }
        return major >= provisioningMacOS ? nil : "the installed macOS \(os) is older than macOS \(provisioningMacOS)"
    }

    /// Writes a machine identifier (made for the bundle's platform by the caller) and a macOS bundle's MAC.
    public func writeIdentity(machineID id: Data, mac m: String?) throws {
        try id.write(to: machineID)
        if let m { try Data(m.utf8).write(to: mac) }
    }
}

/// `clone`: copies golden to session as an APFS clone (copyItem clones on APFS, so this costs metadata only until the
/// session writes), without the golden's seed, then gives the copy a fresh identity: `newMachineID` makes one for the
/// golden's platform, and a macOS clone gets the MAC `mac`, or `randomMAC`'s without one; a Linux golden takes none.
/// Returns the stage durations.
public func cloneBundle(_ golden: VMBundle, to session: VMBundle, mac: String?, randomMAC: () -> String,
                        newMachineID: (Platform) -> Data) throws -> CloneStages {
    let platform = try golden.platform()
    guard mac == nil || platform == .macOS else { throw UsageError("a Linux bundle takes no --mac: its VM has no network device") }
    let fm = FileManager.default
    let t0 = monotonicNS()
    try fm.copyItem(at: golden.url, to: session.url)
    if fm.fileExists(atPath: session.seed.path) { try fm.removeItem(at: session.seed) }
    let t1 = monotonicNS()
    try session.writeIdentity(machineID: newMachineID(platform), mac: platform == .macOS ? mac ?? randomMAC() : nil)
    let t2 = monotonicNS()
    try restrictBundle(session.url)
    return CloneStages(copy: t1 - t0, identity: t2 - t1, restrict: monotonicNS() - t2)
}

/// `linux-create`'s work without Virtualization.framework: the caller passes the machine identifier and a function that
/// creates the EFI variable store at a URL. The raw image is cloned in as the disk and grown sparsely to `o.diskGB`; the
/// seed, when given, is copied in. A failure removes the partial bundle.
public func createLinuxBundle(_ o: LinuxCreateOptions, machineID: Data, createEFIStore: (URL) throws -> Void) throws {
    let fm = FileManager.default
    let b = VMBundle(o.bundle)
    if fm.fileExists(atPath: b.url.path) { throw HostError("\(b.url.path) exists") }
    let size = try imageSize(o.raw, "the raw image")
    let want = o.diskGB << 30
    guard size <= want else {
        throw HostError("\(o.raw) is \(gib(size)), larger than --disk-gb \(o.diskGB)")
    }
    if let seed = o.seed { _ = try imageSize(seed, "the seed") }
    try fm.createDirectory(at: b.url, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    do {
        try fm.copyItem(at: URL(fileURLWithPath: o.raw), to: b.disk)
        let disk = try FileHandle(forWritingTo: b.disk)
        defer { try? disk.close() }
        try disk.truncate(atOffset: want)
        try createEFIStore(b.efiStore)
        try b.writePlatform(.linux)
        try b.writeIdentity(machineID: machineID, mac: nil)
        if let seed = o.seed { try fm.copyItem(at: URL(fileURLWithPath: seed), to: b.seed) }
        try restrictBundle(b.url)
    } catch {
        try? fm.removeItem(at: b.url)
        throw error
    }
}

/// The size of a regular file the user named, or a HostError saying what is wrong with it.
func imageSize(_ path: String, _ what: String) throws -> UInt64 {
    var st = stat()
    guard stat(path, &st) == 0 else { throw HostError("\(what) \(path): \(errnoText())") }
    guard st.st_mode & S_IFMT == S_IFREG else { throw HostError("\(what) \(path) is not a regular file") }
    return UInt64(st.st_size)
}
