import Network
import XCTest
@testable import Spike

final class Tests: XCTestCase {
    func testLogic() { XCTAssertEqual(names().count, 2) }

    /// A server and a client on the loopback, by address and by name: what an app's networking tests do.
    func testLoopbackServer() async throws {
        let l = try NWListener(using: .tcp, on: .any)
        let ready = expectation(description: "listening")
        l.stateUpdateHandler = { if case .ready = $0 { ready.fulfill() } }
        l.newConnectionHandler = { c in
            c.start(queue: .global())
            c.receive(minimumIncompleteLength: 1, maximumLength: 4096) { _, _, _, _ in
                c.send(content: Data("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok".utf8), completion: .contentProcessed { _ in c.cancel() })
            }
        }
        l.start(queue: .global())
        await fulfillment(of: [ready], timeout: 20)
        let url = { (h: String) in URL(string: "http://\(h):\(l.port!.rawValue)/")! }
        // The system's proxy settings decide where each goes, so what they answer is recorded; without a proxy both must work.
        for host in ["127.0.0.1", "localhost"] {
            let r = try? await URLSession.shared.data(from: url(host))
            print("SIM URLSession.shared to a server on \(host):", (r?.1 as? HTTPURLResponse)?.statusCode ?? 0)
        }
        let direct = URLSessionConfiguration.ephemeral
        direct.connectionProxyDictionary = [:]
        for host in ["127.0.0.1", "localhost"] {
            let (d, _) = try await URLSession(configuration: direct).data(from: url(host))
            XCTAssertEqual(String(decoding: d, as: UTF8.self), "ok", host)
        }
    }

    /// Recorded, not asserted: how the simulator sees the network.
    func testRecordNetwork() async {
        let m = NWPathMonitor(), got = expectation(description: "path")
        got.assertForOverFulfill = false
        m.pathUpdateHandler = { print("SIM NWPathMonitor", $0.status, $0.availableInterfaces.map(\.name)); got.fulfill() }
        m.start(queue: .global())
        await fulfillment(of: [got], timeout: 20)
        do {
            let (_, r) = try await URLSession.shared.data(from: URL(string: "https://github.com")!)
            print("SIM URLSession github.com", (r as! HTTPURLResponse).statusCode)
        } catch { print("SIM URLSession github.com", (error as NSError).domain, (error as NSError).code, error.localizedDescription) }
    }
}
