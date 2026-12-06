import CoreGraphics

/// A box the board's page measures -- CSS px from its viewport's top left, as
/// getBoundingClientRect gives it -- and the same box in the board view's own
/// coordinates: CSS px times the page zoom, from the view's top left, or from
/// its bottom left when the view is not flipped. What a card's docked native
/// terminal is laid over (web/js/carddock.js nativeTerminal), and how it
/// reports where it is back in the page's terms.
public enum PageBox {
    public static func inView(_ box: CGRect, zoom: CGFloat, viewHeight: CGFloat, flipped: Bool) -> CGRect {
        let z = zoom > 0 ? zoom : 1
        var r = CGRect(x: box.minX * z, y: box.minY * z, width: box.width * z, height: box.height * z)
        if !flipped { r.origin.y = viewHeight - r.maxY }
        return r
    }

    public static func inPage(_ rect: CGRect, zoom: CGFloat, viewHeight: CGFloat, flipped: Bool) -> CGRect {
        let z = zoom > 0 ? zoom : 1
        var r = rect
        if !flipped { r.origin.y = viewHeight - r.maxY }
        return CGRect(x: r.minX / z, y: r.minY / z, width: r.width / z, height: r.height / z)
    }
}
