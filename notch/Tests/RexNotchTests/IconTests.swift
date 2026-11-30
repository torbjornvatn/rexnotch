import XCTest
@testable import RexNotch

final class IconTests: XCTestCase {
    @MainActor
    func testOpenCodeAgentUsesBundledIcon() throws {
        let icon = try XCTUnwrap(agentBundle("opencode"))
        XCTAssertEqual(icon, "opencode")
        XCTAssertNotNil(AppIcon.icon(icon))
    }
}
