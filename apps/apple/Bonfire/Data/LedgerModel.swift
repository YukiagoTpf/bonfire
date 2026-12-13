import Foundation
import Observation

// MARK: - Ledger labels, sorting, and formatting (docs/layout.md §12.7)

/// Display label for a ledger entry's source (docs/ui-guidelines.md 11.8).
func ledgerSourceLabel(_ source: Bonfire_V1_LedgerSource) -> String {
    switch source {
    case .session: "会话"
    case .task: "任务"
    case .user: "你"
    case .git: "git"
    case .plugin: "插件"
    default: "其他"
    }
}

/// Fixed display order of note kinds (docs/layout.md §12.7).
let ledgerNoteKinds: [Bonfire_V1_LedgerNoteKind] = [.decision, .convention, .open, .pitfall]

/// Display label for a ledger note kind (docs/ui-guidelines.md 11.8).
func ledgerNoteKindLabel(_ kind: Bonfire_V1_LedgerNoteKind) -> String {
    switch kind {
    case .decision: "决定"
    case .convention: "约定"
    case .open: "待决"
    case .pitfall: "踩坑"
    default: "其他"
    }
}

/// Display label for a task state (matches hub taskStateName, docs/ui-guidelines.md 11.8).
func taskStateLabel(_ state: Bonfire_V1_TaskState) -> String {
    switch state {
    case .planning: "规划中"
    case .working: "进行中"
    case .waiting: "等待"
    case .review: "待验收"
    case .interrupted: "中断"
    case .done: "已完成"
    case .failed: "失败"
    default: "未知"
    }
}

/// Whether a task belongs in the collapsed 「已完成 N 个」 section.
func isTaskFinished(_ state: Bonfire_V1_TaskState) -> Bool {
    state == .done || state == .failed
}

/// Active task priority: 中断 → 等待 → 待验收 → 进行中 → 规划中 (docs/layout.md §12.7).
func taskStateRank(_ state: Bonfire_V1_TaskState) -> Int {
    switch state {
    case .interrupted: 0
    case .waiting: 1
    case .review: 2
    case .working: 3
    case .planning: 4
    case .done: 5
    case .failed: 6
    default: 7
    }
}

/// Splits and sorts a project's tasks into active and finished lists.
enum LedgerTaskGroups {
    static func split(_ tasks: [HubTask]) -> (active: [HubTask], finished: [HubTask]) {
        var active: [HubTask] = []
        var finished: [HubTask] = []
        for t in tasks {
            if isTaskFinished(t.state) {
                finished.append(t)
            } else {
                active.append(t)
            }
        }
        active.sort { a, b in
            let (ra, rb) = (taskStateRank(a.state), taskStateRank(b.state))
            if ra != rb { return ra < rb }
            if a.updatedAtMs != b.updatedAtMs { return a.updatedAtMs > b.updatedAtMs }
            return a.id < b.id
        }
        finished.sort { a, b in
            if a.updatedAtMs != b.updatedAtMs { return a.updatedAtMs > b.updatedAtMs }
            return a.id < b.id
        }
        return (active, finished)
    }

    /// One-line acceptance summary for a task row (docs/layout.md §12.7):
    /// e.g. "验收 2/3 · 2 份证据 · 1 份未看".
    static func summaryLine(_ task: HubTask) -> String? {
        guard task.hasAcceptance else { return nil }
        let criteria = task.acceptance.criteria
        let evidence = task.acceptance.evidence
        var parts: [String] = []
        if !criteria.isEmpty {
            let met = criteria.filter(\.met).count
            parts.append("验收 \(met)/\(criteria.count)")
        }
        if !evidence.isEmpty {
            parts.append("\(evidence.count) 份证据")
            let unreviewed = evidence.filter { !$0.reviewed }.count
            if unreviewed > 0 { parts.append("\(unreviewed) 份未看") }
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
}

/// Short monospace hash (7-8 chars) for git ledger refs.
func shortGitHash(_ ref: String) -> String {
    let trimmed = ref.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.count <= 8 { return trimmed }
    return String(trimmed.prefix(8))
}

/// One kind group of notes (empty groups are omitted, ui-guidelines 5.1).
struct LedgerNoteGroup: Identifiable, Equatable {
    let kind: Bonfire_V1_LedgerNoteKind
    let title: String
    let notes: [LedgerNote]

    var id: Int { kind.rawValue }

    /// Groups undeleted notes by fixed kind order. Within each group, unreviewed
    /// notes come first, then newest `updatedAtMs`; when `steadyOrder` is
    /// provided (ui-guidelines 7.10), items keep their current positions.
    static func group(_ notes: [LedgerNote], steadyOrder: [String: Int] = [:]) -> [LedgerNoteGroup] {
        let alive = notes.filter { !$0.deleted }
        let byKind = Dictionary(grouping: alive, by: \.kind)
        return ledgerNoteKinds.compactMap { kind in
            guard let list = byKind[kind], !list.isEmpty else { return nil }
            let sorted = list.sorted { a, b in
                if !steadyOrder.isEmpty {
                    let pa = steadyOrder[a.id] ?? Int.max
                    let pb = steadyOrder[b.id] ?? Int.max
                    if pa != pb { return pa < pb }
                }
                if a.reviewed != b.reviewed { return !a.reviewed }
                if a.updatedAtMs != b.updatedAtMs { return a.updatedAtMs > b.updatedAtMs }
                return a.id < b.id
            }
            return LedgerNoteGroup(kind: kind, title: ledgerNoteKindLabel(kind), notes: sorted)
        }
    }
}

// MARK: - Pure LedgerState (tested directly in BonfireTests)

/// Pure state container for one project's ledger entries and notes.
struct LedgerState: Equatable {
    var projectId: String
    /// Entries, newest first.
    var entries: [LedgerEntry] = []
    /// Live entries received while the user is interacting with the list (ui-guidelines 7.10).
    var bufferedEntries: [LedgerEntry] = []
    var moreBefore = false
    /// Undeleted notes.
    var notes: [LedgerNote] = []
    var loadedEntries = false
    var loadedNotes = false

    enum UpdateEffect: Equatable {
        case none
        case mergedInto(String)
        case refetch
    }

    var unreviewedNoteCount: Int {
        notes.filter { !$0.reviewed && !$0.deleted }.count
    }

    var oldestEntryId: String? { entries.last?.id }

    mutating func applyInitialPage(_ reply: Bonfire_V1_LedgerPageReply) {
        var seen = Set<String>()
        var fresh: [LedgerEntry] = []
        for e in reply.entries where seen.insert(e.id).inserted {
            fresh.append(e)
        }
        entries = fresh
        bufferedEntries = []
        moreBefore = reply.moreBefore
        loadedEntries = true
    }

    mutating func appendEarlierPage(_ reply: Bonfire_V1_LedgerPageReply) {
        var seen = Set(entries.map(\.id))
        for e in bufferedEntries { seen.insert(e.id) }
        for e in reply.entries where seen.insert(e.id).inserted {
            entries.append(e)
        }
        moreBefore = reply.moreBefore
    }

    mutating func applyNotes(_ list: [LedgerNote]) {
        var byId: [String: LedgerNote] = [:]
        for n in list where !n.deleted {
            byId[n.id] = n
        }
        notes = Array(byId.values)
        loadedNotes = true
    }

    @discardableResult
    mutating func applyUpdate(_ update: Bonfire_V1_LedgerUpdate, holdingLive: Bool = false) -> UpdateEffect {
        if !update.mergedInto.isEmpty {
            return .mergedInto(update.mergedInto)
        }
        if update.refetch {
            return .refetch
        }
        if !update.entries.isEmpty {
            let existing = Set(entries.map(\.id)).union(bufferedEntries.map(\.id))
            var seen = existing
            var incoming: [LedgerEntry] = []
            for e in update.entries where seen.insert(e.id).inserted {
                incoming.append(e)
            }
            if !incoming.isEmpty {
                // Keep newest first when prepending.
                let ordered = incoming.sorted { a, b in
                    if a.atMs != b.atMs { return a.atMs > b.atMs }
                    return a.id > b.id
                }
                if holdingLive {
                    bufferedEntries.insert(contentsOf: ordered, at: 0)
                } else {
                    entries.insert(contentsOf: ordered, at: 0)
                }
            }
        }
        for n in update.notes {
            upsertNote(n)
        }
        return .none
    }

    mutating func flushBuffered() {
        guard !bufferedEntries.isEmpty else { return }
        var seen = Set(entries.map(\.id))
        let fresh = bufferedEntries.filter { seen.insert($0.id).inserted }
        entries.insert(contentsOf: fresh, at: 0)
        bufferedEntries = []
    }

    mutating func upsertEntry(_ entry: LedgerEntry) {
        guard !entry.id.isEmpty else { return }
        if let i = entries.firstIndex(where: { $0.id == entry.id }) {
            entries[i] = entry
        } else {
            entries.insert(entry, at: 0)
        }
    }

    mutating func upsertNote(_ note: LedgerNote) {
        if note.deleted {
            notes.removeAll { $0.id == note.id }
            return
        }
        if let i = notes.firstIndex(where: { $0.id == note.id }) {
            notes[i] = note
        } else {
            notes.append(note)
        }
    }
}

// MARK: - NoteEditorState (optimistic lock conflict handling, ui-guidelines 5.12)

/// Pure state for creating/editing a ledger note, including `conflict` recovery.
struct NoteEditorState: Equatable {
    static let maxTitleLength = 128
    static let maxBodyLength = 2000

    var noteId: String
    var kind: Bonfire_V1_LedgerNoteKind
    var title: String
    var body: String
    var baseRev: UInt64
    /// Latest server copy loaded after a `conflict` error (nil if no conflict or deleted).
    var conflictRemote: LedgerNote? = nil
    /// True when a `conflict` reload revealed the note was deleted elsewhere.
    var conflictDeleted = false
    var error: String? = nil

    var isCreating: Bool { noteId.isEmpty }

    static func create(kind: Bonfire_V1_LedgerNoteKind = .decision) -> NoteEditorState {
        NoteEditorState(noteId: "", kind: kind, title: "", body: "", baseRev: 0)
    }

    static func edit(_ note: LedgerNote) -> NoteEditorState {
        NoteEditorState(noteId: note.id, kind: note.kind == .unspecified ? .decision : note.kind,
                        title: note.title, body: note.body, baseRev: note.rev)
    }

    func validate() -> String? {
        let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if t.isEmpty { return "标题不能为空" }
        if t.count > Self.maxTitleLength { return "标题最多 \(Self.maxTitleLength) 字" }
        if body.count > Self.maxBodyLength { return "正文最多 \(Self.maxBodyLength) 字" }
        return nil
    }

    /// Builds the `LedgerNote` payload for `SaveLedgerNote` (client saves always set `reviewed = true`).
    func buildNote(projectId: String) -> LedgerNote {
        .with {
            $0.id = noteId
            $0.projectID = projectId
            $0.kind = kind == .unspecified ? .decision : kind
            $0.title = title.trimmingCharacters(in: .whitespacesAndNewlines)
            $0.body = body.trimmingCharacters(in: .whitespacesAndNewlines)
            $0.reviewed = true
            $0.rev = noteId.isEmpty ? 0 : baseRev
        }
    }

    /// Handles a `conflict` error after refetching `LedgerNotes` (ui-guidelines 5.12):
    /// preserves the user's draft, updates `baseRev` to latest, and records remote state.
    mutating func applyConflict(latestNotes: [LedgerNote]) {
        error = nil
        if let remote = latestNotes.first(where: { $0.id == noteId && !$0.deleted }) {
            baseRev = remote.rev
            conflictRemote = remote
            conflictDeleted = false
        } else {
            conflictRemote = nil
            conflictDeleted = true
        }
    }

    /// Converts a deleted-on-server draft into a brand-new note so the user keeps their edits.
    mutating func prepareSaveAsNew() {
        noteId = ""
        baseRev = 0
        conflictRemote = nil
        conflictDeleted = false
        error = nil
    }
}

// MARK: - LedgerModel (live subscription + paging + mutations)

/// Follows `ledger/<project_id>` while a project page is open (docs/layout.md §12.7).
@Observable
final class LedgerModel {
    private(set) var state: LedgerState
    private(set) var loadingEntries = false
    private(set) var loadingEarlier = false
    private(set) var loadingNotes = false
    private(set) var entriesError: String?
    private(set) var notesError: String?
    private(set) var lastSyncedAt: Date?
    /// Shown once when `LedgerUpdate.merged_into` switches the page to the target project.
    var mergedNotice: String?
    /// While the user holds/scrolls the log list, live entries buffer (ui-guidelines 7.10).
    var holdingLive = false {
        didSet {
            if !holdingLive { state.flushBuffered() }
        }
    }

    var projectId: String { state.projectId }
    var entries: [LedgerEntry] { state.entries }
    var notes: [LedgerNote] { state.notes }
    var moreBefore: Bool { state.moreBefore }
    var unreviewedNoteCount: Int { state.unreviewedNoteCount }

    @ObservationIgnored let hub: Hub
    @ObservationIgnored var onMerged: ((String) -> Void)?
    @ObservationIgnored private var subscribedTopic: String?
    private static let pageLimit: UInt32 = 20

    /// Keeps `LedgerModel` following its project while the page lives (mirrors `SessionModel.Following`).
    final class Following {
        private let task: Task<Void, Never>

        init(_ model: LedgerModel) {
            task = Task { await model.run() }
        }

        deinit { task.cancel() }
    }

    init(hub: Hub, projectId: String) {
        self.hub = hub
        self.state = LedgerState(projectId: projectId)
    }

    /// Starts subscribing and listening until cancelled (called by `Following`).
    func run() async {
        #if DEBUG
        if hub.demo {
            loadDemo()
            return
        }
        #endif
        let events = hub.link.events()
        let statuses = hub.link.statuses()
        let statusTask = Task { [weak self] in
            var wasOnline = false
            for await st in statuses {
                guard let self, !Task.isCancelled else { return }
                if st.isOnline {
                    if !wasOnline {
                        await self.subscribeAndLoad(reset: false)
                    }
                    wasOnline = true
                } else {
                    wasOnline = false
                }
            }
        }
        let eventTask = Task { [weak self] in
            for await env in events {
                guard let self, !Task.isCancelled else { return }
                guard case .ledgerUpdate(let u) = env.body, u.projectID == self.projectId else { continue }
                await self.handleUpdate(u)
            }
        }
        await withTaskCancellationHandler {
            await statusTask.value
            eventTask.cancel()
        } onCancel: {
            statusTask.cancel()
            eventTask.cancel()
            Task { @MainActor [weak self] in self?.unsubscribeCurrent() }
        }
    }

    private func subscribeAndLoad(reset: Bool) async {
        let pid = projectId
        let topic = "ledger/\(pid)"
        if subscribedTopic != topic {
            unsubscribeCurrent()
            subscribedTopic = topic
        }
        if reset {
            state = LedgerState(projectId: pid)
        }
        // Subscribe BEFORE initial fetch so no update between fetch and subscribe is missed (docs/protocol.md §4).
        do {
            _ = try await hub.link.call(.with { $0.subscribe = .with { $0.topic = topic } })
        } catch {
            // Still try fetching or surface error in fetch calls below.
        }
        await withTaskGroup(of: Void.self) { group in
            group.addTask { await self.fetchFirstPage() }
            group.addTask { await self.fetchNotes() }
        }
    }

    private func unsubscribeCurrent() {
        guard let topic = subscribedTopic else { return }
        subscribedTopic = nil
        #if DEBUG
        if hub.demo { return }
        #endif
        hub.link.send(.with { $0.unsubscribe = .with { $0.topic = topic } })
    }

    private func handleUpdate(_ u: Bonfire_V1_LedgerUpdate) async {
        let effect = state.applyUpdate(u, holdingLive: holdingLive)
        switch effect {
        case .none:
            lastSyncedAt = .now
        case .refetch:
            await withTaskGroup(of: Void.self) { group in
                group.addTask { await self.fetchFirstPage() }
                group.addTask { await self.fetchNotes() }
            }
        case .mergedInto(let targetId):
            let targetName = hub.fleet.projects[targetId]?.name ?? targetId
            mergedNotice = "已合并到 \(targetName)"
            await switchProject(to: targetId)
            onMerged?(targetId)
        }
    }

    /// Switches to another project id (e.g. after `merged_into`).
    func switchProject(to targetId: String) async {
        guard !targetId.isEmpty, targetId != projectId else { return }
        unsubscribeCurrent()
        state = LedgerState(projectId: targetId)
        #if DEBUG
        if hub.demo {
            loadDemo()
            return
        }
        #endif
        await subscribeAndLoad(reset: false)
    }

    func fetchFirstPage() async {
        #if DEBUG
        if hub.demo {
            loadDemo()
            return
        }
        #endif
        let pid = projectId
        loadingEntries = true
        entriesError = nil
        defer { loadingEntries = false }
        do {
            let reply = try await hub.link.call(.with {
                $0.ledgerPage = .with { $0.projectID = pid; $0.limit = Self.pageLimit }
            })
            guard pid == projectId else { return }
            if case .ledgerPageReply(let page) = reply.body {
                state.applyInitialPage(page)
                lastSyncedAt = .now
            }
        } catch {
            guard pid == projectId else { return }
            entriesError = ledgerErrorText(error, fallback: "加载流水失败，再试一次")
        }
    }

    func loadEarlier() async {
        guard !loadingEarlier, moreBefore, let before = state.oldestEntryId else { return }
        #if DEBUG
        if hub.demo {
            loadingEarlier = true
            try? await Task.sleep(for: .milliseconds(250))
            let page = hub.demoLedger.page(projectId: projectId, beforeId: before, limit: Int(Self.pageLimit))
            state.appendEarlierPage(page)
            loadingEarlier = false
            return
        }
        #endif
        let pid = projectId
        loadingEarlier = true
        defer { loadingEarlier = false }
        do {
            let reply = try await hub.link.call(.with {
                $0.ledgerPage = .with { $0.projectID = pid; $0.beforeID = before; $0.limit = Self.pageLimit }
            })
            guard pid == projectId else { return }
            if case .ledgerPageReply(let page) = reply.body {
                state.appendEarlierPage(page)
                lastSyncedAt = .now
            }
        } catch {
            guard pid == projectId else { return }
            entriesError = ledgerErrorText(error, fallback: "加载更早的流水失败")
        }
    }

    func fetchNotes() async {
        #if DEBUG
        if hub.demo {
            loadDemo()
            return
        }
        #endif
        let pid = projectId
        loadingNotes = true
        notesError = nil
        defer { loadingNotes = false }
        do {
            let reply = try await hub.link.call(.with {
                $0.ledgerNotes = .with { $0.projectID = pid }
            })
            guard pid == projectId else { return }
            if case .ledgerNotesReply(let list) = reply.body {
                state.applyNotes(list.notes)
                lastSyncedAt = .now
            }
        } catch {
            guard pid == projectId else { return }
            notesError = ledgerErrorText(error, fallback: "加载沉淀失败，再试一次")
        }
    }

    /// Adds a manual `user` entry to the log. Returns nil on success, or an error line.
    func addEntry(_ rawText: String) async -> String? {
        let text = rawText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return "写点什么再发" }
        guard text.count <= 500 else { return "最多 500 字" }
        #if DEBUG
        if hub.demo {
            let entry = hub.demoLedger.addEntry(projectId: projectId, text: text)
            state.upsertEntry(entry)
            lastSyncedAt = .now
            return nil
        }
        #endif
        guard hub.status.isOnline else { return "没连上 Firelink，现在不能记录" }
        do {
            let reply = try await hub.link.call(.with {
                $0.addLedgerEntry = .with { $0.projectID = projectId; $0.text = text }
            })
            if case .ledgerEntry(let entry) = reply.body {
                state.upsertEntry(entry)
                lastSyncedAt = .now
            }
            return nil
        } catch {
            return ledgerErrorText(error, fallback: "没记上，再试一次")
        }
    }

    /// One-tap confirm of an unreviewed note (`SaveLedgerNote` with `reviewed: true`).
    func confirmNote(_ note: LedgerNote) async -> (note: LedgerNote?, conflict: Bool, error: String?) {
        var updated = note
        updated.reviewed = true
        return await saveNote(updated)
    }

    /// Creates or updates a note (`SaveLedgerNote`).
    func saveNote(_ note: LedgerNote) async -> (note: LedgerNote?, conflict: Bool, error: String?) {
        #if DEBUG
        if hub.demo {
            let res = hub.demoLedger.saveNote(projectId: projectId, note: note)
            if let saved = res.note {
                state.upsertNote(saved)
                lastSyncedAt = .now
            }
            return res
        }
        #endif
        guard hub.status.isOnline else { return (nil, false, "没连上 Firelink，现在不能保存") }
        do {
            let reply = try await hub.link.call(.with {
                $0.saveLedgerNote = .with { $0.projectID = projectId; $0.note = note }
            })
            if case .ledgerNote(let saved) = reply.body {
                state.upsertNote(saved)
                lastSyncedAt = .now
                return (saved, false, nil)
            }
            return (nil, false, nil)
        } catch let e as HubError where e.code == "conflict" {
            await fetchNotes()
            return (nil, true, nil)
        } catch {
            return (nil, false, ledgerErrorText(error, fallback: "没保存上，再试一次"))
        }
    }

    /// Deletes a note (`SaveLedgerNote` with `deleted: true`).
    func deleteNote(_ note: LedgerNote) async -> (conflict: Bool, error: String?) {
        var deleted = note
        deleted.deleted = true
        let res = await saveNote(deleted)
        return (res.conflict, res.error)
    }

    #if DEBUG
    private func loadDemo() {
        let page = hub.demoLedger.page(projectId: projectId, beforeId: "", limit: Int(Self.pageLimit))
        state.applyInitialPage(page)
        state.applyNotes(hub.demoLedger.notes(projectId: projectId))
        lastSyncedAt = .now
    }
    #endif
}

func ledgerErrorText(_ error: Error, fallback: String) -> String {
    guard let e = error as? HubError else { return plainReason(error) ?? fallback }
    switch e.code {
    case "disconnected": return "没连上 Firelink"
    case "forbidden": return "这台设备没有操作权限"
    case "conflict": return "刚被别处改过，请刷新后再试"
    case "not_found": return "内容不在了"
    case "invalid": return e.message.isEmpty ? "填写的内容不符合要求" : e.message
    case "limit_exceeded": return e.message.isEmpty ? "已达到上限" : e.message
    default: return plainReason(e) ?? (e.message.isEmpty ? fallback : e.message)
    }
}

#if DEBUG
/// In-memory ledger store for demo builds (`BONFIRE_DEMO=1`).
final class DemoLedgerStore {
    var entriesByProject: [String: [LedgerEntry]] = [:]
    var notesByProject: [String: [LedgerNote]] = [:]
    private var nextSeq = 100

    init() {
        seed()
    }

    func page(projectId: String, beforeId: String, limit: Int) -> Bonfire_V1_LedgerPageReply {
        let all = entriesByProject[projectId] ?? []
        let startIndex: Int
        if beforeId.isEmpty {
            startIndex = 0
        } else if let idx = all.firstIndex(where: { $0.id == beforeId }) {
            startIndex = idx + 1
        } else {
            startIndex = all.count
        }
        let slice = Array(all.dropFirst(startIndex).prefix(limit))
        let more = startIndex + slice.count < all.count
        return .with {
            $0.entries = slice
            $0.moreBefore = more
        }
    }

    func notes(projectId: String) -> [LedgerNote] {
        (notesByProject[projectId] ?? []).filter { !$0.deleted }
    }

    func addEntry(projectId: String, text: String) -> LedgerEntry {
        nextSeq += 1
        let e = LedgerEntry.with {
            $0.id = "e-\(nextSeq)"
            $0.projectID = projectId
            $0.atMs = nowMs()
            $0.source = .user
            $0.text = text
        }
        entriesByProject[projectId, default: []].insert(e, at: 0)
        return e
    }

    func saveNote(projectId: String, note: LedgerNote) -> (note: LedgerNote?, conflict: Bool, error: String?) {
        var list = notesByProject[projectId] ?? []
        if note.id.isEmpty {
            nextSeq += 1
            var created = note
            created.id = "n-\(nextSeq)"
            created.projectID = projectId
            created.rev = 1
            created.updatedAtMs = nowMs()
            created.reviewed = true
            list.append(created)
            notesByProject[projectId] = list
            return (created, false, nil)
        }
        guard let i = list.firstIndex(where: { $0.id == note.id }) else {
            return (nil, true, nil)
        }
        if list[i].rev != note.rev {
            return (nil, true, nil)
        }
        var saved = note
        saved.projectID = projectId
        saved.rev = list[i].rev + 1
        saved.updatedAtMs = nowMs()
        if saved.deleted {
            list.remove(at: i)
        } else {
            list[i] = saved
        }
        notesByProject[projectId] = list
        return (saved, false, nil)
    }

    func merge(sourceId: String, into targetId: String) {
        let srcEntries = entriesByProject.removeValue(forKey: sourceId) ?? []
        entriesByProject[targetId] = ((entriesByProject[targetId] ?? []) + srcEntries).sorted { $0.atMs > $1.atMs }
        let srcNotes = notesByProject.removeValue(forKey: sourceId) ?? []
        notesByProject[targetId] = (notesByProject[targetId] ?? []) + srcNotes
    }

    private func seed(now: Int64 = nowMs()) {
        let min: Int64 = 60_000
        let hour: Int64 = 60 * min

        // bonfire ledger entries (25 entries to exercise `more_before` paging)
        var bonfireEntries: [LedgerEntry] = [
            .with {
                $0.id = "e-bf-25"; $0.projectID = "proj-bonfire"; $0.atMs = now - 6 * min; $0.source = .task
                $0.text = "布局 H 手机与 iPad 端项目页接通四段切换与实时账本订阅"
                $0.ref = "task-bf-1"
            },
            .with {
                $0.id = "e-bf-24"; $0.projectID = "proj-bonfire"; $0.atMs = now - 18 * min; $0.source = .session
                $0.text = "bonfire 团队页 Leader 完成队伍卡片与成员状态汇总，正在运行 hub 单测"
                $0.ref = "my-mac/native/claude:lt"
            },
            .with {
                $0.id = "e-bf-23"; $0.projectID = "proj-bonfire"; $0.atMs = now - 42 * min; $0.source = .git
                $0.text = "hub: add ledger subscribe and optimistic rev checks for SaveLedgerNote"
                $0.ref = "a8c4e12f9b301d77"
            },
            .with {
                $0.id = "e-bf-22"; $0.projectID = "proj-bonfire"; $0.atMs = now - 95 * min; $0.source = .user
                $0.text = "记住：未确认沉淀和未看证据一律用中性标签，不能借红点，红点只用于待处理事项"
            },
            .with {
                $0.id = "e-bf-21"; $0.projectID = "proj-bonfire"; $0.atMs = now - 3 * hour; $0.source = .session
                $0.text = "herdr 页签布局 Leader 补齐右侧两列 split 的键盘焦点切换"
                $0.ref = "my-mac/native/claude:lh"
            },
            .with {
                $0.id = "e-bf-20"; $0.projectID = "proj-bonfire"; $0.atMs = now - 26 * hour; $0.source = .git
                $0.text = "docs: specify ledger L3 project page and Fire Keeper UI"
                $0.ref = "2abc3bf9014e"
            },
        ]
        for i in stride(from: 19, through: 1, by: -1) {
            bonfireEntries.append(.with {
                $0.id = String(format: "e-bf-%02d", i)
                $0.projectID = "proj-bonfire"
                $0.atMs = now - Int64(28 + (20 - i) * 3) * hour
                $0.source = i % 2 == 0 ? .git : .session
                $0.text = i % 2 == 0 ? "chore: tidy ledger migration #\(i)" : "回顾并整理第 \(i) 轮会话改动"
                $0.ref = i % 2 == 0 ? String(format: "7d%06x", i * 4099) : ""
            })
        }
        entriesByProject["proj-bonfire"] = bonfireEntries

        notesByProject["proj-bonfire"] = [
            .with {
                $0.id = "n-bf-1"; $0.projectID = "proj-bonfire"; $0.kind = .decision
                $0.title = "红点只给「待处理」"
                $0.body = "待确认沉淀用中性标签「待确认」，未看证据用中性标签「未看」，避免与需要马上回应的权限或提问混淆。"
                $0.reviewed = false; $0.updatedAtMs = now - 14 * min; $0.rev = 2
            },
            .with {
                $0.id = "n-bf-2"; $0.projectID = "proj-bonfire"; $0.kind = .decision
                $0.title = "项目按 project_id 规范分组"
                $0.body = "hub 报了 ledger 能力后，客户端不再按 workspace_name 或目录名猜项目；无 project_id 的会话归入「其他会话」。"
                $0.reviewed = true; $0.updatedAtMs = now - 5 * hour; $0.rev = 3
            },
            .with {
                $0.id = "n-bf-3"; $0.projectID = "proj-bonfire"; $0.kind = .convention
                $0.title = "账本先订后拉，防漏推"
                $0.body = "打开项目页时先 Subscribe(\"ledger/<id>\")，再发 LedgerPage 与 LedgerNotes；断线重连后重新订阅并重拉首屏。"
                $0.reviewed = true; $0.updatedAtMs = now - 19 * hour; $0.rev = 1
            },
            .with {
                $0.id = "n-bf-4"; $0.projectID = "proj-bonfire"; $0.kind = .open
                $0.title = "任务证据是否补客户端「标为已看」"
                $0.body = "L1 目前仅由 Leader 维护 TaskEvidence.reviewed，L3 先只读展示，待实际使用后再决定是否补客户端 RPC。"
                $0.reviewed = false; $0.updatedAtMs = now - 35 * min; $0.rev = 1
            },
            .with {
                $0.id = "n-bf-5"; $0.projectID = "proj-bonfire"; $0.kind = .pitfall
                $0.title = "ConfirmHandoff 对 FAILED 幂等不补发"
                $0.body = "FAILED 状态的转交卡不要放重试按钮，提示错误并给「去 Keeper 看看」，重发请 Fire Keeper 重新起草。"
                $0.reviewed = true; $0.updatedAtMs = now - 28 * hour; $0.rev = 4
            },
        ]

        // quiz-plugin ledger
        entriesByProject["proj-quiz"] = [
            .with {
                $0.id = "e-qz-2"; $0.projectID = "proj-quiz"; $0.atMs = now - 25 * min; $0.source = .task
                $0.text = "#22 日股题型卡在港股范围确认，已向你提问"
                $0.ref = "task-qz-1"
            },
            .with {
                $0.id = "e-qz-1"; $0.projectID = "proj-quiz"; $0.atMs = now - 70 * min; $0.source = .git
                $0.text = "parser/jp: add TSE ticker normalizer and unit tests"
                $0.ref = "91e4f02b"
            },
        ]
        notesByProject["proj-quiz"] = [
            .with {
                $0.id = "n-qz-1"; $0.projectID = "proj-quiz"; $0.kind = .convention
                $0.title = "题库去重优先保留带解析版本"
                $0.body = "导入重复题干时，保留解析更完整、最近修订时间更新的一条。"
                $0.reviewed = true; $0.updatedAtMs = now - 4 * hour; $0.rev = 1
            },
        ]

        // gateway ledger
        entriesByProject["proj-gw"] = [
            .with {
                $0.id = "e-gw-1"; $0.projectID = "proj-gw"; $0.atMs = now - 10 * min; $0.source = .task
                $0.text = "新证书已签发并放好，等待重启 nginx 与清理旧目录确认"
                $0.ref = "task-gw-1"
            },
        ]
        notesByProject["proj-gw"] = [
            .with {
                $0.id = "n-gw-1"; $0.projectID = "proj-gw"; $0.kind = .pitfall
                $0.title = "删除旧证书目录前先核对新链"
                $0.body = "openssl x509 -noout -dates 与 nginx -t 都通过后再清理 certs.old。"
                $0.reviewed = false; $0.updatedAtMs = now - 12 * min; $0.rev = 1
            },
        ]
    }
}
#endif
