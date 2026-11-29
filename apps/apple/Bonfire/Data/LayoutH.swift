import Foundation

// Layout H (the user's pick of 2026-11-27): the sidebar, the Fire Keeper
// and the home in one strip; no 「等你」 sections, a red dot on the row
// that asks, answered in place. Only the words on screen change: code,
// fields and the protocol keep keeper.

/// Which shell the app shows: the tabs, or layout H (docs/layout.md 12).
/// A release build shows layout H (from 2026-11-29); the user default
/// BONFIRE_LAYOUT = "tabs" brings the tabs back. Debug builds, which the
/// tests and the simulator drivers run, keep the tabs unless BONFIRE_LAYOUT=h
/// is in the environment (SIMCTL_CHILD_BONFIRE_LAYOUT=h) or given as
/// `-BONFIRE_LAYOUT h` at launch.
enum AppLayout: Equatable {
    case tabs, h

    static let current: AppLayout = {
        #if DEBUG
        let v = ProcessInfo.processInfo.environment["BONFIRE_LAYOUT"] ?? UserDefaults.standard.string(forKey: "BONFIRE_LAYOUT")
        return v?.lowercased() == "h" ? .h : .tabs
        #else
        return UserDefaults.standard.string(forKey: "BONFIRE_LAYOUT")?.lowercased() == "tabs" ? .tabs : .h
        #endif
    }()
}

/// Fallback Fire Keeper session id for legacy hubs / demos before SESSION_ROLE_FIRE_KEEPER.
let fireKeeperSessionID = "claude:fire-keeper"

extension SessionSummary {
    var isFireKeeper: Bool { role == .fireKeeper || ref.sessionID == fireKeeperSessionID }
}

/// Layout H's names on screen.
enum HNames {
    /// The user's own agent: in English in the Chinese UI too.
    static let fireKeeper = "Fire Keeper"

    /// The home page: in English in every language, like the Fire Keeper.
    static let agents = "Agents"

    /// A session waiting on the user's answer: 「要你回答」 in layout H,
    /// 「等你」 in the tabs (ui-guidelines 11.10).
    static var waiting: String { AppLayout.current == .h ? "要你回答" : "等你" }

    /// A card's headline in layout H's words, where they differ from the
    /// tabs' 「…等你…」 (ui-guidelines 11.10); nil: the same in both.
    static func cardHeadline(_ kind: String, agent: String) -> String? {
        guard AppLayout.current == .h else { return nil }
        let who = agentLabel(agent).isEmpty ? "agent" : agentLabel(agent)
        switch kind {
        case "plan": return "计划要你批"
        case "dialog": return "\(who) 要你选择"
        case "form": return "\(who) 要你填写"
        case "question", "permission": return nil
        default: return waiting
        }
    }

    /// The rules for what the Agents page shows (「首页规则」 in the tabs).
    static let agentsRules = "Agents 规则"

    /// The rules page's name as the shown layout calls it.
    static var rules: String { AppLayout.current == .h ? agentsRules : "首页规则" }

    /// A project's keeper: "acme-api Smith".
    static func smith(_ project: String) -> String { "\(projectTitle(project)) Smith" }

    /// A project's keeper as the shown layout calls it: 「… Smith」 in
    /// layout H, 「… Keeper」 in the tabs.
    static func keeper(_ project: String) -> String {
        AppLayout.current == .h ? smith(project) : "\(projectTitle(project)) Keeper"
    }

    /// A session's name on a row: a keeper's "… Smith", else its goal.
    static func of(_ s: HubSession) -> String {
        if s.session.isFireKeeper { return fireKeeper }
        return s.role == .keeper ? smith(s.project) : s.goal
    }
}

/// A session's name on its page. Layout H: a project's keeper is
/// 「acme Smith」, not its agent's 「Keeper」, unless the user named it. The
/// tabs keep its title.
func sessionTitle(_ s: SessionSummary, project: String) -> String {
    AppLayout.current == .h && s.role == .keeper && !s.titleByUser && !project.isEmpty ? HNames.smith(project) : s.displayTitle
}

/// Where each row first came on a page that keeps rows put (ui-guidelines
/// 7.10): a row gets the next place when it first shows, and loses it when
/// it leaves, so the record does not grow with every session ever seen.
struct RowOrder: Equatable {
    private(set) var places: [String: Int] = [:]
    private var next = 0

    /// The rows on the page now, in the order they come.
    mutating func update(_ ids: [String]) {
        let now = Set(ids)
        places = places.filter { now.contains($0.key) }
        for id in ids where places[id] == nil {
            places[id] = next
            next += 1
        }
    }
}

/// The Agents page's rows while a line on one of them is typed in
/// (ui-guidelines 7.10, as the web's steadySplit): which rows there were
/// and in what order, ids only. The sessions themselves are always the
/// live ones, so a new red dot shows and an ended session goes; a row that
/// stops asking stays where it was, one that starts comes in after the
/// rest of its group, a new group after the others.
struct SteadyRows: Equatable {
    var smiths: [String]
    var groups: [String]
    var leaders: [String: [String]]
    var solo: [String]

    init(smiths: [HubSession], groups: [LeaderGroup], solo: [HubSession]) {
        self.smiths = smiths.map(\.id)
        self.groups = groups.map(\.project)
        leaders = Dictionary(uniqueKeysWithValues: groups.map { ($0.project, $0.leaders.map(\.id)) })
        self.solo = solo.map(\.id)
    }

    /// The live sessions on the page, by id: running, not done, not the
    /// Fire Keeper. When `includeStale` is true (offline cache view in Layout H),
    /// cached sessions remain visible while marked quiet.
    static func live(_ listed: [HubSession], includeStale: Bool = false) -> [String: HubSession] {
        Dictionary(listed.filter { $0.running && !$0.finished && (includeStale || !$0.stale) && !$0.session.isFireKeeper }.map { ($0.id, $0) },
                   uniquingKeysWith: { a, _ in a })
    }

    /// `rows` (live, in their order) as they were: the kept ones still
    /// live first, in their order, then the new ones.
    static func rows(_ rows: [HubSession], kept: [String]?, live: [String: HubSession]) -> [HubSession] {
        guard let kept else { return rows }
        let stay = kept.compactMap { live[$0] }
        let ids = Set(stay.map(\.id))
        return stay + rows.filter { !ids.contains($0.id) }
    }

    func groups(_ now: [LeaderGroup], live: [String: HubSession]) -> [LeaderGroup] {
        var out: [LeaderGroup] = []
        for p in groups {
            let rows = Self.rows(now.first { $0.project == p }?.leaders ?? [], kept: leaders[p], live: live)
            if !rows.isEmpty { out.append(LeaderGroup(project: p, leaders: rows)) }
        }
        return out + now.filter { !groups.contains($0.project) }
    }
}

/// What a row on layout H's home has the user answer, worked out from its
/// card.
enum HAnswer {
    /// A permission: 「允许这一次」 right on the row.
    case allow(Resolution)
    /// One question, a few answers: each a button, the recommended first.
    case choose([QuickAnswer])
    /// A question asked in words, no card (a Smith's or Leader's 「求助」):
    /// one line typed right there, sent as a message to the session that
    /// asked (docs/layout.md 12.1).
    case reply(HubSession)
    /// Anything else: the session. A permission that cannot be undone, or
    /// that cannot be allowed just this once (its agent offers only wider
    /// grants, which take a second tap there: ui-guidelines 6.4), too.
    case open
}

/// A row's question, as layout H shows it.
struct HAsk {
    let item: HubSession
    /// The card the user answers; nil when the hub says it waits but has none.
    let card: Interaction?
    /// The Worker it comes from, on its Leader's row (askingWorker): the
    /// card is that Worker's.
    var worker: HubSession? = nil

    /// A permission, when that is what it asks.
    var permission: Bonfire_V1_PermissionRequest? {
        if case .permission(let p)? = card?.content { return p }
        return nil
    }

    /// Cannot be undone: never one tap from a row (ui-guidelines 6.4).
    var destructive: Bool { permission.map(isDestructive) ?? false }

    /// The session whose question in words this is: its own escalation,
    /// with no card on it and none pending in the session (one not here yet
    /// is no time to type into an agent showing a menu). A reply goes there
    /// as a message and the hub takes the question back. A Worker's
    /// question on its Leader's row is not answered there: the session
    /// opens (docs/layout.md 12.1).
    var replyTo: HubSession? { HAsk.repliable(item) && card == nil && worker == nil ? item : nil }

    /// Whether a session asks in words only, nothing pending in it.
    static func repliable(_ s: HubSession) -> Bool {
        let e = s.session.escalation
        return !e.text.trimmed.isEmpty && e.interactionID.isEmpty && s.session.pendingInteractions == 0
    }

    /// What the row asks, to tell when that changes: its card, else the
    /// asker's question in words.
    var key: String {
        if let card { return "card:" + card.id }
        let e = (worker ?? item).session.escalation
        return "words:\(e.interactionID)|\(e.text.trimmed)"
    }

    var answer: HAnswer {
        guard let card else { return replyTo.map(HAnswer.reply) ?? .open }
        if permission != nil {
            // Undoable, offered once, and its command shown: else the session (6.4).
            if !allowsOnceAway(card) { return .open }
            return .allow(.with { $0.permission = .with { $0.allow = true; $0.scope = .once } })
        }
        if case .question = card.content {
            let quick = quickAnswers(card)
            guard !quick.isEmpty else { return .open }
            // The recommended first (ui-guidelines 8.12).
            return .choose(quick.filter(\.primary) + quick.filter { !$0.primary })
        }
        return .open
    }

    /// A plan, to be read on the session page before it is approved.
    var isPlan: Bool {
        if case .plan? = card?.content { return true }
        return false
    }

    /// The panel's one way to the session: 「看计划」 for a plan, else
    /// 「打开会话」.
    var openLabel: String { isPlan ? "看计划" : "打开会话" }

    /// What it asks, in one line: the question, or 「要运行 npm test」.
    /// On the asker's own row, without 「Leader 求助：」 (ui-guidelines 0.4).
    var line: String {
        // Whose it is, on its Leader's row, as on the web.
        if let worker { return "\(worker.goal)（Worker）：" + ownLine(worker) }
        return ownLine(item)
    }

    private func ownLine(_ who: HubSession) -> String {
        if let p = permission { return "\(permissionVerb(p)) \(permissionSubject(p))" }
        let s = who.session
        if let e = s.escalation.text.trimmed.nonEmpty { return firstLine(e) }
        if let a = s.brief.ask.trimmed.nonEmpty { return firstLine(a) }
        if let card { return cardLine(card) }
        return who.nowLine
    }

    /// What the row says once answered (ui-guidelines 5.11, 6.4).
    func answered(_ picked: String? = nil) -> String {
        if let p = permission { return "已允许这一次：\(permissionSubject(p))" }
        return "已回答：\(picked ?? "")"
    }
}

/// One reply typed on a row, and the message id it goes with: the same
/// words sent again (a retry after a failure) keep their id, so the hub
/// takes them once (ui-guidelines 5.7); other words, or after it was sent,
/// a new one.
struct ReplyDraft: Equatable {
    private var words = ""
    private var id = ""

    mutating func id(for text: String) -> String {
        if text != words || id.isEmpty {
            words = text
            id = UUID().uuidString
        }
        return id
    }

    /// Sent: the next words are a new message.
    mutating func sent() { self = ReplyDraft() }
}

/// A card in one line: a plan as 「计划要你批：<its title>」, not its
/// markdown's first line (「# 添加 LICENSE 文件」); the rest its text's
/// first line.
func cardLine(_ card: Interaction) -> String {
    if case .plan(let p)? = card.content {
        let title = planTitle(p.planMarkdown)
        return title.isEmpty ? "计划要你批" : "计划要你批：\(title)"
    }
    if case .permission(let p)? = card.content { return "\(permissionVerb(p)) \(permissionSubject(p))" }
    return firstLine(cardText(card))
}

/// A plan's title: its first line that says something, without the
/// markdown around it (「# 」, 「**」).
func planTitle(_ markdown: String) -> String {
    for raw in markdown.split(whereSeparator: \.isNewline) {
        var line = raw.trimmingCharacters(in: .whitespaces)
        while line.hasPrefix("#") { line.removeFirst() }
        line = line.replacingOccurrences(of: "**", with: "").replacingOccurrences(of: "__", with: "").trimmed
        if !line.isEmpty { return line }
    }
    return ""
}

/// An option's words without the 「（推荐）」 displayLabel adds: the row
/// says 「推荐」 its own way (ui-guidelines 8.12).
func optionLabel(_ q: QuickAnswer) -> String {
    q.label.replacingOccurrences(of: "（推荐）", with: "").trimmed
}

/// 「要运行」 a command, 「要改」 a file.
func permissionVerb(_ p: Bonfire_V1_PermissionRequest) -> String {
    ["edit", "write", "multiedit", "notebookedit", "filechange", "apply_patch"].contains(p.toolName.lowercased()) ? "要改" : "要运行"
}

/// A permission whose action cannot be undone: the daemon says so for the
/// request (PermissionRequest.destructive), or the agent for an option.
func isDestructive(_ p: Bonfire_V1_PermissionRequest) -> Bool {
    p.destructive || p.options.contains(where: \.destructive)
}

/// The confirm before allowing it: the daemon's reason names the command
/// that counts, which may not be the summary's first line.
func destructiveConfirm(_ p: Bonfire_V1_PermissionRequest) -> String {
    let why = p.destructiveReason.trimmingCharacters(in: .whitespaces)
    return why.isEmpty ? "「\(p.summary.isEmpty ? p.toolName : p.summary)」做了就改不回来" : "\(why)，做了就改不回来"
}

/// What a destructive permission's card says, with why when the daemon
/// says (「这一步改不回来：「rm -rf out」会递归或强制删除文件」).
func destructiveLine(_ p: Bonfire_V1_PermissionRequest) -> String {
    let why = p.destructiveReason.trimmingCharacters(in: .whitespaces)
    return why.isEmpty ? "这一步改不回来" : "这一步改不回来：\(why)"
}

/// A Worker of `leader` (not taken over) waiting on the user while the
/// Leader itself does not: its question goes on the Leader's row, as web
/// layout H's askTarget does. `children`: the sessions under the Leader.
func askingWorker(_ leader: HubSession, children: [HubSession]) -> HubSession? {
    guard leader.role == .leader, !leader.waitsOnYou, !leader.finished else { return nil }
    return children.first { $0.role == .worker && !$0.session.takenOver && $0.running && $0.waitsOnYou }
}

/// Whether a row has a red dot: it waits on the user, or (a Leader) one of
/// its Workers does. Workers ask through their Leader, unless taken over;
/// the Fire Keeper has a page of its own.
func asksUser(_ s: HubSession, children: [HubSession] = []) -> Bool {
    (s.waitsOnYou && (s.role != .worker || s.session.takenOver) && !s.session.isFireKeeper)
        || askingWorker(s, children: children) != nil
}

/// What a red dot says to VoiceOver: 「有 1 件要你回答」.
func askSpoken(_ count: Int = 1) -> String { "有 \(count) 件要你回答" }

/// What a Leader is on, for its second line: 「在比对两种去重办法 · 3/5 ·
/// +58 −12 · 2W」. The words are cut first; numbers and time never are
/// (ui-guidelines 7.8).
struct LeaderStatus: Equatable {
    /// The running step while it works, else its brief's now; its latest
    /// step when nothing else says.
    var doing = ""
    var todoDone = 0
    var todoTotal = 0
    var added = 0
    var removed = 0
    var workers = 0
    var failed = 0

    init(_ s: HubSession, team: TeamLine) {
        let x = s.session
        let working = s.state == .working
        let brief = x.brief.now.trimmed
        doing = (working ? x.activity.trimmed.nonEmpty ?? brief.nonEmpty : brief.nonEmpty)
            ?? x.recent.last?.trimmed.nonEmpty ?? s.nowLine
        todoTotal = x.todos.count
        todoDone = x.todos.filter { $0.status == .done }.count
        added = Int(x.linesAdded)
        removed = Int(x.linesRemoved)
        workers = team.workers
        failed = team.failed
    }

    /// The numbers read out as words (the line itself is mostly numbers).
    var spoken: String {
        var out: [String] = []
        if !doing.isEmpty { out.append(doing) }
        if todoTotal > 0 { out.append("待办做完 \(todoDone) 项，共 \(todoTotal) 项") }
        if added + removed > 0 { out.append("加了 \(added) 行，删了 \(removed) 行") }
        if workers > 0 { out.append("\(workers) 个 Worker" + (failed > 0 ? "，\(failed) 个出错" : "")) }
        return out.joined(separator: "，")
    }
}

/// Layout H's home (docs/layout.md 12.3, the phone): every Smith, the running
/// Leaders by project, then the sessions on their own that ask, and one
/// row to all of them. The Fire Keeper is on its own page.
struct HHome: Equatable {
    var sections: HomeSections
    /// On their own and asking: rows of their own, answered in place. The
    /// rest, those with news too, are behind the one 「独行 · N 个会话 ›」
    /// row (docs/layout.md 12.3, 2026-11-29). A Worker the user took over
    /// is on its own too: when it asks, it lights the 「Agents」 dot
    /// (`asking`), so it needs a row to answer on.
    var solo: [HubSession]
    /// All on their own, behind 「独行 · N 个会话 ›」.
    var soloCount: Int

    /// `keep`: rows just answered, saying so for about two seconds
    /// (HAsks.held): one on its own stays on the page until then, though
    /// it is back at work (ui-guidelines 5.11).
    /// `includeStale`: keeps cached Smiths/Leaders visible (without red dots) when
    /// the active space is unreachable (docs/spaces.md §3.2).
    init(_ listed: [HubSession], keep: Set<String> = [], includeStale: Bool = false) {
        let mine = listed.filter { !$0.session.isFireKeeper }
        sections = HomeSections(mine, includeStale: includeStale)
        // `waiting` holds Workers only when taken over (HomeSections), so every one there that asks has a row.
        solo = sections.waiting + (sections.fresh + sections.solo).filter { keep.contains($0.id) }
        soloCount = sections.solo.count + sections.fresh.count + sections.waiting.count
    }

    /// Rows with a red dot: every one of them is a row on the page (a
    /// Smith, a Leader, or one on its own in `solo`).
    var asking: Int {
        sections.keepers.filter { asksUser($0) }.count
            + sections.leaders.reduce(0) { n, g in n + g.leaders.filter { asksUser($0, children: sections.children[$0.id] ?? []) }.count }
            + sections.waiting.filter { asksUser($0) }.count
    }

    /// Nothing but the Fire Keeper anywhere.
    var isEmpty: Bool { sections.keepers.isEmpty && sections.leaders.isEmpty && soloCount == 0 }

    /// A project's Leaders shown before 「还有 N 个」; one that asks is never
    /// folded away, its red dot must show.
    static let foldAfter = 3

    /// The Leaders' groups as the home keeps them (ui-guidelines 7.10):
    /// projects A–Z, as the Smiths; in a group, each where it first came
    /// (`seen`, first come first), so a row answered or newly asking does
    /// not move under the finger.
    static func stable(_ groups: [LeaderGroup], seen: [String: Int]) -> [LeaderGroup] {
        groups
            .map { g in
                let order = Dictionary(uniqueKeysWithValues: g.leaders.enumerated().map { ($0.element.id, $0.offset) })
                return LeaderGroup(project: g.project, leaders: g.leaders.sorted {
                    (seen[$0.id] ?? Int.max, order[$0.id] ?? 0) < (seen[$1.id] ?? Int.max, order[$1.id] ?? 0)
                })
            }
            .sorted { $0.project.localizedStandardCompare($1.project) == .orderedAscending }
    }

    /// Rows in the order they first came (`seen`), so one answered, newly
    /// asking or done does not move under the finger (ui-guidelines 7.10).
    static func stable(_ rows: [HubSession], seen: [String: Int]) -> [HubSession] {
        let order = Dictionary(uniqueKeysWithValues: rows.enumerated().map { ($0.element.id, $0.offset) })
        return rows.sorted {
            (seen[$0.id] ?? Int.max, order[$0.id] ?? 0) < (seen[$1.id] ?? Int.max, order[$1.id] ?? 0)
        }
    }

    static func shown(_ g: LeaderGroup, unfolded: Bool, children: [String: [HubSession]] = [:]) -> [HubSession] {
        unfolded ? g.leaders : g.leaders.enumerated().filter { $0.offset < foldAfter || asksUser($0.element, children: children[$0.element.id] ?? []) }.map(\.element)
    }
}

extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}
