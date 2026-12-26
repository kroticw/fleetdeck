import FleetdeckCore
import SwiftUI

/// Orders configured executors for Cross-Review: models different from the
/// card's author come first so a cross-check is the default pick.
enum CrossReview {
    static let prompt = "Perform a cross-model code review of the current diff and submit findings via review_submit_findings."

    static func choices(for card: Card, in snapshot: Snapshot) -> [(id: String, label: String, otherModel: Bool)] {
        var enabled = ["claude"]
        if snapshot.codexEnabled { enabled.append("codex") }
        if snapshot.junieEnabled { enabled.append("junie") }
        if snapshot.antigravityEnabled { enabled.append("antigravity") }
        let author = card.workerExecutor
        let ordered = enabled.filter { $0 != author } + enabled.filter { $0 == author }
        return ordered.map { id in
            let label = switch id {
            case "junie": snapshot.junieLabel(helper: true)
            case "antigravity": "Antigravity"
            case "codex": "Codex"
            default: "Claude Code"
            }
            return (id, label, id != author)
        }
    }

    static func canRun(on card: Card) -> Bool {
        ["active", "review", "blocked"].contains(card.stage ?? "") &&
            !(card.session ?? "").isEmpty &&
            !(card.repo ?? "").trimmingCharacters(in: .whitespaces).isEmpty
    }

    static func run(client: PanelClient, card: Card, snapshot: Snapshot?, provider: String) async throws(Refusal) {
        guard let id = card.id, !id.isEmpty else { return }
        let owner = card.session ?? ""
        let allowed = snapshot?.teams[id]?.allowed ?? []
        if !allowed.contains(provider) {
            try await client.updateTeam(["action": "allow", "provider": provider, "card": id, "owner": owner])
        }
        try await client.updateTeam(["action": "spawn", "provider": provider, "role": "reviewer",
                                     "card": id, "owner": owner, "text": prompt])
    }
}

/// The Cross-Review box in the card sheet: what it does, which model will run
/// it, why it cannot run in ~ or before a session starts, live progress and a
/// direct jump into the Review tab once findings land.
struct CrossReviewCard: View {
    let card: Card
    let snapshot: Snapshot
    let strings: Strings
    let busy: Bool
    let start: (String) -> Void
    let openReview: () -> Void
    let openSession: (String) -> Void
    @Environment(\.accent) private var accent

    private var reviewers: [Participant] {
        (snapshot.teams[card.id ?? ""]?.jobs ?? []).filter { $0.effectiveRole == "reviewer" }
    }
    private var running: Participant? { reviewers.last { ["starting", "running"].contains($0.state) } }
    private var completed: Participant? { reviewers.last { $0.state == "completed" } }
    private var noRepo: Bool { (card.repo ?? "").trimmingCharacters(in: .whitespaces).isEmpty }
    private var noSession: Bool { !["active", "review", "blocked"].contains(card.stage ?? "") || (card.session ?? "").isEmpty }

    var body: some View {
        let choices = CrossReview.choices(for: card, in: snapshot)
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: "checkmark.shield.fill")
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(accent.strong)
                    .padding(.top, 2)
                VStack(alignment: .leading, spacing: 3) {
                    Text(strings["cross_review_title"]).font(Design.ui(Design.fsSm, .semibold))
                    Text(strings["cross_review_desc"]).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 8)
                if !noRepo, !noSession, running == nil {
                    CrossReviewMenu(title: strings[completed == nil ? "cross_review_start" : "cross_review_again"],
                                    choices: choices, strings: strings, busy: busy, pick: start)
                }
            }
            if noRepo {
                Label(strings["cross_review_no_repo"], systemImage: "folder.badge.questionmark")
                    .font(Design.ui(Design.fsXs)).foregroundStyle(Design.attn)
            } else if noSession {
                Label(strings["cross_review_no_session"], systemImage: "clock")
                    .font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
            } else if let job = running {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("\(strings["cross_review_running"]) · \(job.displayHandle) (\(job.provider))")
                        .font(Design.ui(Design.fsXs, .medium))
                    Spacer()
                    if !job.session.isEmpty {
                        Button(strings["team_terminal"]) { openSession(job.session) }.buttonStyle(ChipButtonStyle())
                    }
                }
            } else if let job = completed {
                HStack(spacing: 8) {
                    Image(systemName: "checkmark.circle.fill").foregroundStyle(Design.ok)
                    Text("\(strings["cross_review_done"]) (\(job.displayHandle))").font(Design.ui(Design.fsXs, .medium))
                    Spacer()
                    Button("\(strings["cross_review_open_findings"]) →", action: openReview)
                        .buttonStyle(CapsuleButtonStyle(height: 26, primary: true))
                }
            }
        }
        .padding(11)
        .background(RoundedRectangle(cornerRadius: Design.radius).fill(Design.surface))
        .overlay(RoundedRectangle(cornerRadius: Design.radius).strokeBorder(accent.color.opacity(0.28), lineWidth: 1))
    }
}

/// Capsule menu shared by the card sheet and the Review window header.
struct CrossReviewMenu: View {
    let title: String
    let choices: [(id: String, label: String, otherModel: Bool)]
    let strings: Strings
    let busy: Bool
    let pick: (String) -> Void
    @Environment(\.accent) private var accent

    var body: some View {
        Menu {
            ForEach(choices, id: \.id) { choice in
                let tag = strings[choice.otherModel ? "cross_review_other_model" : "cross_review_same_model"]
                Button("\(choice.otherModel ? "★ " : "")\(choice.label) — \(tag)") { pick(choice.id) }
            }
        } label: {
            HStack(spacing: 5) {
                Image(systemName: "checkmark.shield.fill")
                Text(title)
                Image(systemName: "chevron.down").font(.caption2)
            }
            .font(Design.ui(Design.fsXs, .semibold))
            .foregroundStyle(accent.strong)
            .padding(.horizontal, 11)
            .frame(height: 28)
            .background(Capsule().fill(accent.soft))
            .overlay(Capsule().strokeBorder(accent.color.opacity(0.38), lineWidth: 1))
            .contentShape(Capsule())
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .fixedSize()
        .disabled(busy || choices.isEmpty)
        .help(strings["cross_review_desc"])
    }
}
