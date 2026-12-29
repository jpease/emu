import Foundation

// ssh to a Linux guest, which has no network device (DECISIONS D-565). `run --ssh-socket PATH` listens on PATH, an
// owner-only Unix socket that is this VM's alone, and answers each client with one descriptor connected to the guest's
// sshd on vsock (SSHSocket). `ssh-connect PATH`, ssh's ProxyCommand, takes that descriptor and passes it on to ssh
// (ProxyUseFdpass), so neither process carries the connection's bytes.

/// The guest's vsock port that sshd listens on.
public let guestSSHPort: UInt32 = 22

/// One open connection to the guest: its descriptor, and what closes it.
public struct GuestConnection {
    let fd: Int32
    let close: () -> Void
    public init(fd: Int32, close: @escaping () -> Void) { (self.fd, self.close) = (fd, close) }
}

/// The server's side of `run --ssh-socket`. Everything runs on `queue`, the VM's.
public final class SSHSocket {
    /// How often one client's dial is tried, `dialPause` seconds apart: the framework refuses a connection now and then,
    /// and every one while the guest's sshd is not listening yet.
    public static let dialTries = 5
    public static let dialPause: TimeInterval = 0.2

    public typealias Dial = (@escaping (Result<GuestConnection, Error>) -> Void) -> Void

    let listener: Int32
    let source: DispatchSourceRead
    let queue: DispatchQueue
    let dial: Dial
    /// The clients that have their descriptor and have not closed yet.
    var held: [Int32: DispatchSourceRead] = [:]

    /// Listens on `path`, which must not exist. `dial` opens a connection to the guest and answers on `queue`.
    public init(path: String, queue: DispatchQueue = .main, dial: @escaping Dial) throws {
        (self.queue, self.dial) = (queue, dial)
        listener = try unixSocket(path) { fd, addr, len in
            let old = umask(0o177)
            defer { umask(old) }
            return bind(fd, addr, len) == 0 && listen(fd, 64) == 0
        }
        _ = fcntl(listener, F_SETFL, O_NONBLOCK)
        source = DispatchSource.makeReadSource(fileDescriptor: listener, queue: queue)
        source.setEventHandler { [weak self] in self?.accept() }
        let fd = listener
        source.setCancelHandler { Darwin.close(fd) }
        source.resume()
    }

    deinit {
        source.cancel()
        held.values.forEach { $0.cancel() }
    }

    func accept() {
        while true {
            let client = Darwin.accept(listener, nil, nil)
            guard client >= 0 else { return }
            _ = fcntl(client, F_SETFD, FD_CLOEXEC)
            _ = fcntl(client, F_SETFL, 0) // macOS hands the listener's O_NONBLOCK on
            var uid: uid_t = 0, gid: gid_t = 0
            guard getpeereid(client, &uid, &gid) == 0, uid == geteuid() else {
                Darwin.close(client)
                continue
            }
            connect(client, tries: Self.dialTries)
        }
    }

    func connect(_ client: Int32, tries: Int) {
        dial { [weak self] result in
            guard let self else { return }
            switch result {
            case .success(let guest):
                guard sendDescriptor(guest.fd, over: client) else {
                    guest.close()
                    Darwin.close(client)
                    return
                }
                self.hold(client, guest)
            case .failure:
                // Not logged: the client's ssh says that it failed, and a booting guest refuses many.
                guard tries > 1 else {
                    Darwin.close(client)
                    return
                }
                self.queue.asyncAfter(deadline: .now() + Self.dialPause) { [weak self] in
                    self?.connect(client, tries: tries - 1)
                }
            }
        }
    }

    /// Keeps emu-vm's own copy of the guest's connection open until the client closes, which it does once ssh has the
    /// descriptor: macOS can tear down a socket whose only references are descriptors in flight, and ssh then reads
    /// the end of the connection before the guest's first byte (D-565).
    func hold(_ client: Int32, _ guest: GuestConnection) {
        let src = DispatchSource.makeReadSource(fileDescriptor: client, queue: queue)
        // Not through src: once deinit has let go of the sources, an event that was on its way would find it gone.
        src.setEventHandler { [weak self] in self?.held.removeValue(forKey: client)?.cancel() }
        src.setCancelHandler {
            guest.close()
            Darwin.close(client)
        }
        held[client] = src
        src.resume()
    }
}

/// How long `ssh-connect` waits for its descriptor: past every try of the server's dial, and the bound for one the
/// guest never answers.
public let sshConnectTimeout = 10

/// `ssh-connect PATH`: takes a descriptor from the server at `path` and passes it to ssh over `ssh` (its standard
/// output, a socket). Returns once ssh has it, which ssh shows by closing its end: the references held here and, until
/// this process exits, by the server keep the connection alive while it is in flight.
public func sshConnect(_ path: String, ssh: Int32 = STDOUT_FILENO, timeout: Int = sshConnectTimeout) throws {
    let server = try unixSocket(path) { fd, addr, len in connect(fd, addr, len) == 0 }
    defer { close(server) }
    var limit = timeval(tv_sec: timeout, tv_usec: 0)
    _ = setsockopt(server, SOL_SOCKET, SO_RCVTIMEO, &limit, socklen_t(MemoryLayout<timeval>.size))
    guard let guest = receiveDescriptor(from: server) else { throw HostError("the guest does not answer on vsock port \(guestSSHPort)") }
    defer { close(guest) }
    guard sendDescriptor(guest, over: ssh) else { throw HostError("passing the connection to ssh: \(errnoText())") }
    var byte: UInt8 = 0
    while true {
        let n = read(ssh, &byte, 1)
        if n > 0 || n < 0 && errno == EINTR { continue }
        return
    }
}

/// A close-on-exec Unix stream socket that `open` has bound or connected to `path`.
func unixSocket(_ path: String, _ open: (Int32, UnsafePointer<sockaddr>, socklen_t) -> Bool) throws -> Int32 {
    var addr = sockaddr_un()
    addr.sun_family = sa_family_t(AF_UNIX)
    guard path.utf8.count < MemoryLayout.size(ofValue: addr.sun_path) else { throw HostError("\(path): too long for a Unix socket") }
    withUnsafeMutableBytes(of: &addr.sun_path) { $0.copyBytes(from: path.utf8) }
    let fd = socket(AF_UNIX, SOCK_STREAM, 0)
    guard fd >= 0 else { throw HostError("socket: \(errnoText())") }
    _ = fcntl(fd, F_SETFD, FD_CLOEXEC)
    let ok = withUnsafePointer(to: &addr) {
        $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { open(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
    }
    guard ok else {
        let e = errno
        close(fd)
        throw HostError("\(path): \(errnoText(e))")
    }
    return fd
}

// One descriptor in a control message: a cmsghdr (12 bytes) and the descriptor, CMSG_LEN(4) and CMSG_SPACE(4), whose
// macros Swift does not import.
private let controlSize = 16
private let controlData = 12

/// Runs `body` with a message of one byte and room for one descriptor.
private func withDescriptorMessage<T>(_ body: (inout msghdr, UnsafeMutableRawPointer) -> T) -> T {
    var byte: UInt8 = 0
    return withUnsafeMutableBytes(of: &byte) { b in
        var iov = iovec(iov_base: b.baseAddress, iov_len: 1)
        return withUnsafeMutablePointer(to: &iov) { iov in
            withUnsafeTemporaryAllocation(byteCount: controlSize, alignment: MemoryLayout<cmsghdr>.alignment) { control in
                control.initializeMemory(as: UInt8.self, repeating: 0)
                let base = control.baseAddress!
                var m = msghdr(msg_name: nil, msg_namelen: 0, msg_iov: iov, msg_iovlen: 1, msg_control: base,
                               msg_controllen: socklen_t(controlSize), msg_flags: 0)
                return body(&m, base)
            }
        }
    }
}

/// Sends `fd` with one byte over the connected Unix socket `sock`, as ssh's ProxyUseFdpass takes it.
func sendDescriptor(_ fd: Int32, over sock: Int32) -> Bool {
    withDescriptorMessage { m, control in
        control.storeBytes(of: cmsghdr(cmsg_len: socklen_t(controlSize), cmsg_level: SOL_SOCKET, cmsg_type: SCM_RIGHTS),
                           as: cmsghdr.self)
        control.storeBytes(of: fd, toByteOffset: controlData, as: Int32.self)
        while true {
            let n = sendmsg(sock, &m, 0)
            if n < 0, errno == EINTR { continue }
            return n == 1
        }
    }
}

/// The descriptor the next message on `sock` carries, close-on-exec; nil at its end, at its timeout or without one.
func receiveDescriptor(from sock: Int32) -> Int32? {
    withDescriptorMessage { m, control in
        var n = recvmsg(sock, &m, 0)
        while n < 0, errno == EINTR { n = recvmsg(sock, &m, 0) }
        guard n == 1, m.msg_controllen >= socklen_t(controlSize) else { return nil }
        let h = control.load(as: cmsghdr.self)
        guard h.cmsg_level == SOL_SOCKET, h.cmsg_type == SCM_RIGHTS, h.cmsg_len == socklen_t(controlSize) else { return nil }
        let fd = control.load(fromByteOffset: controlData, as: Int32.self)
        _ = fcntl(fd, F_SETFD, FD_CLOEXEC)
        return fd
    }
}
