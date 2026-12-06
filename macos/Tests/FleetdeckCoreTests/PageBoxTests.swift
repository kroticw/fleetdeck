import CoreGraphics
import Testing
@testable import FleetdeckCore

struct PageBoxTests {
    @Test func aFlippedBoardAtPageZoomOneTakesThePagesBoxAsItIs() {
        let box = CGRect(x: 420, y: 360, width: 600, height: 280)
        #expect(PageBox.inView(box, zoom: 1, viewHeight: 982, flipped: true) == box)
        #expect(PageBox.inPage(box, zoom: 1, viewHeight: 982, flipped: true) == box)
    }

    @Test func thePageZoomScalesTheBox() {
        let box = CGRect(x: 100, y: 50, width: 300, height: 200)
        let view = PageBox.inView(box, zoom: 1.25, viewHeight: 982, flipped: true)
        #expect(view == CGRect(x: 125, y: 62.5, width: 375, height: 250))
        #expect(PageBox.inPage(view, zoom: 1.25, viewHeight: 982, flipped: true) == box)
    }

    @Test func anUnflippedViewCountsFromItsBottom() {
        let box = CGRect(x: 10, y: 20, width: 100, height: 80)
        let view = PageBox.inView(box, zoom: 1, viewHeight: 500, flipped: false)
        #expect(view == CGRect(x: 10, y: 400, width: 100, height: 80))
        #expect(PageBox.inPage(view, zoom: 1, viewHeight: 500, flipped: false) == box)
    }

    @Test func aZoomOfNothingIsTakenAsOne() {
        let box = CGRect(x: 1, y: 2, width: 3, height: 4)
        #expect(PageBox.inView(box, zoom: 0, viewHeight: 10, flipped: true) == box)
        #expect(PageBox.inPage(box, zoom: -1, viewHeight: 10, flipped: true) == box)
    }
}
