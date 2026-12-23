import OrderedCollections
import SwiftUI

public func names() -> OrderedSet<String> { ["one", "two"] }

@main struct SpikeApp: App {
    var body: some Scene { WindowGroup { Text("hello \(names().count)") } }
}
