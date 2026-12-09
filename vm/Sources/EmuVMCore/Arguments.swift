import Foundation

public let usage = """
usage: emu-vm COMMAND [ARGS]

Runs one macOS VM on Virtualization.framework for emu. Every command runs in the foreground.

commands:
  ipsw-url
      Print the URL of the newest restore image this host supports.
  install BUNDLE IPSW [--disk-gb N] [--cpus N] [--mem-gb N]
      Create BUNDLE and install macOS from IPSW onto a sparse disk of N GB (default 150). The installer VM gets
      the image's minimum CPUs and memory unless --cpus or --mem-gb ask for more.
  clone GOLDEN SESSION [--mac MAC]
      Copy GOLDEN to SESSION as an APFS clone with a fresh machine identifier, and a random MAC or MAC, which must
      be a locally administered unicast address such as 02:00:00:00:00:01.
  run BUNDLE --cpus N --mem-gb N [--deadline UNIX] [--min-free BYTES] [--grace SECONDS] [--slot-fd FD]
             [--share TAG=PATH[:ro]]... [--save STATE] [--restore STATE] [--gui]
      Boot BUNDLE, or resume it from STATE with --restore, and wait for the guest to stop.
  help
      Print this text.

run:
  --deadline UNIX   at this time (epoch seconds), pause the VM, then stop it
  --min-free BYTES  measure the free space on BUNDLE's volume every second; below BYTES, pause the VM, then stop it
  --grace SECONDS   how long a requested guest shutdown may take before the stop is forced (default 30)
  --slot-fd FD      an inherited descriptor of an emu slot file: locked and held open until emu-vm exits
  --share TAG=PATH  a virtiofs share; the guest mounts it with mount_virtiofs TAG DIR (:ro for read-only)
  --save STATE      on SIGUSR1, pause the VM, save its state to STATE and exit
  --gui             show the display in a window

  run holds an exclusive flock on BUNDLE/lock until it exits and refuses a bundle another process holds. It
  refuses to start once the deadline has passed or the volume is below the floor. Once the VM runs, run prints
  one JSON line on stdout: {"bundle":...,"mac":...,"pid":...}. The guest's NAT address is the DHCP lease for its
  MAC in /var/db/dhcpd_leases.

  SIGINT, SIGTERM and the exit of the parent process ask the guest to shut down (the framework's stop request);
  the stop is forced after the grace period, or at once by a second SIGINT or SIGTERM. A macOS guest with nobody
  logged in to its desktop ignores the request, so a requested stop of such a guest ends forced (status 5, or 6
  after the parent's exit). To shut it down cleanly, run `sudo shutdown -h now` in it and wait for status 0.

  Unless run leads its process group, it moves to a session of its own, so signals sent to its parent's group
  (a terminal's ^C or hangup) reach the parent only; the parent's exit then stops the guest. run ignores SIGHUP
  and SIGPIPE.

exit status:
  0  the guest shut down, or its state was saved
  1  error
  2  usage error
  3  stopped at --deadline
  4  stopped below --min-free
  5  stop forced after the grace period or by a second signal
  6  the parent process exited: the guest was stopped (on request or forced), or never started

"""

/// A command line emu-vm cannot run; main prints it with exit status 2.
public struct UsageError: Error, Equatable, CustomStringConvertible {
    public let description: String
    public init(_ d: String) { description = d }
}

public struct Share: Equatable {
    public var tag: String
    public var path: String
    public var readOnly: Bool
}

public struct InstallOptions: Equatable {
    public var bundle: String
    public var ipsw: String
    public var diskGB: UInt64 = 150
    public var cpus: Int?
    public var memGB: UInt64?
}

public struct CloneOptions: Equatable {
    public var golden: String
    public var session: String
    /// Normalised to lower-case hex octets; nil means a random locally administered MAC.
    public var mac: String?
}

public struct RunOptions: Equatable {
    public var bundle: String
    public var cpus: Int
    public var memGB: UInt64
    public var limits = Limits()
    public var slotFD: Int32?
    public var shares: [Share] = []
    public var save: String?
    public var restore: String?
    public var gui = false
}

public enum Command: Equatable {
    case help
    case ipswURL
    case install(InstallOptions)
    case clone(CloneOptions)
    case run(RunOptions)
}

let installUsage = "usage: emu-vm install BUNDLE IPSW [--disk-gb N] [--cpus N] [--mem-gb N]"
let cloneUsage = "usage: emu-vm clone GOLDEN SESSION [--mac MAC]"
let runUsage = "usage: emu-vm run BUNDLE --cpus N --mem-gb N [--deadline UNIX] [--min-free BYTES] [--grace SECONDS] " +
    "[--slot-fd FD] [--share TAG=PATH[:ro]]... [--save STATE] [--restore STATE] [--gui]"

/// Parses emu-vm's arguments, without the program name.
public func parse(_ args: [String]) throws -> Command {
    guard let cmd = args.first else { throw UsageError("no command (emu-vm help lists them)") }
    let rest = args.dropFirst()
    switch cmd {
    case "help", "--help", "-h":
        return .help
    case "ipsw-url":
        let f = try Flags(rest, command: cmd, valued: [], switches: [])
        if f.help { return .help }
        guard f.positional.isEmpty else { throw UsageError("usage: emu-vm ipsw-url") }
        return .ipswURL
    case "install":
        let f = try Flags(rest, command: cmd, valued: ["--disk-gb", "--cpus", "--mem-gb"], switches: [])
        if f.help { return .help }
        guard f.positional.count == 2 else { throw UsageError(installUsage) }
        var o = InstallOptions(bundle: f.positional[0], ipsw: f.positional[1])
        if let v = try f.one("--disk-gb") { o.diskGB = try positive("--disk-gb", v) }
        o.cpus = try f.one("--cpus").map { try positive("--cpus", $0) }
        o.memGB = try f.one("--mem-gb").map { try positive("--mem-gb", $0) }
        return .install(o)
    case "clone":
        let f = try Flags(rest, command: cmd, valued: ["--mac"], switches: [])
        if f.help { return .help }
        guard f.positional.count == 2 else { throw UsageError(cloneUsage) }
        return .clone(CloneOptions(golden: f.positional[0], session: f.positional[1],
                                   mac: try f.one("--mac").map(parseSessionMAC)))
    case "run":
        let f = try Flags(rest, command: cmd,
                          valued: ["--cpus", "--mem-gb", "--deadline", "--min-free", "--grace", "--slot-fd", "--share",
                                   "--save", "--restore"],
                          switches: ["--gui"])
        if f.help { return .help }
        guard f.positional.count == 1 else { throw UsageError(runUsage) }
        guard let cpus = try f.one("--cpus"), let mem = try f.one("--mem-gb") else {
            throw UsageError("run needs --cpus and --mem-gb\n\(runUsage)")
        }
        var o = RunOptions(bundle: f.positional[0], cpus: try positive("--cpus", cpus), memGB: try positive("--mem-gb", mem))
        o.limits.deadline = try f.one("--deadline").map { try positive("--deadline", $0) }
        o.limits.minFree = try f.one("--min-free").map { try positive("--min-free", $0) }
        if let v = try f.one("--grace") { o.limits.grace = TimeInterval(try positive("--grace", v) as Int) }
        if let v = try f.one("--slot-fd") {
            let fd: Int32 = try positive("--slot-fd", v)
            guard fd > 2 else { throw UsageError("--slot-fd \(fd) is standard input, output or error") }
            o.slotFD = fd
        }
        o.shares = try (f.values["--share"] ?? []).map(parseShare)
        o.save = try f.one("--save")
        o.restore = try f.one("--restore")
        o.gui = f.switches.contains("--gui")
        return .run(o)
    default:
        throw UsageError("unknown command \(cmd) (emu-vm help lists them)")
    }
}

/// One subcommand's arguments: flags with a value, switches, and positional arguments in order.
struct Flags {
    var positional: [String] = []
    var values: [String: [String]] = [:]
    var switches: Set<String> = []
    var help = false

    init(_ args: ArraySlice<String>, command: String, valued: Set<String>, switches allowed: Set<String>) throws {
        var it = args.makeIterator()
        while let a = it.next() {
            if a == "--help" || a == "-h" {
                help = true
            } else if valued.contains(a) {
                guard let v = it.next() else { throw UsageError("\(a) needs a value") }
                values[a, default: []].append(v)
            } else if allowed.contains(a) {
                switches.insert(a)
            } else if a.hasPrefix("-") && a.count > 1 {
                throw UsageError("\(command): unknown flag \(a)")
            } else {
                positional.append(a)
            }
        }
    }

    /// The value of a flag that may be given once.
    func one(_ flag: String) throws -> String? {
        guard let v = values[flag] else { return nil }
        guard v.count == 1 else { throw UsageError("\(flag) is given more than once") }
        return v[0]
    }
}

func positive<T: FixedWidthInteger>(_ flag: String, _ s: String) throws -> T {
    guard s.allSatisfy(\.isASCII), s.allSatisfy(\.isNumber), let n = T(s), n > 0 else {
        throw UsageError("\(flag) needs a positive integer, got \(s)")
    }
    return n
}

/// Parses TAG=PATH[:ro]. The tag's rules are Virtualization.framework's, checked when the VM is configured.
func parseShare(_ spec: String) throws -> Share {
    guard let eq = spec.firstIndex(of: "="), eq != spec.startIndex else {
        throw UsageError("--share wants TAG=PATH[:ro], got \(spec)")
    }
    var path = String(spec[spec.index(after: eq)...])
    let readOnly = path.hasSuffix(":ro")
    if readOnly { path.removeLast(3) }
    guard !path.isEmpty else { throw UsageError("--share wants TAG=PATH[:ro], got \(spec)") }
    return Share(tag: String(spec[..<eq]), path: path, readOnly: readOnly)
}

/// Checks a fixed session MAC: six hex octets, unicast and locally administered, so it cannot collide with a
/// vendor's address. Returns it in lower case.
public func parseSessionMAC(_ s: String) throws -> String {
    let parts = s.split(separator: ":", omittingEmptySubsequences: false)
    var octets: [UInt8] = []
    for p in parts {
        guard p.count == 2, p.allSatisfy(\.isHexDigit), let o = UInt8(p, radix: 16) else { break }
        octets.append(o)
    }
    guard parts.count == 6, octets.count == 6 else {
        throw UsageError("--mac wants six hex octets such as 02:00:00:00:00:01, got \(s)")
    }
    guard octets[0] & 0x01 == 0 else { throw UsageError("--mac \(s) is a multicast address") }
    guard octets[0] & 0x02 != 0 else {
        throw UsageError("--mac \(s) is not locally administered (set bit 1 of the first octet, as in 02:...)")
    }
    return octets.map { String(format: "%02x", $0) }.joined(separator: ":")
}
