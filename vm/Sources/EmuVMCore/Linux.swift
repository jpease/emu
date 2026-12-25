import Foundation

/// The guest's virtio console, written to a file of at most `cap` bytes (DECISIONS D-382). When the file is full it
/// becomes FILE.1, replacing an older one, and a new FILE starts, so the console takes at most twice the cap on disk
/// and the newest output is always kept. Both files are owner-only. Call `write` from one queue only.
public final class ConsoleLog {
    let path: String
    let cap: UInt64
    let log: (String) -> Void
    var fd: Int32 = -1
    var size: UInt64 = 0
    var broken = false

    /// Opens path for appending, creating it 0600. An existing file already at the cap is rotated first.
    public init(path: String, cap: UInt64, log: @escaping (String) -> Void) throws {
        precondition(cap > 0)
        (self.path, self.cap, self.log) = (path, cap, log)
        try open()
        if size >= cap { try rotate() }
    }

    deinit { if fd >= 0 { close(fd) } }

    func open() throws {
        fd = Darwin.open(path, O_WRONLY | O_CREAT | O_APPEND | O_CLOEXEC, 0o600)
        guard fd >= 0 else { throw HostError("open \(path): \(errnoText())") }
        var st = stat()
        guard fstat(fd, &st) == 0 else { throw HostError("fstat \(path): \(errnoText())") }
        size = UInt64(st.st_size)
    }

    func rotate() throws {
        guard rename(path, path + ".1") == 0 else { throw HostError("rename \(path): \(errnoText())") }
        close(fd)
        fd = -1
        try open()
    }

    /// Appends data, rotating at the cap. After the first failure the console is dropped, with one log line, so a
    /// full volume never stalls the guest's console.
    public func write(_ data: Data) {
        var rest = data[...]
        while !rest.isEmpty, !broken {
            do {
                if size >= cap { try rotate() }
                let chunk = rest.prefix(Int(min(cap - size, UInt64(rest.count))))
                try writeAll(chunk)
                size += UInt64(chunk.count)
                rest = rest.dropFirst(chunk.count)
            } catch {
                broken = true
                log("warning: console: \(error); dropping the rest of the guest's console")
            }
        }
    }

    func writeAll(_ chunk: Data) throws {
        var rest = chunk[...]
        while !rest.isEmpty {
            let n = rest.withUnsafeBytes { Darwin.write(fd, $0.baseAddress, $0.count) }
            if n < 0, errno == EINTR { continue }
            guard n > 0 else { throw HostError("write \(path): \(errnoText())") }
            rest = rest.dropFirst(n)
        }
    }
}

/// Reads a balloon target: a whole number of MiB, surrounding white space allowed. Returns it in bytes, clamped to
/// [min, max] on whole MiB (the framework's unit): min rounded up, max rounded down.
public func parseBalloonTarget(_ text: String, min lo: UInt64, max hi: UInt64) throws -> UInt64 {
    let s = text.trimmingCharacters(in: .whitespacesAndNewlines)
    // Digits beyond UInt64 are a target above any VM's memory.
    guard !s.isEmpty, s.allSatisfy(\.isASCII), s.allSatisfy(\.isNumber), UInt64(s) ?? .max > 0 else {
        throw HostError("wants a positive whole number of MiB, got \"\(s)\"")
    }
    let mib = UInt64(s) ?? .max
    let mib1: UInt64 = 1 << 20
    let top = hi / mib1 * mib1, bottom = (lo + mib1 - 1) / mib1 * mib1
    // Compared in MiB first, so a huge number cannot overflow the shift.
    let bytes = mib > top >> 20 ? top : mib << 20
    return Swift.min(Swift.max(bytes, bottom), top)
}

/// `run --balloon FILE` (DECISIONS D-381): on each SIGUSR2, `apply` reads the target from FILE and sets the guest's
/// memory balloon to it, so the guest hands memory above the target back to the host. A missing or bad file leaves
/// the target where it is.
public final class BalloonControl {
    let path: String
    let min: UInt64, max: UInt64
    let set: (UInt64) throws -> Void
    let log: (String) -> Void

    /// min and max bound the target in bytes: the framework's smallest VM memory and the VM's memory.
    public init(path: String, min: UInt64, max: UInt64, set: @escaping (UInt64) throws -> Void,
                log: @escaping (String) -> Void) {
        (self.path, self.min, self.max, self.set, self.log) = (path, min, max, set, log)
    }

    public func apply() {
        do {
            guard let data = FileManager.default.contents(atPath: path) else {
                throw HostError("cannot read \(path)")
            }
            let target: UInt64
            do {
                target = try parseBalloonTarget(String(decoding: data, as: UTF8.self), min: min, max: max)
            } catch {
                throw HostError("\(path) \(error)")
            }
            try set(target)
            log("balloon: target \(target >> 20) MiB of \(max >> 20) MiB")
        } catch {
            log("warning: balloon: \(error); target unchanged")
        }
    }
}
