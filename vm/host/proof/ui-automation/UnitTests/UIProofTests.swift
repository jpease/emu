import XCTest
@testable import UIProof

/// The control: hosted in the app, so it needs the signing, the desktop session and testmanagerd, but not Automation Mode.
final class UIProofTests: XCTestCase {
    func testClickChangesTheLabel() {
        var state = ProofState()
        XCTAssertEqual(state.label, "waiting")
        state.click()
        XCTAssertEqual(state.label, "clicked")
        XCTAssertEqual(Bundle.main.bundleIdentifier, "dev.emu.uiproof.UIProof")
    }
}
