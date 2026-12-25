import XCTest

final class UIProofUITests: XCTestCase {
    @MainActor
    func testClickingTheButtonChangesTheLabel() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launch()
        let clicked = app.staticTexts.matching(NSPredicate(format: "identifier == 'proof-label' AND value == 'clicked'")).firstMatch
        XCTAssertTrue(app.buttons["proof-button"].waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertFalse(clicked.exists)
        app.buttons["proof-button"].click()
        XCTAssertTrue(clicked.waitForExistence(timeout: 10), app.debugDescription)
    }
}
