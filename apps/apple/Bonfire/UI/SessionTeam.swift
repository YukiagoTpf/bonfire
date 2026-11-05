import SwiftUI

/*
 * The session page's brief and team (docs/layout.md §11.3): the brief under
 * the title, folding away; the turns a line each, the latest open; what
 * went on while you were away; a leader's team as a tab (a column on a
 * wide page); a worker's way back to its leader.
 */

/// The tabs under a leader's title.
enum SessionTab: Hashable {
    case chat, team
}

// MARK: - Folding turns

/// How the turns fold (§11.3): pure, for the tests.
enum TurnFold {
    /// A folded turn's two lines: what started it and what came of it.
    static func lines(_ t: Turn) -> (said: String, came: String) {
        let d = t.digest.trimmingCharacters(in: .whitespacesAndNewlines)
        if !d.isEmpty {
            let parts = d.components(separatedBy: " → ")
            if parts.count >= 2 { return (parts[0], parts.dropFirst().joined(separator: " → ")) }
            return (d, "")
        }
        let said = firstLine(t.prompt)
        let came = firstLine(preview(t.answer))
        return (said.isEmpty ? "继续" : "你：\(said)", came)
    }

    /// The turns done since the user last looked, when two or more: the
    /// block on top ("你离开的 2 小时里"). Not the one under way.
    static func away(_ turns: [Turn], seenAt: Int64) -> [Turn] {
        guard seenAt > 0 else { return [] }
        let done = turns.filter { $0.state != .running && $0.endedAtMs > seenAt }
        return done.count >= 2 ? done : []
    }

    /// The block's line: what came of each, one after another.
    static func awayText(_ turns: [Turn]) -> String {
        turns.map { lines($0).came.isEmpty ? lines($0).said : lines($0).came }
            .filter { !$0.isEmpty }
            .joined(separator: "；")
    }

    /// "2 小时", "40 分钟": how long the user was away.
    static func awayFor(_ seenAt: Int64, now: Int64 = nowMs()) -> String {
        let m = max(1, (now - seenAt) / 60_000)
        if m < 60 { return "\(m) 分钟" }
        if m < 60 * 24 { return "\(m / 60) 小时" }
        return "\(m / 60 / 24) 天"
    }
}

/// A folded turn: its two lines and when; a tap opens it.
struct FoldedTurn: View {
    let turn: Turn
    let onOpen: () -> Void

    var body: some View {
        let l = TurnFold.lines(turn)
        Button(action: onOpen) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(l.said).font(.subheadline).lineLimit(1)
                    if !l.came.isEmpty {
                        Text(l.came).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                if turn.startedAtMs > 0 {
                    Text(Date(timeIntervalSince1970: Double(turn.startedAtMs) / 1000), format: .dateTime.hour().minute())
                        .font(.caption).foregroundStyle(.secondary).monospacedDigit()
                }
            }
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityHint("展开这一轮")
    }
}

/// What went on while the user was away: the turns' outcomes in a line or
/// three, on the page's quiet fill.
struct AwayBlock: View {
    let turns: [Turn]
    let seenAt: Int64

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text("你离开的 \(TurnFold.awayFor(seenAt))里").font(.footnote).foregroundStyle(.secondary)
            Text(TurnFold.awayText(turns)).font(.subheadline).lineLimit(4)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .background(Color(uiColor: .secondarySystemFill), in: .rect(cornerRadius: 12))
        .accessibilityElement(children: .combine)
    }
}

// MARK: - The brief

/// The brief under the title (§11.3): what it is for, where it stands, what
/// it wants decided with the answer there. Folds to its goal.
struct BriefHeader: View {
    let item: HubSession
    let card: Interaction?
    @Binding var folded: Bool
    /// On the conversation's white, a grey; on the team's grey, the card's white.
    var fill = UIColor.secondarySystemGroupedBackground
    let onAnswer: (Resolution) async -> String?
    let onOpen: () -> Void

    var body: some View {
        let waits = item.waitsOnYou
        let ask = waits ? (item.askLine ?? card.map { firstLine(cardText($0)) }) : nil
        VStack(alignment: .leading, spacing: 6) {
            Button { withAnimation(.snappy) { folded.toggle() } } label: {
                HStack(spacing: 8) {
                    Text(item.goal).font(.headline).lineLimit(folded ? 1 : 2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Image(systemName: "chevron.down")
                        .font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                        .rotationEffect(.degrees(folded ? 0 : 180))
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(item.goal)
            .accessibilityHint(folded ? "展开简报" : "收起简报")
            if !folded {
                if !item.nowLine.isEmpty {
                    Text(item.nowLine).font(.subheadline).foregroundStyle(.secondary).lineLimit(3)
                }
                let outcome = item.session.brief.outcome.trimmingCharacters(in: .whitespacesAndNewlines)
                if !outcome.isEmpty {
                    Text(outcome).font(.subheadline).lineLimit(3)
                }
            }
            if let ask {
                HStack(alignment: .center, spacing: 8) {
                    Text(ask).font(.subheadline).lineLimit(folded ? 1 : 3)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if card != nil {
                        CardAnswer(card: card, onAnswer: onAnswer, onOpen: onOpen)
                    }
                }
                .padding(.leading, 9)
                .overlay(alignment: .leading) { StateTone.needsYou.dot.frame(width: 3) }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(uiColor: fill), in: .rect(cornerRadius: 16))
    }
}

// MARK: - A leader's team

/// A leader's workers as small brief cards, then "解散队伍" (§11.3).
struct TeamList: View {
    let hubs: Hubs
    let leader: HubSession
    let onOpen: (String) -> Void
    let onStop: () -> Void

    var body: some View {
        let workers = HomeSections(hubs.listed()).workers(of: leader)
        VStack(alignment: .leading, spacing: 12) {
            if workers.isEmpty {
                Text("还没有 Worker").font(.subheadline).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(16)
                    .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 16))
            }
            ForEach(workers) { w in
                Button { onOpen(w.session.ref.key) } label: {
                    WorkerCard(item: w)
                }
                .buttonStyle(.plain)
            }
            if leader.running, hubs.hub(leader.hubId)?.canSteer == true {
                Button(role: .destructive, action: onStop) {
                    Text("解散队伍").frame(maxWidth: .infinity, minHeight: 32)
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.roundedRectangle(radius: 12))
                .padding(.top, 8)
                Text("结束 Leader 和它的 Worker，关掉页签，改动留在各自的目录里")
                    .font(.footnote).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity)
                    .multilineTextAlignment(.center)
            }
        }
    }
}

/// A worker on its leader's page: its task, where it stands, its state and
/// agent.
struct WorkerCard: View {
    let item: HubSession
    /// A row of a list, which draws the card itself.
    var plain = false

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            SessionFace(hubId: item.hubId, session: item.session, project: item.project, size: 28)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(item.goal).font(.subheadline.weight(.semibold)).lineLimit(1)
                if !item.nowLine.isEmpty {
                    Text(item.nowLine).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                }
                HStack(spacing: 6) {
                    StateDot(state: item.state, size: 7).accessibilityHidden(true)
                    Text([workerState, agentLabel(item.session.agent)].joined(separator: " · ")).lineLimit(1)
                }
                .font(.caption).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(plain ? 0 : 12)
        .background(plain ? .clear : Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 16))
        .contentShape(.rect(cornerRadius: 16))
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
    }

    private var workerState: String {
        if item.session.takenOver { return "你接管了" }
        switch item.state {
        case .needsYou: return "等 Leader 答"
        case .working: return "工作中"
        case .unread: return "做完了"
        case .offline: return "已结束"
        default: return "空闲"
        }
    }
}

/// On top of a worker's page: the way back to its leader, and what talking
/// to it does (§11.3).
struct WorkerBar: View {
    let item: HubSession
    let leader: HubSession?
    let canTakeOver: Bool
    let onLeader: () -> Void
    let onTakeOver: () async -> Void

    @State private var busy = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button(action: onLeader) {
                HStack(spacing: 4) {
                    Text(projectTitle(item.project)).foregroundStyle(.secondary)
                    Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                    Text(leader?.goal ?? "Leader").lineLimit(1)
                    Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                    Text("Worker：\(item.goal)").foregroundStyle(.secondary).lineLimit(1)
                }
                .font(.footnote)
                .frame(minHeight: 32)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .disabled(leader == nil)
            .accessibilityLabel("回到 Leader「\(leader?.goal ?? "")」")
            if !item.session.takenOver {
                HStack(spacing: 8) {
                    Text("这是 Leader 派的 Worker，你说的话会打断它的安排")
                        .font(.footnote).foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if canTakeOver {
                        Button {
                            busy = true
                            Task { await onTakeOver(); busy = false }
                        } label: {
                            Text("接管").lineLimit(1).fixedSize().opacity(busy ? 0 : 1)
                                .overlay { if busy { ProgressView().controlSize(.small) } }
                        }
                        .answerStyle(primary: false)
                        .buttonBorderShape(.capsule)
                        .controlSize(.small)
                        .disabled(busy)
                        .accessibilityLabel("接管这个 Worker")
                    }
                }
                .padding(12)
                .background(Color(uiColor: .secondarySystemFill), in: .rect(cornerRadius: 12))
            }
        }
    }
}

/// The edits as a page of their own: git's view of the directory
/// (docs/features.md §3.6).
struct ChangesPage: View {
    let model: SessionModel
    let onPick: (ChangedFile) -> Void

    var body: some View {
        List { ChangesSections(model: model, onPick: onPick) }
            .listStyle(.insetGrouped)
            .navigationTitle("改动")
    }
}
