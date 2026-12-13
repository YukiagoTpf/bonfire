import Foundation
import Observation

// Task / Leader / Worker finishing with confirmation and a 5 s client-side undo
// window (docs/layout.md 13.8, 14.5; docs/protocol.md 5.12).
//
// The Finish request is held on the client for 5 s (also after confirmation).
// Undoing cancels before anything is sent; moving to background or unloading
// flushes pending requests immediately.

/// A target that can be finished via `Bonfire_V1_Finish`.
enum FinishTarget: Equatable, Hashable {
    case task(hubId: String, taskId: String, title: String, memberKeys: [String])
    case session(hubId: String, sessionKey: String, title: String, memberKeys: [String])

    var hubId: String {
        switch self {
        case .task(let hubId, _, _, _), .session(let hubId, _, _, _): hubId
        }
    }

    var title: String {
        switch self {
        case .task(_, _, let title, _), .session(_, _, let title, _): title
        }
    }

    var memberKeys: [String] {
        switch self {
        case .task(_, _, _, let keys), .session(_, _, _, let keys): keys
        }
    }

    var uniqueKey: String {
        switch self {
        case .task(let hubId, let taskId, _, _): "task|\(hubId)|\(taskId)"
        case .session(let hubId, let key, _, _): "session|\(hubId)|\(key)"
        }
    }

    func makeRequest(confirm: Bool, requestId: String = UUID().uuidString) -> Bonfire_V1_Finish {
        switch self {
        case .task(_, let taskId, _, _):
            if taskId.hasPrefix("session:") {
                let sessionKey = String(taskId.dropFirst("session:".count))
                return .with {
                    $0.session = SessionRef(key: sessionKey)
                    $0.confirm = confirm
                    $0.requestID = requestId
                }
            }
            return .with {
                $0.taskID = taskId
                $0.confirm = confirm
                $0.requestID = requestId
            }
        case .session(_, let key, _, _):
            return .with {
                $0.session = SessionRef(key: key)
                $0.confirm = confirm
                $0.requestID = requestId
            }
        }
    }
}

/// One unfinished member listed in the finish confirmation sheet (docs/layout.md 13.8).
struct BusyFinishMember: Identifiable, Equatable {
    let key: String
    let title: String
    let stateWord: String
    let mark: HStateMarkKind

    var id: String { key }
}

/// Confirmation state presented when unfinished members would be interrupted by finishing.
struct FinishConfirmPrompt: Identifiable, Equatable {
    let id = UUID()
    let target: FinishTarget
    let busy: [BusyFinishMember]

    var headline: String { "\(busy.count) 个还没做完" }
    var message: String { "完成会先中断它们，之后能恢复。" }
}

/// Active 5 s undo banner state (docs/layout.md 13.8, 14.5).
struct PendingFinishUndo: Identifiable, Equatable {
    let id: UUID
    let target: FinishTarget
    let confirm: Bool
    let requestId: String

    var toastText: String { "已完成「\(target.title)」" }
}

enum TaskFinishRules {
    /// Collects all session keys belonging to a task (its Leaders + Workers) for local precheck
    /// and optimistic hiding during the 5 s undo window.
    static func taskMemberKeys(task: PhoneTaskItem) -> [String] {
        task.leaderSessionIds + (task.workerSessionIds ?? [])
    }

    /// Collects a session and its direct Workers for finishing a Leader or Worker.
    static func sessionMemberKeys(sessionKey: String, in fleet: Fleet) -> [String] {
        var keys = [sessionKey]
        let workers = fleet.sessions.values
            .filter { $0.role == .worker && $0.parent.key == sessionKey && $0.hostStatus != .paneUnverified }
            .map(\.ref.key)
            .sorted()
        keys.append(contentsOf: workers)
        return keys
    }

    /// Inspects `fleet` locally to find members that are still busy or waiting (matching hub
    /// Finish preflight criteria: working, waiting on user, pending cards, queued input, draft,
    /// headless move in flight, or waiting for workers).
    static func busyMembers(for memberKeys: [String], in fleet: Fleet, now: Int64 = nowMs()) -> [BusyFinishMember] {
        let pendingBySession = Dictionary(
            grouping: fleet.interactions.values.filter {
                $0.state == .pending && $0.content != nil && ($0.expiresAtMs <= 0 || $0.expiresAtMs > now)
            },
            by: { $0.session.key }
        )
        var out: [BusyFinishMember] = []
        var seen: Set<String> = []
        for key in memberKeys where seen.insert(key).inserted {
            guard let s = fleet.sessions[key] else { continue }
            guard s.hostStatus != .notRunning, s.hostStatus != .paneUnverified, s.finishedAtMs == 0, s.doneAtMs == 0 else {
                continue
            }
            let pending = pendingBySession[key, default: []]
            let isWorking = s.state == .working || s.attention == .running || s.hostStatus == .working
            let isWaitingCard = !pending.isEmpty || s.attention == .waitingOnYou || s.state == .needsYou
            let hasQueued = !s.queued.isEmpty
            let hasDraft = s.hasDraft && !s.draft.text.trimmed.isEmpty
            let isMoving: Bool = {
                guard s.hasHeadlessMove else { return false }
                switch s.headlessMove.phase {
                case .waiting, .handoff, .ending, .starting: return true
                default: return false
                }
            }()
            let isWaitingWorkers = s.waitingForWorkers
            guard isWorking || isWaitingCard || hasQueued || hasDraft || isMoving || isWaitingWorkers else { continue }

            let title = s.brief.goal.trimmed.nonEmpty ?? s.title.trimmed.nonEmpty ?? s.ref.sessionID
            let (word, mark): (String, HStateMarkKind) = {
                if let card = pending.first {
                    switch card.content {
                    case .plan: return ("计划待批", .asks)
                    case .permission: return ("待批准", .asks)
                    default: return ("待回答", .asks)
                    }
                }
                if isWaitingCard { return ("待回答", .asks) }
                if isWorking { return ("工作中", .working) }
                if isWaitingWorkers { return ("在等 Worker", .working) }
                if hasQueued { return ("工作中", .working) }
                return ("工作中", .working)
            }()
            out.append(BusyFinishMember(key: key, title: title, stateWord: word, mark: mark))
        }
        return out
    }

    /// Converts server-returned `FinishResult.running` refs into confirmation rows when an
    /// unconfirmed Finish hits a newly busy member after the 5 s undo window.
    static func busyMembers(from refs: [SessionRef], in fleet: Fleet) -> [BusyFinishMember] {
        var out: [BusyFinishMember] = []
        var seen: Set<String> = []
        for ref in refs {
            let key = ref.key
            guard seen.insert(key).inserted else { continue }
            if let s = fleet.sessions[key] {
                let title = s.brief.goal.trimmed.nonEmpty ?? s.title.trimmed.nonEmpty ?? ref.sessionID
                let isWaiting = s.attention == .waitingOnYou || s.state == .needsYou
                out.append(BusyFinishMember(
                    key: key,
                    title: title,
                    stateWord: isWaiting ? "待处理" : "工作中",
                    mark: isWaiting ? .asks : .working
                ))
            } else {
                out.append(BusyFinishMember(key: key, title: ref.sessionID, stateWord: "工作中", mark: .working))
            }
        }
        return out
    }
}

/// Manages Finish precheck confirmation and the 5 s client-side undo hold
/// (docs/layout.md 13.8, 14.5).
@Observable
@MainActor
final class FinishUndoController {
    typealias Sender = @MainActor (_ hubId: String, _ request: Bonfire_V1_Finish) async -> Result<[SessionRef], Error>

    var pendingConfirm: FinishConfirmPrompt?
    private(set) var activeUndo: PendingFinishUndo?
    private(set) var lastError: String?

    /// Task IDs and session keys optimistically hidden while their Finish request waits in the 5 s undo window.
    private(set) var hiddenTaskIds: Set<String> = []
    private(set) var hiddenSessionKeys: Set<String> = []

    @ObservationIgnored var undoDelay: Duration = .seconds(5)
    @ObservationIgnored private var scheduled: [UUID: (entry: PendingFinishUndo, task: Task<Void, Never>)] = [:]
    @ObservationIgnored private var sender: Sender?
    @ObservationIgnored private var fleetProvider: ((String) -> Fleet?)?

    init(
        undoDelay: Duration = .seconds(5),
        fleetProvider: ((String) -> Fleet?)? = nil,
        sender: Sender? = nil
    ) {
        self.undoDelay = undoDelay
        self.fleetProvider = fleetProvider
        self.sender = sender
    }

    func configure(hubs: Hubs) {
        fleetProvider = { [weak hubs] hubId in hubs?.hub(hubId)?.fleet }
        sender = { [weak hubs] hubId, request in
            guard let hub = hubs?.hub(hubId) else {
                return .failure(HubError(code: "not_found", message: "这个 Firelink 不在了"))
            }
            do {
                let running = try await hub.finish(request)
                return .success(running)
            } catch {
                return .failure(error)
            }
        }
    }

    func isTaskHidden(_ taskId: String) -> Bool {
        hiddenTaskIds.contains(taskId)
    }

    func isSessionHidden(_ key: String) -> Bool {
        hiddenSessionKeys.contains(key)
    }

    /// Starts a finish flow: prompts confirmation if any member is unfinished locally,
    /// otherwise enters the 5 s undo window immediately without sending yet.
    func requestFinish(_ target: FinishTarget, fleet: Fleet, now: Int64 = nowMs()) {
        lastError = nil
        let busy = TaskFinishRules.busyMembers(for: target.memberKeys, in: fleet, now: now)
        if !busy.isEmpty {
            pendingConfirm = FinishConfirmPrompt(target: target, busy: busy)
            return
        }
        schedule(target: target, confirm: false)
    }

    /// Confirms interrupting unfinished members and still holds the Finish request for the 5 s undo window.
    func confirmPending() {
        guard let prompt = pendingConfirm else { return }
        pendingConfirm = nil
        schedule(target: prompt.target, confirm: true)
    }

    func cancelConfirm() {
        pendingConfirm = nil
    }

    /// Cancels the active 5 s undo hold before anything is sent to the hub.
    func undoActive() {
        guard let current = activeUndo else { return }
        cancelScheduled(id: current.id)
    }

    /// Immediately sends all held Finish requests (called when entering background or unloading).
    func flushAll() {
        let items = Array(scheduled.values)
        guard !items.isEmpty else { return }
        for item in items {
            item.task.cancel()
            scheduled[item.entry.id] = nil
        }
        activeUndo = nil
        for item in items {
            let entry = item.entry
            Task { @MainActor [weak self] in
                await self?.dispatch(entry)
            }
        }
    }

    func clearError() {
        lastError = nil
    }

    private func schedule(target: FinishTarget, confirm: Bool) {
        // Flush any previous held finish before showing the new undo banner so nothing is lost.
        if let prev = activeUndo, prev.target.uniqueKey != target.uniqueKey {
            flushOne(id: prev.id)
        } else if let prev = activeUndo {
            cancelScheduled(id: prev.id)
        }

        let entry = PendingFinishUndo(
            id: UUID(),
            target: target,
            confirm: confirm,
            requestId: UUID().uuidString
        )
        applyHidden(target, hidden: true)
        activeUndo = entry
        let delay = undoDelay
        let job = Task { @MainActor [weak self] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled else { return }
            await self?.fireScheduled(id: entry.id)
        }
        scheduled[entry.id] = (entry, job)
    }

    private func cancelScheduled(id: UUID) {
        guard let item = scheduled.removeValue(forKey: id) else { return }
        item.task.cancel()
        if activeUndo?.id == id { activeUndo = nil }
        applyHidden(item.entry.target, hidden: false)
    }

    private func flushOne(id: UUID) {
        guard let item = scheduled.removeValue(forKey: id) else { return }
        item.task.cancel()
        if activeUndo?.id == id { activeUndo = nil }
        let entry = item.entry
        Task { @MainActor [weak self] in
            await self?.dispatch(entry)
        }
    }

    private func fireScheduled(id: UUID) async {
        guard let item = scheduled.removeValue(forKey: id) else { return }
        if activeUndo?.id == id { activeUndo = nil }
        await dispatch(item.entry)
    }

    private func dispatch(_ entry: PendingFinishUndo) async {
        guard let sender else {
            applyHidden(entry.target, hidden: false)
            return
        }
        let request = entry.target.makeRequest(confirm: entry.confirm, requestId: entry.requestId)
        let result = await sender(entry.target.hubId, request)
        switch result {
        case .success(let running):
            if !running.isEmpty && !entry.confirm {
                // A member became busy during the undo window: restore and ask confirmation.
                applyHidden(entry.target, hidden: false)
                let fleet = fleetProvider?(entry.target.hubId) ?? Fleet()
                let busy = TaskFinishRules.busyMembers(from: running, in: fleet)
                pendingConfirm = FinishConfirmPrompt(target: entry.target, busy: busy)
            } else {
                // Hub accepted; keep hidden briefly until snapshot reflects finished state,
                // then clear optimistic set once fleet updates.
                applyHidden(entry.target, hidden: false)
            }
        case .failure(let error):
            applyHidden(entry.target, hidden: false)
            lastError = failure("没完成「\(entry.target.title)」", error)
        }
    }

    private func applyHidden(_ target: FinishTarget, hidden: Bool) {
        switch target {
        case .task(_, let taskId, _, let keys):
            if hidden {
                hiddenTaskIds.insert(taskId)
                hiddenSessionKeys.formUnion(keys)
            } else {
                hiddenTaskIds.remove(taskId)
                hiddenSessionKeys.subtract(keys)
            }
        case .session(_, let sessionKey, _, let keys):
            if hidden {
                hiddenSessionKeys.insert(sessionKey)
                hiddenSessionKeys.formUnion(keys)
            } else {
                hiddenSessionKeys.remove(sessionKey)
                hiddenSessionKeys.subtract(keys)
            }
        }
    }
}
