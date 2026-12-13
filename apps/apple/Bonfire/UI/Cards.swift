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
        // Away from the session page only this once, and only what
        // allowsOnceAway lets through; wider grants take the session page's
        // whole card, a second tap there. What cannot be undone gets 「拒绝」
        // alone (ui-guidelines 6.4).
        let deny = QuickAnswer(label: "拒绝", resolution: .with { $0.permission = .with { $0.allow = false } })
        if isDestructive(p) { return [deny] }
        guard allowsOnceAway(ix) else { return [] }
        return [
            QuickAnswer(label: "允许", resolution: .with { $0.permission = .with { $0.allow = true; $0.scope = .once } }, primary: true),
            deny,
        ]
    case .plan:
        return [
            QuickAnswer(label: "批准，accept edits", resolution: .with { $0.plan = .with { $0.approve = true; $0.mode = .acceptEdits } }, primary: true),
            QuickAnswer(label: "批准，逐个确认", resolution: .with { $0.plan = .with { $0.approve = true; $0.mode = .default } }),
        ]
    case .question(let q):
        // Options with previews are picked on the session page, where the previews show.
        guard q.questions.count == 1, let only = q.questions.first, !only.multiSelect,
              !only.options.contains(where: { !$0.preview.isEmpty }) else { return [] }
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
    case .form, nil:
        return []
    }
}

/// Whether a permission can be allowed just this once. A headless agent's
/// card says so in its options (allow_once); the daemon refuses 「允许这一次」
/// on one offering only wider grants (docs/protocol.md 7.2), and a runtime
/// card with no options offers nothing to allow. A card from the screen or
/// a hook says it in its scopes; none said: once.
func offersOnce(_ p: Bonfire_V1_PermissionRequest, via: Bonfire_V1_InteractionVia = .unspecified) -> Bool {
    if !p.options.isEmpty { return p.options.contains { $0.kind == "allow_once" } }
    if via == .runtime { return false }
    return p.scopes.isEmpty || p.scopes.contains(.once)
}

/// Whether one tap away from the session page (a row, a brief, a home
/// card) may allow this card: a permission that can be undone, that its
/// agent lets through just this once, and whose command, if it runs one,
/// is shown (ui-guidelines 6.4).
func allowsOnceAway(_ ix: Interaction) -> Bool {
    guard case .permission(let p)? = ix.content else { return false }
    return !isDestructive(p) && offersOnce(p, via: ix.via) && showsWhole(p)
}

/// The command a permission would run, from its input, whatever the tool
/// is called: Claude's `command`, a headless agent's `cmd`, `CommandLine`,
/// an argv array. Nil: its input names none (or is not JSON).
func permissionCommand(_ p: Bonfire_V1_PermissionRequest) -> String? {
    guard let data = p.input.data(using: .utf8),
          let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else { return nil }
    let keys = ["command", "cmd", "commandline", "command_line", "script", "argv", "args"]
    for key in keys {
        guard let value = obj.first(where: { $0.key.lowercased() == key })?.value else { continue }
        if let c = value as? String, !c.trimmed.isEmpty { return c.trimmed }
        if let parts = value as? [String], !parts.isEmpty { return parts.joined(separator: " ") }
    }
    return nil
}

/// A tool that runs a command, by its name (Bash, shell, exec_command,
/// commandExecution, run_command, a terminal).
func runsCommand(_ p: Bonfire_V1_PermissionRequest) -> Bool {
    let name = p.toolName.lowercased()
    return ["bash", "shell", "exec", "command", "terminal", "run"].contains { name.contains($0) }
}

/// Whether a card shows what one tap would let through. One that runs a
/// command and has JSON input naming none (an ACP agent's card titled
/// 「Run the tests」) shows only words about it: not allowed from afar.
/// Input that is not JSON is the command or the agent's dialog itself.
func showsWhole(_ p: Bonfire_V1_PermissionRequest) -> Bool {
    guard runsCommand(p), permissionCommand(p) == nil else { return true }
    let isJSON = p.input.data(using: .utf8).flatMap { try? JSONSerialization.jsonObject(with: $0) } is [String: Any]
    return !isJSON
}

/// What a permission would run or change, as a card away from the
/// session shows it before one tap allows it: the command itself, from the
/// input. A headless Claude's or an ACP agent's card sums a command up in
/// its own words (「Check whether style.txt exists」); those go beside it
/// (permissionNote), never in its place.
func permissionSubject(_ p: Bonfire_V1_PermissionRequest) -> String {
    if let c = permissionCommand(p) { return c }
    return p.summary.trimmed.isEmpty ? p.input : p.summary
}

/// The agent's own words for what it would run, when they differ from
/// the command shown; nil otherwise.
func permissionNote(_ p: Bonfire_V1_PermissionRequest) -> String? {
    let s = p.summary.trimmed
    return s.isEmpty || s == permissionSubject(p) ? nil : s
}

/// The ways a permission card allows beyond once, each with what it lets
/// through. Claude's "this session" comes without a note.
func permissionGrants(_ p: Bonfire_V1_PermissionRequest) -> [Bonfire_V1_PermissionGrant] {
    if !p.grants.isEmpty { return p.grants }
    return p.scopes.contains(.session) ? [.with { $0.scope = .session }] : []
}

/// A way to allow on the session card, in our words (ui-guidelines 6.4);
/// its note says what it lets through.
func grantLabel(_ scope: Bonfire_V1_PermissionScope) -> String {
    switch scope {
    case .once: "允许这一次"
    case .session: "这个会话里都允许"
    case .always: "以后都允许"
    default: "这个会话里都允许"
    }
}

/// The text a card shows: the question, plan, command or dialog.
func cardText(_ ix: Interaction) -> String {
    switch ix.content {
    case .question(let q): questionsText(q.questions)
    case .plan(let p): p.planMarkdown
    case .permission(let p): "\(p.toolName): \(p.summary)"
    case .dialog(let d): [d.header, d.question].filter { !$0.isEmpty }.joined(separator: "\n")
    case .form(let f): [f.title, f.message].filter { !$0.isEmpty }.joined(separator: "\n").nonEmpty ?? ix.title
    case nil: ix.title
    }
}

/// Several questions: how many and what about, then the first
/// ("3 个问题：骨架 · 项目 · hub").
private func questionsText(_ qs: [Bonfire_V1_Question]) -> String {
    guard qs.count > 1 else { return qs.first?.question ?? "" }
    let about = qs.map { $0.header.isEmpty ? $0.question : $0.header }.joined(separator: " · ")
    return "\(qs.count) 个问题：\(about)\n\(qs[0].question)"
}

/// The card's headline: who asks, and for what.
func cardTitle(_ ix: Interaction, agent: String) -> String {
    let kind = switch ix.content {
    case .question: "question"
    case .plan: "plan"
    case .permission(let p): isDestructive(p) ? "permission_destructive" : "permission"
    case .dialog: "dialog"
    case .form: "form"
    case nil: ""
    }
    return HNames.cardHeadline(kind, agent: agent) ?? cardHeadline(kind, agent: agent)
}

/// One icon per kind of card.
func cardIcon(_ ix: Interaction) -> String {
    switch ix.content {
    case .question: "questionmark"
    case .plan: "list.clipboard"
    case .permission: BonfireIcon.permission.systemName
    case .form: "list.bullet.rectangle"
    default: "terminal"
    }
}

/// The icon of a card, on a tile of its state's tint.
struct CardIconTile: View {
    let ix: Interaction
    var size: CGFloat = 30

    var body: some View {
        Image(systemName: cardIcon(ix))
            .resizable()
            .scaledToFit()
            .frame(width: size * 0.46, height: size * 0.46)
            .foregroundStyle(StateTone.needsYou.dot)
            .frame(width: size, height: size)
            .background(StateTone.needsYou.tint, in: .rect(cornerRadius: size * 0.28))
    }
}

/// The outcome of a failed card answer: what to show and whether the user
/// should be offered 「看终端」.
struct CardAnswerFailure: Equatable {
    let message: String
    var offerTerminal: Bool = false
}

/// Maps a resolve error into user-facing wording and terminal-action hint.
func cardAnswerFailure(for error: Error) -> CardAnswerFailure {
    if let e = error as? HubError {
        switch e.code {
        case "already_resolved":
            let by = e.detail?.alreadyResolved.resolvedBy
            let msg = by?.deviceID == "local" ? "已在电脑上处理" : "已在 \(by?.deviceName.nonEmpty ?? "别的设备") 上回答"
            return CardAnswerFailure(message: msg)
        // In the user's words, not the app's: no "card", no "form" (docs/ui-guidelines.md 11.9).
        case "prompt_changed":
            return CardAnswerFailure(message: "电脑上的问题变了，按新的回答")
        case "refused":
            guard let d = e.detail, case .refusal(let r)? = d.detail else { return CardAnswerFailure(message: e.message) }
            // Answered by keys on the computer's screen (docs/protocol.md §7.4).
            switch r.refusal {
            case .notConfirmed: return CardAnswerFailure(message: "没答上，去终端看看", offerTerminal: true)
            case .inputDraft: return CardAnswerFailure(message: "电脑上有人正在答这个问题，等一下再答")
            default: return CardAnswerFailure(message: refusalText(r))
            }
        case "expired": return CardAnswerFailure(message: "这个问题已经过期了")
        case "disconnected": return CardAnswerFailure(message: "没连上 Firelink，连上再答")
        default: return CardAnswerFailure(message: plainReason(e).map { "没答上：\($0)" } ?? "没答上，再试一次")
        }
    }
    return CardAnswerFailure(message: failure("没答上", error))
}

/// The structured failure of answering a card, or nil when it succeeded.
func answerCardResult(_ hubs: Hubs, hub: String, interaction: String, _ r: Resolution) async -> CardAnswerFailure? {
    do {
        try await hubs.resolve(hub, interaction: interaction, r)
        return nil
    } catch {
        return cardAnswerFailure(for: error)
    }
}

/// The answer to a card, or why it did not count.
func answerCard(_ hubs: Hubs, hub: String, interaction: String, _ r: Resolution) async -> String? {
    await answerCardResult(hubs, hub: hub, interaction: interaction, r)?.message
}

extension String {
    /// Nil when empty, for `??`.
    var nonEmpty: String? { isEmpty ? nil : self }
}
