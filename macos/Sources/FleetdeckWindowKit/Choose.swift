import AppKit

// The folder chooser and Finder reveal, behind the C interface of
// cmd/fleetdeck-window/choose_darwin.h. The board's UI delegate implements only
// the file-open panel a page's <input type=file> asks for, and a page cannot ask
// it for a folder whose path it gets to see.

/// Shows the system's folder chooser as a modal window and returns the chosen
/// folder's path, malloc'd for the caller to free, or nil when the person
/// cancelled. Called on the main thread, inside the web view's binding.
@_cdecl("fleetdeck_choose_folder")
public func chooseFolder(_ message: UnsafePointer<CChar>?, _ prompt: UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar>? {
    let message = message.map { String(cString: $0) } ?? ""
    let prompt = prompt.map { String(cString: $0) } ?? ""
    let url: URL? = MainActor.assumeIsolated {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.canCreateDirectories = true
        panel.allowsMultipleSelection = false
        if !message.isEmpty { panel.message = message }
        if !prompt.isEmpty { panel.prompt = prompt }
        return panel.runModal() == .OK ? panel.url : nil
    }
    // The file system's own spelling of the path, as the C version returned.
    return url?.withUnsafeFileSystemRepresentation { $0.flatMap { strdup($0) } }
}

@_cdecl("fleetdeck_reveal_file")
public func revealFile(_ path: UnsafePointer<CChar>?) {
    guard let path, path.pointee != 0 else { return }
    let text = String(cString: path)
    MainActor.assumeIsolated { revealInFinder(text) }
}

/// Finder, with the file selected: the board page's fleetdeckReveal, and the
/// native card sheet's Finder button.
@MainActor
func revealInFinder(_ path: String) {
    guard !path.isEmpty else { return }
    NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
}
