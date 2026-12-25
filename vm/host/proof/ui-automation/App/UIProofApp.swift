import SwiftUI

@main
struct UIProofApp: App {
    var body: some Scene {
        WindowGroup { ProofView() }
    }
}

struct ProofView: View {
    @State private var state = ProofState()

    var body: some View {
        VStack(spacing: 20) {
            Text(state.label).accessibilityIdentifier("proof-label")
            Button("Click me") { state.click() }.accessibilityIdentifier("proof-button")
        }
        .frame(width: 320, height: 200)
    }
}

struct ProofState {
    private(set) var label = "waiting"
    mutating func click() { label = "clicked" }
}
