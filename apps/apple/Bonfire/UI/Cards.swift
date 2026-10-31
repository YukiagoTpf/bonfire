import SwiftUI

typealias Resolution = Bonfire_V1_Resolution

/// A quick answer a card offers in place.
struct QuickAnswer: Identifiable {
    let label: String
    let resolution: Resolution
    var primary = false

    var id: String { label }
}

/// The answers that fit on a card. Anything that needs typing (free text,
/// multiple choice, plan feedback) happens on the session page.
func quickAnswers(_ ix: Interaction) -> [QuickAnswer] {
    switch ix.content {
    case .permission(let p):
        var out = [QuickAnswer(label: "允许", resolution: .with { $0.permission = .with { $0.allow = true; $0.scope = .once } }, primary: true)]
        if p.scopes.contains(.session) {
            out.append(QuickAnswer(label: "本会话都允许", resolution: .with { $0.permission = .with { $0.allow = true; $0.scope = .session } }))
        }
        out.append(QuickAnswer(label: "拒绝", resolution: .with { $0.permission = .with { $0.allow = false } }))
        return out
    case .plan:
        return [
            QuickAnswer(label: "批准，自动接受编辑", resolution: .with { $0.plan = .with { $0.approve = true; $0.mode = .acceptEdits } }, primary: true),
            QuickAnswer(label: "批准，逐个确认", resolution: .with { $0.plan = .with { $0.approve = true; $0.mode = .default } }),
        ]
    case .question(let q):
        guard q.questions.count == 1, let only = q.questions.first, !only.multiSelect else { return [] }
        return only.options.map { o in
            // The words go back as they were; only the display changes.
            QuickAnswer(label: displayLabel(o.label), resolution: .with {
                $0.answers = .with { $0.answers = [.with { $0.question = only.question; $0.selected = [o.label] }] }
            }, primary: isRecommended(o.label))
        }
    case .dialog(let d):
        return d.options.filter { $0.kind != "type_something" }.enumerated().map { i, o in
            QuickAnswer(label: o.label, resolution: .with { $0.dialog = .with { $0.optionKey = o.key; $0.rev = d.rev } }, primary: i == 0)
        }
    case nil:
        return []
    }
}

private let recommended = "(Recommended)"

func isRecommended(_ label: String) -> Bool { label.contains(recommended) }

/// An option as shown: Claude's "(Recommended)" in our words.
func displayLabel(_ label: String) -> String {
    isRecommended(label) ? label.replacingOccurrences(of: recommended, with: "").trimmingCharacters(in: .whitespaces) + "（推荐）" : label
}

/// The text a card shows: the question, plan, command or dialog.
func cardText(_ ix: Interaction) -> String {
    switch ix.content {
    case .question(let q): q.questions.map(\.question).joined(separator: "\n")
    case .plan(let p): p.planMarkdown
    case .permission(let p): "\(p.toolName): \(p.summary)"
    case .dialog(let d): [d.header, d.question].filter { !$0.isEmpty }.joined(separator: "\n")
    case nil: ix.title
    }
}

/// The card's headline: who asks, and for what.
func cardTitle(_ ix: Interaction, agent: String) -> String {
    let who = agentLabel(agent).isEmpty ? "agent" : agentLabel(agent)
    switch ix.content {
    case .question: return "\(who) 在问你"
    case .plan: return "计划等你批准"
    case .permission: return "\(who) 请求授权"
    case .dialog: return "\(who) 等你选择"
    case nil: return "需要你"
    }
}

/// One icon per kind of card.
func cardIcon(_ ix: Interaction) -> String {
    switch ix.content {
    case .question: "questionmark"
    case .plan: "list.clipboard"
    case .permission: "shield"
    default: "terminal"
    }
}

/// The icon of a card, on a tile of its state's tint.
struct CardIconTile: View {
    let ix: Interaction
    var size: CGFloat = 32

    var body: some View {
        Image(systemName: cardIcon(ix))
            .font(.system(size: size * 0.44, weight: .semibold))
            .foregroundStyle(StateTone.needsYou.dot)
            .frame(width: size, height: size)
            .background(StateTone.needsYou.tint, in: .rect(cornerRadius: 9))
    }
}

/// The answer to a card, or why it did not count.
func answerCard(_ hubs: Hubs, hub: String, interaction: String, _ r: Resolution) async -> String? {
    do {
        try await hubs.resolve(hub, interaction: interaction, r)
        return nil
    } catch let e as HubError {
        switch e.code {
        case "already_resolved":
            let by = e.detail?.alreadyResolved.resolvedBy
            return by?.deviceID == "local" ? "已在电脑上处理" : "已在 \(by?.deviceName.nonEmpty ?? "别的设备") 上回答"
        case "prompt_changed": return "屏幕上的内容变了，请看新的卡片"
        case "expired": return "已经过期了"
        case "disconnected": return "没连上 hub"
        default: return e.message.isEmpty ? e.code : e.message
        }
    } catch {
        return error.localizedDescription
    }
}

extension String {
    /// Nil when empty, for `??`.
    var nonEmpty: String? { isEmpty ? nil : self }
}

/// A "needs you" card with its quick answers (docs/architecture.md §5.6):
/// who asks and where, what they ask, and the answers that fit a tap.
struct NeedsYouCard: View {
    let ix: Interaction
    let agent: String
    let sessionTitle: String
    let place: String
    let onAnswer: (Resolution) async -> String?
    let onOpen: () -> Void

    @State private var busy: String?
    @State private var error: String?
    @State private var answered = 0
    @State private var failed = 0

    var body: some View {
        Panel(border: StateTone.needsYou.dot.opacity(0.28)) {
            VStack(alignment: .leading, spacing: Space.m + Space.xxs) {
                Button(action: onOpen) {
                    HStack(spacing: Space.l - Space.xxs) {
                        CardIconTile(ix: ix)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(cardTitle(ix, agent: agent)).font(.rowTitle).foregroundStyle(Palette.text).lineLimit(1)
                            Text([sessionTitle, place].filter { !$0.isEmpty }.joined(separator: " · "))
                                .font(.caption).foregroundStyle(Palette.textSecondary).lineLimit(1)
                        }
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.right").font(.system(size: 13, weight: .semibold)).foregroundStyle(Palette.textTertiary)
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityHint("打开会话")

                if case .permission = ix.content {
                    Text(cardText(ix)).font(.mono).foregroundStyle(Palette.text).lineLimit(6)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(Space.m + Space.xxs)
                        .background(Palette.well, in: .rect(cornerRadius: Radius.control))
                } else {
                    Text(cardText(ix)).font(.secondary).foregroundStyle(Palette.text).lineLimit(5)
                }
                let quick = quickAnswers(ix)
                if !quick.isEmpty {
                    FlowLayout(spacing: Space.m) {
                        ForEach(quick) { q in
                            Pill(label: q.label, emphasized: q.primary, enabled: busy == nil, busy: busy == q.label) {
                                answer(q)
                            }
                        }
                    }
                }
                if let error {
                    Text(error).font(.caption).foregroundStyle(StateTone.needsYou.text)
                }
            }
            .padding(Space.l + Space.xxs)
        }
        .sensoryFeedback(.success, trigger: answered)
        .sensoryFeedback(.error, trigger: failed)
    }

    private func answer(_ q: QuickAnswer) {
        busy = q.label
        error = nil
        Task {
            error = await onAnswer(q.resolution)
            if error == nil { answered += 1 } else { failed += 1 }
            busy = nil
        }
    }
}

/// Lays out children in rows, wrapping when a row is full.
struct FlowLayout: Layout {
    var spacing: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let rows = arrange(proposal.width ?? .infinity, subviews)
        let width = rows.map(\.width).max() ?? 0
        let height = rows.map(\.height).reduce(0, +) + spacing * CGFloat(max(rows.count - 1, 0))
        return CGSize(width: proposal.width ?? width, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for row in arrange(bounds.width, subviews) {
            var x = bounds.minX
            for i in row.items {
                let s = subviews[i].sizeThatFits(.unspecified)
                subviews[i].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: min(s.width, bounds.width), height: s.height))
                x += s.width + spacing
            }
            y += row.height + spacing
        }
    }

    private struct Row { var items: [Int] = []; var width: CGFloat = 0; var height: CGFloat = 0 }

    private func arrange(_ maxWidth: CGFloat, _ subviews: Subviews) -> [Row] {
        var rows: [Row] = []
        var row = Row()
        for (i, v) in subviews.enumerated() {
            let s = v.sizeThatFits(.unspecified)
            let w = min(s.width, maxWidth)
            if !row.items.isEmpty && row.width + spacing + w > maxWidth {
                rows.append(row)
                row = Row()
            }
            row.width += (row.items.isEmpty ? 0 : spacing) + w
            row.height = max(row.height, s.height)
            row.items.append(i)
        }
        if !row.items.isEmpty { rows.append(row) }
        return rows
    }
}
