import AppKit
import FleetdeckCore
import SwiftUI

// The domain windows drawn over the native board (web/js/domains.js through
// dialog.js, .dialog[data-size="wide"] and .domain-* in web/app.css): "New
// domain" and a domain's repositories, the board dimmed under them. The model
// is the board's (NativeBoard.swift, the domain windows).

private let dialogScrim = Design.pair(0x14161c, 0x050608, alpha: (0.28, 0.58))

struct DomainDialog: View {
    @Bindable var model: BoardModel

    var body: some View {
        let t = model.strings
        let opaque = model.glass == "opaque"
        ZStack {
            Rectangle().fill(dialogScrim).contentShape(Rectangle()).onTapGesture { model.closeDomain() }
            GeometryReader { geo in
                DialogPanel(title: title(t), opaque: opaque, close: t["dialog_close"], onClose: model.closeDomain) {
                    if model.newDomain != nil {
                        NewDomainBody(model: model)
                    } else if model.domainRepos != nil {
                        DomainReposBody(model: model)
                    }
                }
                .frame(width: min(560, geo.size.width - 2 * Design.gapLg))
                .frame(maxHeight: geo.size.height - 4 * Design.gapLg)
                .frame(width: geo.size.width, height: geo.size.height)
            }
        }
        .padding(EdgeInsets(top: 0, leading: BoardLayout.islandLeading, bottom: BoardLayout.islandBottom, trailing: BoardLayout.islandTrailing))
        .clipShape(RoundedRectangle(cornerRadius: Design.radiusXl))
    }

    private func title(_ t: Strings) -> String {
        if let d = model.domainRepos { return "\(t["domain_repos_title"]) \(d.name)" }
        return t["domain_new_title"]
    }
}

/// .dialog: a frosted panel on glass, solid with none, its title and ✕ over
/// the body, and the actions under it.
private struct DialogPanel<Content: View>: View {
    let title: String
    let opaque: Bool
    let close: String
    let onClose: () -> Void
    @ViewBuilder let content: () -> Content

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 22)
        VStack(alignment: .leading, spacing: Design.gap) {
            HStack(alignment: .firstTextBaseline, spacing: Design.gap) {
                Text(title).font(Design.ui(16, .bold)).lineLimit(2)
                Spacer(minLength: Design.gap)
                Button(action: onClose) { Text("×") }
                    .buttonStyle(RoundIconButtonStyle(size: Design.buttonSm, foreground: Design.textMuted))
                    .help(close)
                    .accessibilityLabel(close)
            }
            content()
        }
        .font(Design.ui(13.5))
        .foregroundStyle(Design.text)
        .padding(20)
        .fixedSize(horizontal: false, vertical: true)
        .background {
            if opaque {
                shape.fill(Design.surfaceRaised)
            } else {
                shape.fill(.ultraThinMaterial).overlay(shape.fill(Design.surfaceOnGlass))
            }
        }
        .overlay(shape.strokeBorder(opaque ? Design.borderStrong : Design.glassControlEdge, lineWidth: opaque ? 1 : 0.5))
        .shadow(color: Design.shadow, radius: 32, y: 24)
    }
}

/// .domain-label.
private struct DomainLabel: View {
    let text: String
    var body: some View { Text(text).font(Design.ui(Design.fsXs, .semibold)).foregroundStyle(Design.textMuted) }
}

/// .domain-name, .domain-search: a 32 pt field on --field, rimmed.
private struct DomainField: View {
    let placeholder: String
    @Binding var text: String

    var body: some View {
        TextField("", text: $text, prompt: Text(placeholder).foregroundStyle(Design.textFaint))
            .textFieldStyle(.plain)
            .font(Design.ui(13.5))
            .padding(.horizontal, Design.gap)
            .frame(height: 32)
            .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.field))
            .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(Design.borderStrong, lineWidth: 1))
    }
}

/// .domain-list: rows in a rimmed box that scrolls past 320 pt.
private struct DomainList<Content: View>: View {
    var count: Int
    @ViewBuilder let rows: () -> Content

    var body: some View {
        let box = RoundedRectangle(cornerRadius: Design.radiusSm)
        ScrollView {
            VStack(spacing: 0) { rows() }
        }
        .frame(maxHeight: min(320, CGFloat(max(count, 1)) * 37))
        .overlay(box.strokeBorder(Design.border, lineWidth: 1))
        .clipShape(box)
    }
}

/// .domain-choice: a repository's path and the words beside it.
private struct DomainRow<Trailing: View>: View {
    let repo: String
    var note = ""
    @ViewBuilder var trailing: () -> Trailing

    var body: some View {
        HStack(spacing: Design.gap) {
            Text(repo).font(Design.mono(Design.fsXs)).lineLimit(1).truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
            if !note.isEmpty { Text(note).font(Design.ui(Design.fs2xs)).foregroundStyle(Design.textMuted).lineLimit(1).fixedSize() }
            trailing()
        }
        .padding(.horizontal, Design.gap)
        .frame(minHeight: 36)
        .overlay(alignment: .bottom) { Rectangle().fill(Design.border).frame(height: 1) }
    }
}

private struct DomainEmpty: View {
    let text: String
    var body: some View {
        Text(text).foregroundStyle(Design.textMuted).padding(Design.gap).frame(maxWidth: .infinity, alignment: .leading)
            .fixedSize(horizontal: false, vertical: true)
    }
}

private struct DomainError: View {
    let text: String
    var body: some View {
        if !text.isEmpty {
            Text(text).font(Design.ui(Design.fsXs)).foregroundStyle(Design.danger).textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

// --- "New domain" ------------------------------------------------------------------------------

private struct NewDomainBody: View {
    @Bindable var model: BoardModel

    var body: some View {
        let t = model.strings
        let form = model.newDomain ?? NewDomainForm()
        VStack(alignment: .leading, spacing: Design.gap) {
            Text(t["domain_explain"]).foregroundStyle(Design.textMuted).fixedSize(horizontal: false, vertical: true)
            DomainLabel(text: t["domain_dir"])
            HStack(spacing: Design.gap) {
                Text(form.dir.isEmpty ? t["domain_dir_none"] : "~/\(form.dir)").font(Design.mono(Design.fsXs)).lineLimit(1)
                Spacer(minLength: Design.gap)
                Button(t["domain_pick"]) { model.pickDomainDir(in: NSApplication.shared.keyWindow) }
                    .buttonStyle(CapsuleButtonStyle(height: Design.buttonSm))
            }
            DomainLabel(text: t["domain_name"])
            DomainField(placeholder: "", text: Binding(get: { model.newDomain?.name ?? "" }, set: { model.newDomain?.name = $0 }))
            if !form.dir.isEmpty {
                HStack(spacing: Design.gap) {
                    DomainLabel(text: "\(t["domain_repos_in"]) ~/\(form.dir)")
                    Spacer(minLength: Design.gap)
                    if !form.found.isEmpty {
                        Button(form.allChecked ? t["domain_clear_all"] : t["domain_select_all"]) { model.newDomain?.toggleAll() }
                            .buttonStyle(CapsuleButtonStyle(height: Design.buttonSm))
                    }
                }
                if form.searchShown {
                    DomainField(placeholder: t["domain_search"], text: Binding(get: { model.newDomain?.search ?? "" },
                                                                                set: { model.newDomain?.search = $0 }))
                        .accessibilityLabel(t["domain_search"])
                }
                let rows = form.rows(model.snapshot, t)
                DomainList(count: max(rows.count, 1)) {
                    if form.found.isEmpty { DomainEmpty(text: t["domain_no_repos"]) }
                    ForEach(rows, id: \.repo) { row in
                        DomainRow(repo: row.repo, note: row.note) { EmptyView() }
                            .padding(.leading, 26)
                            .overlay(alignment: .leading) {
                                Toggle("", isOn: Binding(get: { model.newDomain?.checked.contains(row.repo) ?? false },
                                                         set: { _ in model.newDomain?.toggle(row.repo) }))
                                    .toggleStyle(.checkbox).labelsHidden().padding(.leading, Design.gap)
                                    .accessibilityLabel(row.repo)
                            }
                    }
                }
            }
            DomainError(text: form.error)
            HStack(spacing: Design.gap) {
                Spacer()
                Button(t["domain_cancel"]) { model.closeDomain() }.buttonStyle(CapsuleButtonStyle(height: Design.buttonLg))
                Button(t["domain_create"]) { model.createDomain() }
                    .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg, primary: true))
                    .disabled(form.creating)
            }
            .padding(.top, 14 - Design.gap)
        }
    }
}

// --- a domain's repositories ---------------------------------------------------------------------

private struct DomainReposBody: View {
    @Bindable var model: BoardModel

    var body: some View {
        let t = model.strings
        let d = model.domainRepos ?? DomainRepos(name: "", dir: "", repos: [])
        VStack(alignment: .leading, spacing: Design.gap) {
            DomainLabel(text: t["domain_name"])
            HStack(spacing: Design.gap) {
                DomainField(placeholder: "", text: Binding(get: { model.domainRepos?.rename ?? "" }, set: { model.domainRepos?.rename = $0 }))
                    .onSubmit { model.renameDomain() }
                Button(t["domain_rename"]) { model.renameDomain() }.buttonStyle(CapsuleButtonStyle(height: Design.buttonSm))
            }
            DomainLabel(text: t["domain_current"])
            DomainList(count: max(d.repos.count, 1)) {
                if d.repos.isEmpty { DomainEmpty(text: t["domain_empty"]) }
                ForEach(d.repos, id: \.self) { repo in
                    DomainRow(repo: repo) {
                        Button(t["domain_remove"]) { model.removeDomainRepo(repo) }.buttonStyle(CapsuleButtonStyle(height: Design.buttonSm))
                    }
                }
            }
            DomainField(placeholder: t["domain_search"], text: Binding(get: { model.domainRepos?.search ?? "" },
                                                                        set: { model.domainRepos?.search = $0 }))
                .accessibilityLabel(t["domain_search"])
            ForEach(d.offered(model.snapshot, t), id: \.title) { section in
                DomainLabel(text: section.title)
                DomainList(count: section.rows.count) {
                    ForEach(section.rows, id: \.repo) { row in
                        Button { model.addDomainRepo(row.repo) } label: {
                            DomainRow(repo: row.repo, note: row.note) { EmptyView() }.contentShape(Rectangle())
                        }
                        .buttonStyle(OfferStyle())
                    }
                }
            }
            Button(t["domain_pick_repo"]) { model.pickDomainRepo(in: NSApplication.shared.keyWindow) }
                .buttonStyle(CapsuleButtonStyle(height: Design.buttonSm))
            DomainError(text: d.error)
            HStack(spacing: Design.gap) {
                Button(d.confirming ? t["domain_delete_confirm"] : t["domain_delete"]) { model.deleteDomain() }
                    .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg, danger: true))
                Spacer()
                Button(t["domain_done"]) { model.closeDomain() }
                    .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg, primary: true))
            }
            .padding(.top, 14 - Design.gap)
        }
    }
}

/// .domain-offer: a row that adds its repository, --surface-hover under the pointer.
private struct OfferStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        Offer(configuration: configuration)
    }

    private struct Offer: View {
        let configuration: Configuration
        @State private var hover = false

        var body: some View {
            configuration.label
                .background(hover ? Design.surfaceHover : .clear)
                .opacity(configuration.isPressed ? 0.8 : 1)
                .onHover { hover = $0 }
        }
    }
}
