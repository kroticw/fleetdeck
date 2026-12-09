import AppKit

/// Finder, with the file selected: the board's documents and the native card
/// sheet's Finder button.
@MainActor
func revealInFinder(_ path: String) {
    guard !path.isEmpty else { return }
    NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
}
