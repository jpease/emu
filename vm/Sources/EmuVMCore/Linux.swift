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
