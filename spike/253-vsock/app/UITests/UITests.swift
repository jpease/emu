import XCTest

final class UITests: XCTestCase {
    func testLaunch() {
        let app = XCUIApplication()
        app.launch()
        XCTAssertTrue(app.staticTexts["hello 2"].waitForExistence(timeout: 60))
    }
}
