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

    static func canRun(on card: Card, in snapshot: Snapshot) -> Bool {
        guard ["active", "review", "blocked"].contains(card.stage ?? ""),
              let session = card.session, !session.isEmpty,
              !(card.repo ?? "").trimmingCharacters(in: .whitespaces).isEmpty else {
            return false
        }
        return AuthorState.of(session, in: snapshot) != .dead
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
    private var sessionDead: Bool {
        guard let s = card.session, !s.isEmpty else { return false }
        return AuthorState.of(s, in: snapshot) == .dead
    }

    var body: some View {
        let choices = CrossReview.choices(for: card, in: snapshot)
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .center, spacing: 10) {
                Image(systemName: "checkmark.shield.fill")
                    .font(.system(size: 18, weight: .semibold))
                    .foregroundStyle(accent.strong)
                VStack(alignment: .leading, spacing: 3) {
                    Text(strings["cross_review_title"]).font(Design.ui(14, .semibold))
                    Text(strings["cross_review_desc"]).font(Design.ui(12.5)).foregroundStyle(Design.textMuted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 10)
                if !noRepo, !noSession, !sessionDead, running == nil {
                    CrossReviewMenu(title: strings[completed == nil ? "cross_review_start" : "cross_review_again"],
                                    choices: choices, strings: strings, busy: busy, pick: start)
                }
            }
            if noRepo {
                Label(strings["cross_review_no_repo"], systemImage: "folder.badge.questionmark")
                    .font(Design.ui(12.5)).foregroundStyle(Design.attn)
            } else if noSession {
                Label(strings["cross_review_no_session"], systemImage: "clock")
                    .font(Design.ui(12.5)).foregroundStyle(Design.textMuted)
            } else if sessionDead {
                Label(strings["cross_review_session_dead"], systemImage: "exclamationmark.circle")
                    .font(Design.ui(12.5)).foregroundStyle(Design.textMuted)
            } else if let job = running {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("\(strings["cross_review_running"]) · \(job.displayHandle) (\(job.provider))")
                        .font(Design.ui(13, .medium))
                    Spacer()
                    if !job.session.isEmpty {
                        Button(strings["team_terminal"]) { openSession(job.session) }
                            .buttonStyle(CapsuleButtonStyle(height: 30))
                    }
                }
            } else if let job = completed {
                HStack(spacing: 8) {
                    Image(systemName: "checkmark.circle.fill").foregroundStyle(Design.ok)
                    Text("\(strings["cross_review_done"]) (\(job.displayHandle))").font(Design.ui(13, .medium))
                    Spacer()
                    Button("\(strings["cross_review_open_findings"]) →", action: openReview)
                        .buttonStyle(CapsuleButtonStyle(height: 32, primary: true))
                }
            }
        }
        .padding(13)
        .background(RoundedRectangle(cornerRadius: Design.radiusLg).fill(Design.surface))
        .overlay(RoundedRectangle(cornerRadius: Design.radiusLg).strokeBorder(accent.color.opacity(0.32), lineWidth: 1))
    }
}

/// Real filled capsule button + popover picker shared by Card Sheet and Review window.
struct CrossReviewMenu: View {
    let title: String
    let choices: [(id: String, label: String, otherModel: Bool)]
    let strings: Strings
    let busy: Bool
    let pick: (String) -> Void
    @State private var open = false
    @Environment(\.accent) private var accent

    var body: some View {
        Button { open.toggle() } label: {
            HStack(spacing: 6) {
                Image(systemName: "checkmark.shield.fill")
                Text(title)
                Image(systemName: "chevron.down").font(.caption.weight(.bold))
            }
        }
        .buttonStyle(CapsuleButtonStyle(height: 34, primary: true))
        .disabled(busy || choices.isEmpty)
        .help(strings["cross_review_desc"])
        .popover(isPresented: $open, arrowEdge: .bottom) {
            VStack(alignment: .leading, spacing: 6) {
                Text(strings["cross_review_title"]).font(Design.ui(14, .semibold)).padding(.horizontal, 6)
                ForEach(choices, id: \.id) { choice in
                    Button {
                        open = false
                        pick(choice.id)
                    } label: {
                        HStack(spacing: 10) {
                            Image(systemName: choice.otherModel ? "star.fill" : "circle")
                                .font(.system(size: 13, weight: .semibold))
                                .foregroundStyle(choice.otherModel ? accent.strong : Design.textMuted)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(choice.label).font(Design.ui(13.5, .semibold)).foregroundStyle(Design.text)
                                Text(strings[choice.otherModel ? "cross_review_other_model" : "cross_review_same_model"])
                                    .font(Design.ui(12)).foregroundStyle(Design.textMuted)
                            }
                            Spacer(minLength: 8)
                            Image(systemName: "play.fill").font(.caption).foregroundStyle(accent.strong)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 8)
                        .background(choice.otherModel ? accent.soft.opacity(0.6) : Design.neutralSoft, in: RoundedRectangle(cornerRadius: 9))
                        .contentShape(RoundedRectangle(cornerRadius: 9))
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(12)
            .frame(width: 310)
        }
    }
}
