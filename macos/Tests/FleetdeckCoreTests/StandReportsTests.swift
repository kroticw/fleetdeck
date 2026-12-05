import Foundation
import Testing
@testable import FleetdeckCore

private func json(_ value: some Encodable) throws -> [String: Any] {
    let data = try JSONEncoder().encode(value)
    return try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
}

@Test func theLegacyBarIsTheWidthItTakesFromTheList() throws {
    let legacy = StandScrolling(documentHeight: 680.5, clipHeight: 400, scrollViewWidth: 300, clipWidth: 283, overlay: false)
    #expect(legacy.scrollbarWidth == 17)
    #expect(legacy.scrollHeight == 681)
    let overlay = StandScrolling(documentHeight: 680.5, clipHeight: 400, scrollViewWidth: 300, clipWidth: 300, overlay: true)
    #expect(overlay.scrollbarWidth == 0)
    let said = try json(overlay)
    // The window logs a report with no report field as its scrolling.
    #expect(said["report"] == nil)
    #expect(said["surface"] as? String == "sessions")
    #expect(said["scrollerStyle"] as? String == "overlay")
}

@Test func groundsAreWrittenInTheWordsTheStandCompares() {
    let clear = StandGround(selector: "HostingScrollView", color: nil, gradient: false, cornerRadius: 0, shadowOpacity: 0, shadowRadius: 3)
    #expect(clear == StandGround(selector: "HostingScrollView", color: (1, 1, 1, 0), gradient: false, cornerRadius: 0, shadowOpacity: 0, shadowRadius: 0))
    #expect(clear.background == "rgba(0, 0, 0, 0)")
    #expect(clear.image == "none")
    #expect(clear.radius == "0px")
    #expect(clear.shadow == "none")
    let painted = StandGround(selector: "body", color: (0.1176, 0.1176, 0.1176, 1), gradient: true, cornerRadius: 12.5, shadowOpacity: 0.3, shadowRadius: 4)
    #expect(painted.background == "rgb(30, 30, 30)")
    #expect(painted.image == "gradient")
    #expect(painted.radius == "12.5px")
    #expect(painted.shadow == "opacity 0.3 blur 4px")
    #expect(cssColor(red: 1, green: 0, blue: 0, alpha: 0.5) == "rgba(255, 0, 0, 0.5)")
}

@Test func anOpenPanelSaysOnlyWhatDoesNotFit() throws {
    let boxes = [
        StandBox(element: "HostingScrollView", left: 0, top: 0, right: 348, bottom: 900, contentWidth: 348, roomWidth: 348),
        StandBox(element: "SwiftUIAppKitButton", left: 320, top: 10, right: 336, bottom: 24),
        StandBox(element: "Wide", left: 0, top: 0, right: 360, bottom: 20),
        StandBox(element: "SideScroll", left: 0, top: 0, right: 300, bottom: 20, contentWidth: 420, roomWidth: 300),
    ]
    let r = StandOverflow(width: 348, folded: false, boxes: boxes, unfold: nil)
    #expect(r.overflowing.map(\.element) == ["Wide", "SideScroll"])
    #expect(r.scrollWidth == 360)
    let said = try json(r)
    #expect(said["report"] as? String == "overflow")
    #expect(said["shown"] == nil)
    #expect(said.keys.contains("unfold") == false)
}

@Test func aFoldedStripSaysWhatItShowsAndItsUnfoldControl() throws {
    let boxes = [
        StandBox(element: "SwiftUIAppKitButton", left: 6, top: 8, right: 42, bottom: 44),
        StandBox(element: "Offstage", left: 60, top: 8, right: 70, bottom: 20),
    ]
    let unfold = StandUnfold(left: 6, top: 8, right: 42, bottom: 44, reachable: true)
    let r = StandOverflow(width: 48, folded: true, boxes: boxes, unfold: unfold)
    #expect(r.shown == ["SwiftUIAppKitButton"])
    #expect(r.overflowing.map(\.element) == ["Offstage"])
    #expect(r.unfold == unfold)
    // No unfold control drawn is said as null, as the page said it.
    let none = try json(StandOverflow(width: 48, folded: true, boxes: [], unfold: nil))
    #expect(none["unfold"] is NSNull)
    #expect((none["shown"] as? [String]) == [])
}
