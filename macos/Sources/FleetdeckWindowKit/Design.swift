import AppKit
import FleetdeckCore
import SwiftUI

// The web design's tokens (web/app.css, :root and its dark blocks) for the
// native views: colours that follow the window's appearance, the accent preset
// (ui.accent), the type, radii and spacing scales, and the shapes the page
// draws again and again -- badges, chips, islands, round icon buttons, the
// context bar, the uppercase label. Sizes are the page's CSS pixels as points
// (its root is 16 px). Inter is not bundled with the app, so the interface
// font is the system's (SF Pro, Inter's nearest); the mono font is JetBrains
// Mono when installed, as the terminal's is, else SF Mono.

enum Design {
    // --- spacing, radii, type -------------------------------------------------------------

    static let gapSm: CGFloat = 4
    static let gap: CGFloat = 8
    static let gapLg: CGFloat = 16

    static let radiusSm: CGFloat = 6
    static let radius: CGFloat = 10
    static let radiusLg: CGFloat = 14
    static let radiusXl: CGFloat = 18

    /// --fs-2xs, --fs-xs, --fs-sm, --fs-md.
    static let fs2xs: CGFloat = 11
    static let fsXs: CGFloat = 12
    static let fsSm: CGFloat = 13
    static let fsMd: CGFloat = 17

    /// --btn-h-sm, --btn-h, --btn-h-lg.
    static let buttonSm: CGFloat = 26
    static let button: CGFloat = 32
    static let buttonLg: CGFloat = 36

    /// --font-ui at size and weight.
    static func ui(_ size: CGFloat, _ weight: Font.Weight = .regular) -> Font { .system(size: size, weight: weight) }

    /// --font-mono at size and weight.
    static func mono(_ size: CGFloat, _ weight: Font.Weight = .regular) -> Font {
        hasJetBrainsMono ? .custom("JetBrains Mono", fixedSize: size).weight(weight) : .system(size: size, weight: weight, design: .monospaced)
    }

    private static let hasJetBrainsMono = NSFont(name: "JetBrains Mono", size: 12) != nil

    /// --font-mono as AppKit's, for text TextKit draws.
    static func monoFont(_ size: CGFloat) -> NSFont {
        NSFont(name: "JetBrains Mono", size: size) ?? .monospacedSystemFont(ofSize: size, weight: .regular)
    }

    // --- colours -------------------------------------------------------------------------

    static let bg = pair(0xececf1, 0x0b0c10)
    static let surface = pair(0xffffff, 0x111216)
    static let surfaceRaised = pair(0xffffff, 0x18191e)
    static let surfaceHover = Color(nsColor: Ink.surfaceHover)
    static let border = pair(0xe4e4e9, 0x222429)
    static let borderStrong = Color(nsColor: Ink.borderStrong)
    static let text = Color(nsColor: Ink.text)
    static let textMuted = Color(nsColor: Ink.textMuted)
    static let textFaint = Color(nsColor: Ink.textFaint)
    static let danger = pair(0xc81e1e, 0xf87171)
    static let attn = pair(0xb45309, 0xf5b03c)
    static let ok = pair(0x15803d, 0x4ade80)
    static let card = pair(0xffffff, 0x1a1b20)
    static let termBg = pair(0xfbfbfc, 0x0c0d11)
    static let termFg = pair(0x1b1c20, 0xe6e7ea)
    static let shadow = pair(0x14161c, 0x000000, alpha: (0.14, 0.45))
    static let cardEdge = pair(0x14161c, 0xffffff, alpha: (0.09, 0.08))
    static let field = pair(0xffffff, 0xffffff, alpha: (0.80, 0.05))
    static let track = pair(0x14161c, 0xffffff, alpha: (0.10, 0.10))
    static let neutralSoft = pair(0x14161c, 0xffffff, alpha: (0.06, 0.07))
    static let codeBg = Color(nsColor: Ink.codeBg)
    static let glassControl = pair(0xffffff, 0xffffff, alpha: (0.66, 0.08))
    static let glassControlHover = pair(0xffffff, 0xffffff, alpha: (0.86, 0.14))
    static let glassControlEdge = pair(0x14161c, 0xffffff, alpha: (0.10, 0.10))
    static let surfaceOnGlass = pair(0xffffff, 0x1e2028, alpha: (0.74, 0.72))

    /// The signal tints (--danger-soft, --attn-soft, --ok-soft): the signal at
    /// --soft strength, 10% light and 15% dark.
    static let dangerSoft = pair(0xc81e1e, 0xf87171, alpha: soft)
    static let attnSoft = pair(0xb45309, 0xf5b03c, alpha: soft)
    static let okSoft = pair(0x15803d, 0x4ade80, alpha: soft)
    static let attnEdge = pair(0xb45309, 0xf5b03c, alpha: (0.32, 0.32))
    static let dangerEdge = pair(0xc81e1e, 0xf87171, alpha: (0.30, 0.30))

    static let soft: (light: Double, dark: Double) = (0.10, 0.15)

    /// The tokens TextKit draws with too (a body's Markdown), as AppKit's
    /// colours; the SwiftUI ones above are made from these.
    enum Ink {
        static let surfaceHover = dynamic(0xf1f1f4, 0x1f2126)
        static let borderStrong = dynamic(0xd0d0d7, 0x30333a)
        static let text = dynamic(0x15161a, 0xf0f1f3)
        static let textMuted = dynamic(0x4a4d55, 0xaaaeb6)
        static let textFaint = dynamic(0x60636b, 0x8d929b)
        static let codeBg = dynamic(0x14161c, 0x000000, alpha: (0.045, 0.32))
        // The grounds and the controls' material the board's stand report
        // weighs its new card form against (BoardViews.swift FormMaterial).
        static let bg = dynamic(0xececf1, 0x0b0c10)
        static let surface = dynamic(0xffffff, 0x111216)
        static let surfaceRaised = dynamic(0xffffff, 0x18191e)
        static let surfaceOnGlass = dynamic(0xffffff, 0x1e2028, alpha: (0.74, 0.72))
        static let glassControl = dynamic(0xffffff, 0xffffff, alpha: (0.66, 0.08))
    }

    /// A colour with a light and a dark value, resolved in the appearance it is
    /// drawn in.
    static func pair(_ light: UInt32, _ dark: UInt32, alpha: (light: Double, dark: Double) = (1, 1)) -> Color {
        Color(nsColor: dynamic(light, dark, alpha: alpha))
    }

    static func dynamic(_ light: UInt32, _ dark: UInt32, alpha: (light: Double, dark: Double) = (1, 1)) -> NSColor {
        NSColor(name: nil) { appearance in
            appearance.isDark ? rgb(dark, alpha.dark) : rgb(light, alpha.light)
        }
    }

    static func rgb(_ hex: UInt32, _ alpha: Double = 1) -> NSColor {
        NSColor(srgbRed: CGFloat(hex >> 16 & 0xff) / 255, green: CGFloat(hex >> 8 & 0xff) / 255,
                blue: CGFloat(hex & 0xff) / 255, alpha: CGFloat(alpha))
    }
}

extension NSAppearance {
    var isDark: Bool { bestMatch(from: [.darkAqua, .aqua]) == .darkAqua }
}

// --- the accent ------------------------------------------------------------------------------

/// The accent preset (ui.accent, Snapshot.accent) as the page's --accent and
/// the tints it mixes from it. Indigo when unset or unknown.
struct Accent: Equatable {
    var preset: String?

    private var hex: (light: UInt32, dark: UInt32) {
        let pair = TerminalPalette.accents[preset ?? ""] ?? TerminalPalette.accents["indigo"]!
        return (UInt32(pair.light.dropFirst(), radix: 16) ?? 0, UInt32(pair.dark.dropFirst(), radix: 16) ?? 0)
    }

    /// --accent.
    var color: Color { Color(nsColor: ns) }
    /// --accent as AppKit's, for links TextKit draws.
    var ns: NSColor { Design.dynamic(hex.light, hex.dark) }
    /// --accent-soft.
    var soft: Color { mix(Design.soft.light, Design.soft.dark) }
    /// --accent-strong: 84% toward black in light, 82% toward white in dark.
    var strong: Color {
        let hex = self.hex
        return Color(nsColor: NSColor(name: nil) { appearance in
            let dark = appearance.isDark
            let c = Design.rgb(dark ? hex.dark : hex.light)
            let k: CGFloat = dark ? 0.82 : 0.84, add: CGFloat = dark ? 0.18 : 0
            return NSColor(srgbRed: c.redComponent * k + add, green: c.greenComponent * k + add, blue: c.blueComponent * k + add, alpha: 1)
        })
    }

    /// color-mix(in srgb, var(--accent) percent, transparent).
    func mix(_ light: Double, _ dark: Double? = nil) -> Color { Design.pair(hex.light, hex.dark, alpha: (light, dark ?? light)) }
}

private struct AccentKey: EnvironmentKey {
    static let defaultValue = Accent()
}

extension EnvironmentValues {
    /// The window's accent preset, set at each panel's root from its snapshot.
    var accent: Accent {
        get { self[AccentKey.self] }
        set { self[AccentKey.self] = newValue }
    }
}

// --- shapes the page repeats -------------------------------------------------------------------

/// A pill of text (.sbadge, .s-state): 11 pt semibold on a capsule.
struct Badge: View {
    let text: String
    var fill: Color = Design.neutralSoft
    var foreground: Color = Design.textMuted
    /// A dashed rim and italic words: something not known (.sbadge-unknown).
    var dashed = false
    var dot = false
    var help = ""

    var body: some View {
        HStack(spacing: 5) {
            if dot { Circle().fill(foreground).frame(width: 5, height: 5) }
            Text(text).italic(dashed)
        }
        .font(Design.ui(Design.fs2xs, .semibold))
        .foregroundStyle(foreground)
        .lineLimit(1)
        .padding(.horizontal, 8)
        .padding(.vertical, 2)
        .background(Capsule().fill(dashed ? Color.clear : fill))
        .overlay(dashed ? Capsule().strokeBorder(Design.borderStrong, style: StrokeStyle(lineWidth: 1, dash: [3, 2])) : nil)
        .fixedSize()
        .help(help)
    }
}

/// A card's number in its quiet monospaced chip (.knum), or the words for a
/// card without one (.knum-none).
struct NumberChip: View {
    let id: String?
    let none: String
    var ground: Color = Design.neutralSoft

    var body: some View {
        if let id, !id.isEmpty {
            Text(id)
                .font(Design.mono(Design.fs2xs))
                .foregroundStyle(Design.textMuted)
                .padding(.horizontal, 5)
                .padding(.vertical, 1)
                .background(RoundedRectangle(cornerRadius: 5).fill(ground))
        } else {
            Text(none).font(Design.ui(Design.fs2xs)).italic().foregroundStyle(Design.textFaint)
        }
    }
}

/// The uppercase label before a row (.s-cards-label).
struct SectionLabel: View {
    let text: String

    var body: some View {
        Text(text)
            .font(Design.ui(Design.fs2xs, .semibold))
            .tracking(0.77)
            .textCase(.uppercase)
            .foregroundStyle(Design.textFaint)
            .lineLimit(1)
            .fixedSize()
    }
}

/// A round mark of initials on the accent's tint (.o-avatar, .s-avatar).
struct Avatar: View {
    let mark: String
    var size: CGFloat = 30
    var fontSize: CGFloat = Design.fs2xs
    @Environment(\.accent) private var accent

    var body: some View {
        Text(mark)
            .font(Design.ui(fontSize, .semibold))
            .foregroundStyle(accent.color)
            .frame(width: size, height: size)
            .background(Circle().fill(accent.soft))
            .accessibilityHidden(true)
    }
}

/// A rounded box tinted with the accent and rimmed with it (.domain-group).
struct Island: ViewModifier {
    @Environment(\.accent) private var accent

    func body(content: Content) -> some View {
        content
            .background(RoundedRectangle(cornerRadius: Design.radius).fill(accent.mix(0.14)))
            .overlay(RoundedRectangle(cornerRadius: Design.radius).strokeBorder(accent.mix(0.34), lineWidth: 1))
    }
}

/// A glass capsule of a button (.btn .btn-icon): round, size across, the
/// glyph a step larger than words.
struct RoundIconButtonStyle: ButtonStyle {
    var size: CGFloat = Design.buttonSm
    var foreground: Color = Design.text

    func makeBody(configuration: Configuration) -> some View {
        RoundIcon(configuration: configuration, size: size, foreground: foreground)
    }

    private struct RoundIcon: View {
        let configuration: Configuration
        let size: CGFloat
        let foreground: Color
        @Environment(\.isEnabled) private var enabled
        @State private var hover = false

        var body: some View {
            configuration.label
                .font(Design.ui(Design.fsMd))
                .foregroundStyle(foreground)
                .frame(width: size, height: size)
                .background(Circle().fill(hover && enabled ? Design.glassControlHover : Design.glassControl))
                .overlay(Circle().strokeBorder(Design.glassControlEdge, lineWidth: 1))
                .contentShape(Circle())
                .scaleEffect(configuration.isPressed ? 0.97 : 1)
                .opacity(enabled ? 1 : 0.45)
                .onHover { hover = $0 }
        }
    }
}

/// Pressable text that paints nothing but a hover tint (the page's
/// transparent buttons: group heads, chips, rows).
struct HoverButtonStyle: ButtonStyle {
    var radius: CGFloat = Design.radiusSm
    var fill: Color = .clear

    func makeBody(configuration: Configuration) -> some View {
        Hovered(radius: radius, fill: fill) { configuration.label }
            .opacity(configuration.isPressed ? 0.8 : 1)
    }
}

/// content on fill, with the page's --neutral-soft under the pointer.
struct Hovered<Content: View>: View {
    var radius: CGFloat = Design.radiusSm
    var fill: Color = .clear
    @ViewBuilder let content: () -> Content
    @State private var hover = false

    var body: some View {
        content()
            .background(RoundedRectangle(cornerRadius: radius).fill(hover ? Design.neutralSoft : fill))
            .contentShape(RoundedRectangle(cornerRadius: radius))
            .onHover { hover = $0 }
    }
}

/// The context used, as a thin bar and "ctx N%" (.ctx; .o-ctx): the bar
/// fills the room it is given unless width is set.
struct ContextMeter: View {
    let reading: ContextReading?
    let strings: Strings
    var width: CGFloat?
    /// The bar before the words (.ctx), or after them (.o-ctx).
    var barFirst = true
    /// Coloured by how full it is (.ctx-warm, .ctx-hot), or always muted (.o-ctx-bar).
    var levels = true

    var body: some View {
        if let reading {
            let fill: Color = switch levels ? reading.level : .cool {
            case .cool: Design.textMuted
            case .warm: Design.attn
            case .hot: Design.danger
            }
            let words = Text("ctx \(reading.label)")
                .font(Design.mono(Design.fs2xs))
                .foregroundStyle(Design.textFaint)
                .lineLimit(1)
                .fixedSize()
                .help(reading.estimated ? strings["estimated"] : strings["context"])
            let bar = GeometryReader { geo in
                ZStack(alignment: .leading) {
                    Capsule().fill(Design.track)
                    Capsule().fill(fill).frame(width: geo.size.width * CGFloat(reading.fill) / 100)
                }
            }
            .frame(width: width, height: barFirst ? 3 : 4)
            HStack(spacing: Design.gap) {
                if barFirst { bar; words } else { words; bar }
            }
            .accessibilityElement(children: .combine)
        } else {
            Text("\(strings["context"]): \(strings["context_unknown"])")
                .font(Design.ui(Design.fs2xs))
                .italic()
                .foregroundStyle(Design.textMuted)
                .lineLimit(1)
        }
    }
}

/// The fold chevron (.repo-group-chev): "›", turned down when open.
struct Chevron: View {
    let open: Bool

    var body: some View {
        Text("›")
            .foregroundStyle(Design.textFaint)
            .rotationEffect(.degrees(open ? 90 : 0))
            .frame(width: 10)
            .accessibilityHidden(true)
    }
}

/// A capsule button of words (.btn with .btn-sm, .btn-md or .btn-lg): glass with a rim,
/// or the accent when it is the primary or the chosen one (.btn-primary,
/// aria-pressed).
struct CapsuleButtonStyle: ButtonStyle {
    var height: CGFloat = Design.buttonSm
    var primary = false
    /// Words in --danger (.domain-delete).
    var danger = false

    func makeBody(configuration: Configuration) -> some View {
        CapsuleLabel(configuration: configuration, height: height, primary: primary, danger: danger)
    }

    private struct CapsuleLabel: View {
        let configuration: Configuration
        let height: CGFloat
        let primary: Bool
        let danger: Bool
        @Environment(\.isEnabled) private var enabled
        @Environment(\.accent) private var accent
        @State private var hover = false

        var body: some View {
            let fill = primary ? (hover && enabled ? accent.strong : accent.color)
                : (hover && enabled ? Design.glassControlHover : Design.glassControl)
            let shape = RoundedRectangle(cornerRadius: height / 2)
            configuration.label
                .font(Design.ui(height >= Design.buttonLg ? Design.fsSm : Design.fsXs, primary ? .semibold : .regular))
                .foregroundStyle(primary ? Design.surface : danger ? Design.danger : Design.text)
                .lineLimit(1)
                .fixedSize()
                .padding(.horizontal, height >= Design.buttonLg ? Design.gapLg : height > Design.buttonSm ? 12 : Design.gap)
                .frame(minWidth: height)
                .frame(height: height)
                .background(shape.fill(fill))
                .overlay(shape.strokeBorder(primary ? accent.strong : Design.glassControlEdge, lineWidth: 1))
                .contentShape(shape)
                .scaleEffect(configuration.isPressed ? 0.97 : 1)
                .opacity(enabled ? 1 : 0.45)
                .onHover { hover = $0 }
        }
    }
}

/// A link out drawn as a chip (.card-doc, .card-backlink, .doc-card): quiet,
/// and the accent's under the pointer.
struct ChipButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        ChipLabel(configuration: configuration)
    }

    private struct ChipLabel: View {
        let configuration: Configuration
        @Environment(\.accent) private var accent
        @State private var hover = false

        var body: some View {
            configuration.label
                .font(Design.ui(Design.fsXs, .medium))
                .foregroundStyle(hover ? accent.color : Design.text)
                .lineLimit(1)
                .padding(.horizontal, 9)
                .frame(height: 24)
                .background(Capsule().fill(hover ? accent.soft : Design.neutralSoft))
                .contentShape(Capsule())
                .opacity(configuration.isPressed ? 0.8 : 1)
                .onHover { hover = $0 }
        }
    }
}

/// Views in rows that wrap, as a flex-wrap box lays them (.card-docs,
/// .card-meta): each row as tall as its tallest, its items centred on it.
struct Flow: Layout {
    var spacing: CGFloat = 6
    var rowSpacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let rows = self.rows(subviews, width: proposal.width ?? .infinity)
        let width = rows.map { $0.width }.max() ?? 0
        let height = rows.reduce(0) { $0 + $1.height } + rowSpacing * CGFloat(max(rows.count - 1, 0))
        return CGSize(width: proposal.width ?? width, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for row in rows(subviews, width: bounds.width) {
            var x = bounds.minX
            for (index, size) in row.items {
                subviews[index].place(at: CGPoint(x: x, y: y + (row.height - size.height) / 2), proposal: ProposedViewSize(size))
                x += size.width + spacing
            }
            y += row.height + rowSpacing
        }
    }

    private struct Row {
        var items: [(Int, CGSize)] = []
        var width: CGFloat = 0
        var height: CGFloat = 0
    }

    private func rows(_ subviews: Subviews, width: CGFloat) -> [Row] {
        var rows: [Row] = []
        var row = Row()
        for (index, view) in subviews.enumerated() {
            // An item wider than the row is held to it, and clips its own words.
            var size = view.sizeThatFits(.unspecified)
            size.width = min(size.width, width)
            if !row.items.isEmpty, row.width + spacing + size.width > width {
                rows.append(row)
                row = Row()
            }
            row.width += (row.items.isEmpty ? 0 : spacing) + size.width
            row.height = max(row.height, size.height)
            row.items.append((index, size))
        }
        if !row.items.isEmpty { rows.append(row) }
        return rows
    }
}
