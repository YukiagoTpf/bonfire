import Foundation

/// Pure presentation model for the session top bar subtitle (docs/design-system.md 4.2, 7.2):
/// renders one compact line `「acme-api · Leader」` plus a compact state indicator when the
/// session is non-idle or its machine/hub is offline.
struct SessionHeaderSubtitle: Equatable {
    /// Shortens first when horizontal space is tight (V2: never truncate role or state).
    let projectPart: String
    /// Role badge text (e.g. "Leader", "Worker", "Keeper", "独行"), never truncated.
    let rolePart: String?
    let stateMark: HStateMarkKind
    let stateText: String?

    var contextLine: String {
        [projectPart, rolePart ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    var spoken: String {
        [contextLine, stateText].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: "，")
    }

    static func build(
        session: SessionSummary?,
        fleet: Fleet,
        projectName: String,
        pendingCards: Int,
        hubOffline: Bool = false
    ) -> SessionHeaderSubtitle {
        guard let s = session else {
            return SessionHeaderSubtitle(projectPart: "", rolePart: nil, stateMark: .idle, stateText: nil)
        }

        let projectPart: String
        let rolePart: String?
        if s.isFireKeeper {
            projectPart = "统筹所有电脑上的 Keeper"
            rolePart = nil
        } else {
            let roleWord = Self.roleLabel(s.role)
            let trimmedProject = projectName.trimmed
            if !trimmedProject.isEmpty {
                projectPart = trimmedProject
                rolePart = roleWord.isEmpty ? nil : roleWord
            } else if !roleWord.isEmpty {
                let machine = fleet.machines[s.ref.machineID]?.name.trimmed ?? ""
                projectPart = machine
                rolePart = roleWord
            } else {
                let machine = fleet.machines[s.ref.machineID]?.name.trimmed ?? ""
                projectPart = machine.isEmpty ? agentLabel(s.agent) : machine
                rolePart = nil
            }
        }

        let machineOffline = hubOffline || (fleet.machines[s.ref.machineID].map { !$0.online } ?? false)
        let (mark, word): (HStateMarkKind, String?) = {
            if machineOffline {
                return (.offline, "离线")
            }
            if s.hostStatus == .notRunning || s.state == .offline {
                return (.ended, "已结束")
            }
            if s.hasUserFacingTrouble {
                return (.error, "出错")
            }
            let waiting = (s.attention == .waitingOnYou && s.state != .working)
                || s.state == .needsYou
                || pendingCards > 0
                || s.pendingInteractions > 0
            if waiting {
                return (.asks, "要你回答")
            }
            if s.state == .working {
                return (.working, "工作中")
            }
            if s.team.failed > 0 {
                return (.error, "出错")
            }
            if s.state == .unread || s.attention == .new {
                return (.unseen, "新进展")
            }
            return (.idle, nil)
        }()

        return SessionHeaderSubtitle(
            projectPart: projectPart,
            rolePart: rolePart,
            stateMark: mark,
            stateText: word
        )
    }

    static func roleLabel(_ role: SessionRole) -> String {
        switch role {
        case .keeper: "Keeper"
        case .leader: "Leader"
        case .worker: "Worker"
        case .fireKeeper: HNames.fireKeeper
        default: "独行"
        }
    }
}

/// Pure rules for Worker read-only & protocol `TakeOver` state (docs/design-system.md 7.2).
/// State is driven strictly from `SessionSummary.takenOver` (never local optimistic overrides);
/// after takeover, the session shows the normal editable view with its composer.
enum WorkerTakeOverRules {
    static let confirmTitle = "接管这个 Worker？"
    static let confirmButton = "接管"
    static let confirmMessage = "接管后，这个 Worker 的提问和消息会直接交给你，不再由 Leader 代管。"

    static func isReadOnly(_ session: SessionSummary?) -> Bool {
        SessionInspectorRules.isReadOnlyWorker(session)
    }

    static func showsComposer(_ session: SessionSummary?) -> Bool {
        !isReadOnly(session)
    }

    static func canOfferTakeOver(
        session: SessionSummary?,
        canSteer: Bool,
        canWrite: Bool
    ) -> Bool {
        guard let s = session, s.role == .worker, !s.takenOver else { return false }
        return canSteer && canWrite && s.hostStatus != .notRunning
    }

    static func statusText(session: SessionSummary, leaderTitle: String?) -> String {
        let host = (leaderTitle?.trimmed).flatMap { $0.isEmpty ? nil : $0 } ?? "Leader"
        return session.takenOver ? "\(host) 的 Worker · 已接管" : "\(host) 的 Worker · 只读"
    }
}

/// One recent team activity row inside the Worker sheet (`团队与动态`, docs/design-system.md 6, 7.2).
struct TeamActivityEntry: Identifiable, Equatable {
    enum Tone: Equatable {
        case neutral, working, needs, error
    }

    let id: String
    let actor: String
    let action: String
    let target: String?
    let isMono: Bool
    let suffix: String?
    let tone: Tone
    let timestampMs: Int64
    let timeLabel: String
}

/// Builds newest-first activity items for a parent session and its children (mirroring S7 `teamActivity.ts`).
enum TeamActivityBuilder {
    static func build(
        parent: HubSession,
        children: [SessionChildItem],
        fleet: Fleet,
        parentTurns: [Turn] = [],
        parentItems: [UInt64: Item] = [:],
        now: Int64 = nowMs(),
        limit: Int = 10
    ) -> [TeamActivityEntry] {
        var entries: [TeamActivityEntry] = []

        // 1. Recent tool calls from the parent's loaded turns (up to 3).
        var addedParent = 0
        for turn in parentTurns.reversed() where addedParent < 3 {
            let process = TurnProcess(turn: turn, items: parentItems, cwd: parent.session.cwd)
            for block in process.blocks.reversed() where addedParent < 3 {
                if case .tools(let calls) = block.content {
                    for call in calls.reversed() where addedParent < 3 {
                        let at = call.endedAtMs ?? call.startedAtMs ?? (turn.endedAtMs > 0 ? turn.endedAtMs : turn.startedAtMs)
                        let tone: TeamActivityEntry.Tone = call.failed ? .error : call.running ? .working : .neutral
                        let target = call.subject(relativeTo: parent.session.cwd).trimmed
                        let suffix = call.failed ? "· 失败" : call.running ? "· 在跑" : nil
                        entries.append(
                            TeamActivityEntry(
                                id: "\(parent.id):\(call.id)",
                                actor: parent.role == .leader ? "Leader" : parent.goal,
                                action: pastActionVerb(call.kind),
                                target: target.isEmpty ? nil : target,
                                isMono: !target.isEmpty,
                                suffix: suffix,
                                tone: tone,
                                timestampMs: at,
                                timeLabel: formatTime(at: at, now: now)
                            )
                        )
                        addedParent += 1
                    }
                }
            }
        }

        // 2. Pending interactions & live summaries from each child (Workers / Leaders).
        for child in children {
            let s = child.session.session
            let actor = child.title
            let pendingCards = fleet.pending.filter { $0.session.key == s.ref.key }
            if let card = pendingCards.first {
                let at = card.createdAtMs > 0 ? card.createdAtMs : s.updatedAtMs
                let isPerm: Bool
                let target: String?
                switch card.content {
                case .permission(let p):
                    isPerm = true
                    target = permissionSubject(p).trimmed.nonEmpty
                case .question(let q):
                    isPerm = false
                    target = q.questions.first?.question.trimmed.nonEmpty
                case .plan:
                    isPerm = false
                    target = "等待批准计划"
                default:
                    isPerm = false
                    target = cardText(card).trimmed.nonEmpty
                }
                entries.append(
                    TeamActivityEntry(
                        id: "\(child.id):\(card.id)",
                        actor: actor,
                        action: isPerm ? "请求批准" : "发来提问",
                        target: target,
                        isMono: isPerm && target != nil,
                        suffix: nil,
                        tone: .needs,
                        timestampMs: at,
                        timeLabel: formatTime(at: at, now: now)
                    )
                )
                continue
            }

            let tone: TeamActivityEntry.Tone = switch child.markState {
            case .error: .error
            case .asks: .needs
            case .working: .working
            default: .neutral
            }
            let action: String = switch child.markState {
            case .asks: "等你决定"
            case .error: "遇到出错"
            case .working: "正在处理"
            case .ended: "已完成"
            default: "最近进展"
            }
            let summary = [
                child.subtitle.trimmed,
                s.brief.ask.trimmed,
                s.brief.now.trimmed,
                s.brief.outcome.trimmed,
                s.activity.trimmed,
            ].first { !$0.isEmpty }
            if let summary {
                let at = s.updatedAtMs > 0 ? s.updatedAtMs : s.turnStartedAtMs
                entries.append(
                    TeamActivityEntry(
                        id: "\(child.id):summary",
                        actor: actor,
                        action: action,
                        target: summary,
                        isMono: false,
                        suffix: nil,
                        tone: tone,
                        timestampMs: at,
                        timeLabel: formatTime(at: at, now: now)
                    )
                )
            }
        }

        // 3. Parent fallback summary when no parent tool calls were loaded.
        if addedParent == 0 {
            let s = parent.session
            let summary = [s.brief.ask.trimmed, s.brief.now.trimmed, s.brief.outcome.trimmed, s.activity.trimmed].first { !$0.isEmpty }
            if let summary {
                let at = s.updatedAtMs > 0 ? s.updatedAtMs : s.turnStartedAtMs
                let tone: TeamActivityEntry.Tone = s.hasUserFacingTrouble ? .error : s.state == .working ? .working : s.attention == .waitingOnYou ? .needs : .neutral
                entries.append(
                    TeamActivityEntry(
                        id: "\(parent.id):summary",
                        actor: parent.role == .leader ? "Leader" : parent.goal,
                        action: tone == .needs ? "等你决定" : tone == .error ? "遇到出错" : tone == .working ? "正在处理" : "最近进展",
                        target: summary,
                        isMono: false,
                        suffix: nil,
                        tone: tone,
                        timestampMs: at,
                        timeLabel: formatTime(at: at, now: now)
                    )
                )
            }
        }

        entries.sort { lhs, rhs in
            if lhs.timestampMs != rhs.timestampMs { return lhs.timestampMs > rhs.timestampMs }
            return lhs.id < rhs.id
        }
        return Array(entries.prefix(limit))
    }

    private static func pastActionVerb(_ kind: ToolKind) -> String {
        switch kind {
        case .read: "看了"
        case .edit: "改了"
        case .run: "跑了"
        case .search: "搜了"
        case .web: "查了"
        case .agent: "派了"
        case .tasks: "更新了"
        default: "调用了"
        }
    }

    private static func formatTime(at: Int64, now: Int64) -> String {
        guard at > 0 else { return "" }
        let delta = max(0, now - at)
        if delta < 60_000 { return "刚刚" }
        if delta < 3_600_000 {
            return "\(delta / 60_000)m"
        }
        return clock(at)
    }
}
