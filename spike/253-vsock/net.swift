import Foundation
import Network
let m = NWPathMonitor(); let g = DispatchSemaphore(value: 0)
m.pathUpdateHandler = { p in print("NWPathMonitor:", p.status, p.availableInterfaces.map(\.name)); g.signal() }
m.start(queue: .global()); g.wait()
let d = DispatchSemaphore(value: 0)
URLSession.shared.dataTask(with: URL(string: "http://github.com")!) { _, r, e in
    print("URLSession.shared:", (r as? HTTPURLResponse)?.statusCode ?? 0, (e as NSError?).map { "\($0.domain) \($0.code)" } ?? ""); d.signal()
}.resume(); d.wait()
