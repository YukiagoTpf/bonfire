import Foundation
import SwiftUI
import Testing
@testable import Bonfire

private final class AgentParityFixtureBundle {}

@MainActor
struct AgentParityTests {
    private func repoRootURL() -> URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent() // BonfireTests
            .deletingLastPathComponent() // apple
            .deletingLastPathComponent() // apps
            .deletingLastPathComponent() // repo root
    }

    private func loadAgentUIFixture(resource: String, repoRelativePath: String) throws -> Data {
        let bundle = Bundle(for: AgentParityFixtureBundle.self)
        if let url = bundle.url(forResource: resource, withExtension: "json", subdirectory: "agent-ui") {
            return try Data(contentsOf: url)
        }
        return try Data(contentsOf: repoRootURL().appendingPathComponent(repoRelativePath))
    }

    private func toolKind(from wire: String) -> ToolKind {
        switch wire {
        case "run": .run
        case "read": .read
        case "search": .search
        case "web": .web
        case "edit": .edit
        case "agent": .agent
        case "tasks": .tasks
        default: .other
        }
    }

    private func decodeCalls(_ raw: [[String: Any]]) -> [ProcessCall] {
        raw.map { obj in
            ProcessCall(
                id: (obj["id"] as? String) ?? "",
                kind: toolKind(from: (obj["kind"] as? String) ?? "other"),
                summary: (obj["summary"] as? String) ?? "",
                added: (obj["added"] as? Int) ?? 0,
                removed: (obj["removed"] as? Int) ?? 0,
                failed: (obj["failed"] as? Bool) ?? false,
                startedAtMs: (obj["startedAt"] as? NSNumber)?.int64Value,
                endedAtMs: (obj["endedAt"] as? NSNumber)?.int64Value
            )
        }
    }

    @Test func rhythmHeightsAndLabelsMatchWebSpec() {
        #expect(RhythmKind.think.height(for: .sm) == 4)
        #expect(RhythmKind.read.height(for: .sm) == 8)
        #expect(RhythmKind.run.height(for: .sm) == 10)
        #expect(RhythmKind.edit.height(for: .sm) == 14)
        #expect(RhythmKind.error.height(for: .sm) == 14)

        #expect(RhythmKind.think.height(for: .lg) == 6)
        #expect(RhythmKind.read.height(for: .lg) == 10)
        #expect(RhythmKind.run.height(for: .lg) == 16)
        #expect(RhythmKind.edit.height(for: .lg) == 20)
        #expect(RhythmKind.error.height(for: .lg) == 20)

        #expect(RhythmKind.think.defaultLabel == "思考")
        #expect(RhythmKind.read.defaultLabel == "读文件")
        #expect(RhythmKind.run.defaultLabel == "跑命令")
        #expect(RhythmKind.edit.defaultLabel == "改文件")
        #expect(RhythmKind.error.defaultLabel == "失败")

        #expect(RhythmBar(id: "b1", kind: .run).displayLabel == "跑命令")
        #expect(RhythmBar(id: "b2", kind: .run, label: "go test").displayLabel == "go test")
        #expect(RhythmBar(id: "b3", kind: .edit, label: "   ").displayLabel == "改文件")
        #expect(RhythmKind.error.fillColor(live: true) == Color.ember)
        #expect(RhythmKind.error.fillColor(live: false) == Color.danger)
    }

    @Test func sharedTurnVectors() throws {
        let data = try loadAgentUIFixture(resource: "turn-vectors", repoRelativePath: "testdata/agent-ui/turn-vectors.json")
        let vectors = try #require(JSONSerialization.jsonObject(with: data) as? [[String: Any]])
        #expect(vectors.count >= 5)

        for vector in vectors {
            let name = try #require(vector["name"] as? String)
            let durationMs = (vector["durationMs"] as? NSNumber)?.int64Value ?? 0
            let rawBlocks = try #require(vector["blocks"] as? [[String: Any]])
            let expected = try #require(vector["expected"] as? NSDictionary)

            let blocks: [ProcessBlock] = rawBlocks.compactMap { b in
                let kind = (b["kind"] as? String) ?? ""
                let id = (b["id"] as? String) ?? ""
                switch kind {
                case "thinking":
                    let seconds = (b["seconds"] as? NSNumber)?.int64Value ?? 0
                    return ProcessBlock(id: id, content: .thinking(.with {
                        $0.kind = .thinking
                        $0.startedAtMs = 1000
                        $0.endedAtMs = 1000 + seconds * 1000
                    }))
                case "tools":
                    let calls = decodeCalls((b["calls"] as? [[String: Any]]) ?? [])
                    return ProcessBlock(id: id, content: .tools(calls))
                case "subagent":
                    let subName = (b["name"] as? String) ?? ""
                    let stateStr = (b["state"] as? String) ?? "done"
                    let calls = decodeCalls((b["calls"] as? [[String: Any]]) ?? [])
                    let parent = ProcessCall(
                        id: id,
                        kind: .agent,
                        summary: subName,
                        failed: stateStr == "failed",
                        running: stateStr == "running"
                    )
                    let taskUpdates: [Bonfire_V1_BackgroundTask] = subName.isEmpty ? [] : [.with { $0.agentType = subName }]
                    return ProcessBlock(id: id, content: .subagent(ProcessSubagent(call: parent, task: taskUpdates, children: calls)))
                default:
                    return nil
                }
            }

            let summary = ProcessSummary(blocks: blocks, turnDurationMs: durationMs)
            let chipsJSON: [[String: Any]] = summary.chips.map { chip in
                var obj: [String: Any] = [
                    "kind": chip.kindKey,
                    "count": chip.count,
                    "label": chip.label,
                ]
                if chip.kind == .edit {
                    obj["added"] = chip.added
                    obj["removed"] = chip.removed
                }
                return obj
            }
            let rhythmJSON: [[String: Any]] = summary.rhythm.map { bar in
                var obj: [String: Any] = [
                    "id": bar.id,
                    "kind": bar.kind.rawValue,
                ]
                if let label = bar.label {
                    obj["label"] = label
                }
                return obj
            }
            let actual: NSDictionary = [
                "header": summary.header,
                "parts": summary.parts,
                "chips": chipsJSON,
                "rhythm": rhythmJSON,
                "failed": summary.failed,
                "ms": summary.durationMs,
            ]
            #expect(actual == expected, "\(name): \(actual)")
        }
    }

    @Test func toolSummaryFallbackBuildsChipsAndRhythm() {
        let step = Step.with {
            $0.kind = .tools
            $0.startedAtMs = 1000
            $0.endedAtMs = 5000
            $0.tools = [
                .with { $0.kind = .read; $0.count = 2 },
                .with { $0.kind = .edit; $0.count = 1 },
                .with { $0.kind = .run; $0.count = 2 },
            ]
        }
        let summary = ProcessSummary(blocks: [ProcessBlock(id: "s1", content: .toolSummary([step]))])
        #expect(summary.header == "已处理 4 秒")
        #expect(summary.chips.map(\.symbol) == [.readFile, .editFile, .terminal])
        #expect(summary.chips.map(\.count) == [2, 1, 2])
        #expect(summary.rhythm.map(\.kind) == [.read, .read, .edit, .run, .run])
    }

    @Test func sessionOptionsRulesMatchWebModelAndPermissionSpec() {
        #expect(SessionOptionsRules.busyWaitNote == "这一轮做完再换")
        #expect(SessionOptionsRules.effortText(effort: "", availableEfforts: ["low", "high"]) == "默认")
        #expect(SessionOptionsRules.effortText(effort: "high", availableEfforts: ["low", "high"]) == "high")
        #expect(SessionOptionsRules.effortText(effort: "", availableEfforts: []) == "")
        #expect(SessionOptionsRules.modelPillText(model: "claude-opus-5-5", effort: "", availableEfforts: ["medium", "high"]) == "Opus 5.5 · 默认")
        #expect(SessionOptionsRules.modelPillText(model: "claude-opus-5-5", effort: "high", availableEfforts: ["high"]) == "Opus 5.5 · high")
        #expect(SessionOptionsRules.modelPillText(model: "", effort: "", availableEfforts: []) == "模型")

        #expect(SessionOptionsRules.isDangerousPermission("auto"))
        #expect(SessionOptionsRules.isDangerousPermission("bypassPermissions"))
        #expect(SessionOptionsRules.isDangerousPermission("never:danger-full-access"))
        #expect(!SessionOptionsRules.isDangerousPermission("plan"))
        #expect(!SessionOptionsRules.isDangerousPermission("default"))
        #expect(permission("claude", "auto")?.loud == true)
        #expect(permission("claude", "default")?.name == "default")
        #expect(permission("claude", "bypassPermissions")?.name == "bypass permissions")
        #expect(SessionOptionsRules.permissionModeName("on-request:workspace-write") == "on request · workspace-write")

        let caps = SessionAgentOptionsCaps(
            liveModelSwitch: true,
            liveEffortSwitch: true,
            livePermissionSwitch: true,
            permissionModes: ["default", "acceptEdits", "plan", "auto"]
        )
        #expect(SessionOptionsRules.isDefaultPermission(mode: "default", capsModes: caps.permissionModes))
        #expect(!SessionOptionsRules.isDefaultPermission(mode: "auto", capsModes: caps.permissionModes))
        #expect(!SessionOptionsRules.showsStandalonePermissionPill(mode: "default", caps: caps))
        #expect(SessionOptionsRules.showsStandalonePermissionPill(mode: "auto", caps: caps))
        #expect(SessionOptionsRules.showsStandalonePermissionPill(mode: "plan", caps: caps))

        let lockedCaps = SessionAgentOptionsCaps(
            liveModelSwitch: false,
            liveEffortSwitch: false,
            livePermissionSwitch: false,
            permissionModes: ["default", "auto"]
        )
        #expect(SessionOptionsRules.showsStandalonePermissionPill(mode: "default", caps: lockedCaps))
        #expect(SessionOptionsRules.showsBusyNote(working: true, canSwitchModel: true, showsEffortColumn: false))
        #expect(!SessionOptionsRules.showsBusyNote(working: false, canSwitchModel: true, showsEffortColumn: true))
        #expect(!SessionOptionsRules.triggerDisabled(working: true, showsEffortColumn: false, showsPermissionColumn: true))
        #expect(SessionOptionsRules.triggerDisabled(working: true, showsEffortColumn: false, showsPermissionColumn: false))

        var fleet = Fleet()
        fleet.envs["m1/rt"] = .with {
            $0.machineID = "m1"
            $0.envID = "rt"
            $0.hostKind = "runtime"
            $0.caps = ["options"]
            $0.agents = [
                .with {
                    $0.kind = "claude"
                    $0.caps = .with {
                        $0.liveModelSwitch = true
                        $0.liveEffortSwitch = true
                        $0.livePermissionSwitch = true
                        $0.permissionModes = ["default", "plan", "auto"]
                    }
                }
            ]
        }
        let session = SessionSummary.with {
            $0.ref = .with { $0.machineID = "m1"; $0.envID = "rt"; $0.sessionID = "s1" }
            $0.agent = "claude"
        }
        let resolved = SessionAgentOptionsCaps.resolve(for: session, in: fleet, envCaps: fleet.caps(session))
        #expect(resolved == SessionAgentOptionsCaps(
            liveModelSwitch: true,
            liveEffortSwitch: true,
            livePermissionSwitch: true,
            permissionModes: ["default", "plan", "auto"]
        ))

        let dangerousSession = SessionSummary.with {
            $0.ref = session.ref
            $0.agent = "claude"
            $0.permissionMode = "bypassPermissions"
        }
        #expect(SessionOptionsRules.effectivePermissionModes(for: dangerousSession, caps: resolved) == ["default", "plan", "auto", "bypassPermissions"])
        #expect(SessionOptionsRules.showsStandalonePermissionPill(mode: "bypassPermissions", caps: resolved))
        #expect(SessionOptionsRules.isDangerousPermission("bypassPermissions"))
    }

    @Test func taskListItemsAndProgressMatchWebSpec() {
        let todos: [Bonfire_V1_TodoItem] = [
            .with { $0.id = "t1"; $0.text = "确认 schema"; $0.status = .done },
            .with { $0.id = "t2"; $0.text = "跑边界单测"; $0.status = .inProgress },
            .with { $0.id = ""; $0.text = "更新示例"; $0.status = .pending },
        ]
        let items = TaskListItem.fromTodos(todos)
        #expect(items.count == 3)
        #expect(items.map(\.step) == [1, 2, 3])
        #expect(items.map(\.id) == ["t1", "t2", "todo-3"])
        #expect(items.map(\.status) == [.done, .running, .pending])
        #expect(items.map(\.meta) == ["已完成", "进行中", nil])

        let progress = TaskListItem.progress(of: items)
        #expect(progress.done == 1)
        #expect(progress.total == 3)
        #expect(progress.active == true)

        #expect(TaskStepStatus.done.accessibilityWord == "已完成")
        #expect(TaskStepStatus.running.accessibilityWord == "进行中")
        #expect(TaskStepStatus.pending.accessibilityWord == "待执行")
        #expect(TaskStepStatus.error.accessibilityWord == "失败")

        let criteria: [Bonfire_V1_TaskCriterion] = [
            .with { $0.text = "标准 A"; $0.met = true },
            .with { $0.text = "标准 B"; $0.met = false },
        ]
        let criterionItems = TaskListItem.fromCriteria(criteria)
        #expect(criterionItems.map(\.status) == [.done, .pending])
        let critProgress = TaskListItem.progress(of: criterionItems)
        #expect(critProgress.done == 1 && critProgress.total == 2 && !critProgress.active)
    }

    @Test func workerMetaToolCountAndNonWorkingElapsedMatchWeb() {
        let now: Int64 = 1_795_800_000_000
        let turns: [Turn] = [
            .with {
                $0.turnID = "t1"
                $0.steps = [
                    .with {
                        $0.kind = .tools
                        $0.count = 5
                        $0.tools = [
                            .with { $0.kind = .read; $0.count = 2 },
                            .with { $0.kind = .run; $0.count = 3 },
                        ]
                    },
                ]
            },
            .with {
                $0.turnID = "t2"
                $0.stats = .with { $0.tools = 4 }
            },
        ]
        #expect(sessionToolCount(turns: turns) == 9)

        let leaderRef = SessionRef.with { $0.machineID = "m1"; $0.envID = "rt"; $0.sessionID = "l1" }
        let waitWorkerRef = SessionRef.with { $0.machineID = "m1"; $0.envID = "rt"; $0.sessionID = "w1" }
        let runWorkerRef = SessionRef.with { $0.machineID = "m1"; $0.envID = "rt"; $0.sessionID = "w2" }

        var fleet = Fleet()
        fleet.sessions[leaderRef.key] = .with {
            $0.ref = leaderRef
            $0.role = .leader
            $0.title = "方案和实现"
            $0.agent = "claude"
            $0.hostStatus = .idle
        }
        fleet.sessions[waitWorkerRef.key] = .with {
            $0.ref = waitWorkerRef
            $0.role = .worker
            $0.parent = leaderRef
            $0.title = "写迁移脚本"
            $0.agent = "codex"
            $0.model = "gpt-5.4"
            $0.effort = "medium"
            $0.hostStatus = .idle
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.turnStartedAtMs = now - 72_000
            $0.updatedAtMs = now - 15_000
        }
        fleet.sessions[runWorkerRef.key] = .with {
            $0.ref = runWorkerRef
            $0.role = .worker
            $0.parent = leaderRef
            $0.title = "跑单测"
            $0.agent = "claude"
            $0.model = "claude-sonnet-5-5"
            $0.hostStatus = .working
            $0.state = .working
            $0.attention = .running
            $0.turnStartedAtMs = now - 41_000
            $0.updatedAtMs = now - 5_000
        }

        let built = buildWorkerCards(
            for: [waitWorkerRef.key, runWorkerRef.key],
            in: fleet,
            now: now,
            toolCounts: [waitWorkerRef.key: 4, runWorkerRef.key: 7]
        )
        let waitCard = built.active.first { $0.id == waitWorkerRef.key }
        let runCard = built.active.first { $0.id == runWorkerRef.key }
        #expect(waitCard?.toolCount == 4)
        #expect(waitCard?.elapsedMs == 57_000)
        #expect(waitCard?.isWorking == false)
        #expect(waitCard?.parentLeaderTitle == "方案和实现")
        #expect(runCard?.toolCount == 7)
        #expect(runCard?.elapsedMs == 41_000)
        #expect(runCard?.isWorking == true)
    }

    @Test func sharedErrorCardVectors() throws {
        let data = try loadAgentUIFixture(resource: "error-card", repoRelativePath: "testdata/agent-ui/error-card.json")
        let root = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        let previewLines = (root["previewLines"] as? NSNumber)?.intValue ?? 0
        #expect(previewLines == CommandErrorRules.previewLines)

        let cases = try #require(root["cases"] as? [[String: Any]])
        #expect(cases.count >= 17)

        for testCase in cases {
            let name = try #require(testCase["name"] as? String)
            let rawInput = try #require(testCase["input"] as? [String: Any])
            let expected = try #require(testCase["expected"] as? NSArray)

            let rawSessions = try #require(rawInput["sessions"] as? [[String: Any]])
            let sessions: [CommandErrorSessionInput] = rawSessions.map { s in
                let rawTurns = (s["turns"] as? [[String: Any]]) ?? []
                let turns: [CommandErrorTurnInput] = rawTurns.map { t in
                    let rawCalls = (t["calls"] as? [[String: Any]]) ?? []
                    let calls: [CommandErrorToolCallInput] = rawCalls.map { c in
                        CommandErrorToolCallInput(
                            id: (c["id"] as? String) ?? "",
                            kind: (c["kind"] as? String) ?? "other",
                            summary: (c["summary"] as? String) ?? "",
                            output: c["output"] as? String,
                            failed: (c["failed"] as? Bool) ?? false,
                            running: (c["running"] as? Bool) ?? false
                        )
                    }
                    return CommandErrorTurnInput(
                        id: (t["id"] as? String) ?? "",
                        state: (t["state"] as? String) ?? "done",
                        calls: calls
                    )
                }
                return CommandErrorSessionInput(
                    id: (s["id"] as? String) ?? "",
                    title: (s["title"] as? String) ?? "",
                    role: (s["role"] as? String) ?? "solo",
                    parentId: s["parentId"] as? String,
                    attention: (s["attention"] as? String) ?? "quiet",
                    updatedAt: (s["updatedAt"] as? NSNumber)?.int64Value ?? 0,
                    working: (s["working"] as? Bool) ?? false,
                    ended: (s["ended"] as? Bool) ?? false,
                    finished: (s["finished"] as? Bool) ?? false,
                    paneUnverified: (s["paneUnverified"] as? Bool) ?? false,
                    archived: (s["archived"] as? Bool) ?? false,
                    hasUserTrouble: (s["hasUserTrouble"] as? Bool) ?? false,
                    hasPendingInteraction: (s["hasPendingInteraction"] as? Bool) ?? false,
                    turns: turns
                )
            }

            let input = CommandErrorInput(
                sessionId: (rawInput["sessionId"] as? String) ?? "",
                sessions: sessions,
                openWorkerId: rawInput["openWorkerId"] as? String,
                canSend: (rawInput["canSend"] as? Bool) ?? true,
                dismissedKeys: (rawInput["dismissedKeys"] as? [String]) ?? []
            )

            let cards = CommandErrorRules.derive(input)
            let actual: NSArray = cards.map { card -> NSDictionary in
                [
                    "key": card.key,
                    "sourceSessionId": card.sourceSessionId,
                    "turnId": card.turnId,
                    "callId": card.callId,
                    "fromWorker": card.fromWorker,
                    "workerTitle": card.workerTitle ?? NSNull(),
                    "title": card.title,
                    "command": card.command,
                    "outputPreview": card.outputPreview ?? NSNull(),
                    "inspectLabel": card.inspectLabel,
                    "retryLabel": card.retryLabel ?? NSNull(),
                    "retryTargetSessionId": card.retryTargetSessionId ?? NSNull(),
                    "retryReceipt": card.retryReceipt ?? NSNull(),
                    "collapsedToPointer": card.collapsedToPointer,
                ]
            } as NSArray

            #expect(actual == expected, "\(name): \(actual)")
        }

        // Verify retry prompt wording matches errorCard.ts.
        let workerCard = CommandErrorCardModel(
            key: "w:t1:c1",
            sourceSessionId: "w",
            turnId: "t1",
            callId: "c1",
            fromWorker: true,
            workerTitle: "回归测试",
            title: "「回归测试」运行出错",
            command: "go test ./...",
            outputPreview: "FAIL",
            inspectLabel: "看报错",
            retryLabel: "让 Leader 重试",
            retryTargetSessionId: "l",
            retryReceipt: "已让 Leader 重试：go test ./...",
            collapsedToPointer: false
        )
        #expect(CommandErrorRules.retryCommandPrompt(for: workerCard) == "「回归测试」运行 `go test ./...` 出错了，看下报错并重试。")

        let selfCard = CommandErrorCardModel(
            key: "s:t1:c1",
            sourceSessionId: "s",
            turnId: "t1",
            callId: "c1",
            fromWorker: false,
            workerTitle: nil,
            title: "运行出错",
            command: "npm test",
            outputPreview: "FAIL",
            inspectLabel: "看报错",
            retryLabel: "重试命令",
            retryTargetSessionId: "s",
            retryReceipt: "已重试命令：npm test",
            collapsedToPointer: false
        )
        #expect(CommandErrorRules.retryCommandPrompt(for: selfCard) == "重新运行 `npm test` 并看下报错。")
    }

    @Test func commandErrorDerivesFromDemoFailedSessionAndDockPlacesErrorAheadOfAsks() throws {
        let fleet = DemoFleet.h()
        let key = try #require(fleet.sessions.keys.first { $0.hasSuffix("claude:seen2") })
        let session = try #require(fleet.sessions[key])
        let turns = DemoFleet.sessionTurns(key) ?? DemoFleet.turns(key)
        let items = DemoFleet.items(key)
        let cards = CommandErrorRules.deriveFromFleet(
            session: session,
            fleet: fleet,
            turnsBySession: [key: turns],
            itemsBySession: [key: items],
            openWorkerKey: nil,
            canSend: true,
            dismissedKeys: []
        )
        #expect(cards.count == 1)
        let firstCard = try #require(cards.first)
        #expect(firstCard.title == "运行出错")
        #expect(!firstCard.command.isEmpty)
        #expect(firstCard.outputPreview != nil)

        let dockItems = SessionCardDockBuilder.items(
            session: session,
            fleet: fleet,
            hasUserLeaders: true,
            commandErrors: cards
        )
        if case .commandError(let first) = dockItems.first {
            #expect(first.key == firstCard.key)
        } else {
            Issue.record("Expected command error card first in dock")
        }
    }

    @Test func quietProjectsVisibilityAndDemoFixtureMatchSpec() throws {
        let quietOnlyMachine = PhoneMachineGroup(
            id: "m-quiet",
            name: "quiet-box",
            online: true,
            lastSeenMs: nil,
            errors: 0,
            waiting: 0,
            working: 0,
            projects: [],
            quietProjects: [
                PhoneProjectGroup(
                    id: "p-q",
                    name: "docs-site",
                    pinned: false,
                    mark: .none,
                    hasUnread: false,
                    keeperSessionId: nil,
                    tasks: [],
                    finishedTaskCount: 1
                ),
            ],
            soloCount: 0,
            soloSessionIds: nil,
            otherSessionSummary: OtherSessionSummary(
                counts: SharedPhoneCounts(error: 0, needs: 0, working: 0),
                expandedByDefault: false,
                previewIds: []
            )
        )
        let emptyOnlineMachine = PhoneMachineGroup(
            id: "m-empty",
            name: "empty-box",
            online: true,
            lastSeenMs: nil,
            errors: 0,
            waiting: 0,
            working: 0,
            projects: [],
            quietProjects: [],
            soloCount: 0,
            soloSessionIds: nil,
            otherSessionSummary: OtherSessionSummary(
                counts: SharedPhoneCounts(error: 0, needs: 0, working: 0),
                expandedByDefault: false,
                previewIds: []
            )
        )
        let offlineMachine = PhoneMachineGroup(
            id: "m-off",
            name: "lab-box",
            online: false,
            lastSeenMs: 1_000,
            errors: 0,
            waiting: 0,
            working: 0,
            projects: [],
            quietProjects: [],
            soloCount: 0,
            soloSessionIds: nil,
            otherSessionSummary: OtherSessionSummary(
                counts: SharedPhoneCounts(error: 0, needs: 0, working: 0),
                expandedByDefault: false,
                previewIds: []
            )
        )

        #expect(PhoneHomeDisclosureRules.isMachineVisible(quietOnlyMachine))
        #expect(!PhoneHomeDisclosureRules.isMachineVisible(emptyOnlineMachine))
        #expect(PhoneHomeDisclosureRules.isMachineVisible(offlineMachine))
        #expect(PhoneHomeDisclosureRules.quietProjectsTitle(count: 2) == "其他项目 2")

        // DemoFleet.h() exposes quiet projects on my-mac (including one with 已完成 1).
        let now: Int64 = 1_750_000_000_000
        let fleet = DemoFleet.h(now: now)
        let home = buildPhoneHomeModel(fleet, now: now)
        let mac = try #require(home.machines.first { $0.id == "my-mac" })
        #expect(mac.quietProjects.count == 2)
        let docs = try #require(mac.quietProjects.first { $0.id == "proj-docs" })
        #expect(docs.finishedTaskCount == 1)
        let finished = HomeLayoutRules.finishedTasks(forProjectId: "proj-docs", machineId: "my-mac", in: fleet, ledger: true)
        #expect(finished.count == 1)
    }

    @Test func otherSessionsDisclosureDefaultsOverridesAndOverflowMatchSpec() throws {
        let activeOther = PhoneMachineGroup(
            id: "m-active",
            name: "my-mac",
            online: true,
            lastSeenMs: nil,
            errors: 0,
            waiting: 1,
            working: 1,
            projects: [],
            quietProjects: [],
            soloCount: 6,
            soloSessionIds: ["s1", "s2", "s3", "s4", "s5", "s6"],
            otherSessionSummary: OtherSessionSummary(
                counts: SharedPhoneCounts(error: 0, needs: 1, working: 1),
                expandedByDefault: true,
                previewIds: ["s1", "s2", "s3", "s4", "s5"]
            )
        )
        let quietOther = PhoneMachineGroup(
            id: "m-quiet",
            name: "my-pc",
            online: true,
            lastSeenMs: nil,
            errors: 0,
            waiting: 0,
            working: 0,
            projects: [],
            quietProjects: [],
            soloCount: 3,
            soloSessionIds: ["a1", "a2", "a3"],
            otherSessionSummary: OtherSessionSummary(
                counts: SharedPhoneCounts(error: 0, needs: 0, working: 0),
                expandedByDefault: false,
                previewIds: ["a1", "a2", "a3"]
            )
        )

        // Default expansion obeys expandedByDefault unless the user explicitly toggled.
        #expect(PhoneHomeDisclosureRules.isOtherSessionsExpanded(activeOther, overrides: [:]))
        #expect(!PhoneHomeDisclosureRules.isOtherSessionsExpanded(activeOther, overrides: ["m-active": false]))
        #expect(!PhoneHomeDisclosureRules.isOtherSessionsExpanded(quietOther, overrides: [:]))
        #expect(PhoneHomeDisclosureRules.isOtherSessionsExpanded(quietOther, overrides: ["m-quiet": true]))

        // Overflow row appears ONLY when soloCount exceeds previewIds.count.
        #expect(PhoneHomeDisclosureRules.showsAllOtherSessionsRow(activeOther))
        #expect(!PhoneHomeDisclosureRules.showsAllOtherSessionsRow(quietOther))
        #expect(PhoneHomeDisclosureRules.otherSessionsTitle(count: 6) == "其他会话 6")
        #expect(PhoneHomeDisclosureRules.allOtherSessionsTitle(count: 6) == "全部 6 个其他会话")

        // DemoFleet.h() my-mac has active other sessions -> non-zero counts & expandedByDefault.
        let now: Int64 = 1_750_000_000_000
        let fleet = DemoFleet.h(now: now)
        let home = buildPhoneHomeModel(fleet, now: now)
        let mac = try #require(home.machines.first { $0.id == "my-mac" })
        #expect(mac.soloCount > 0)
        #expect(mac.otherSessionSummary.expandedByDefault)
        #expect(mac.otherSessionSummary.counts.needs + mac.otherSessionSummary.counts.working > 0)
        #expect(mac.otherSessionSummary.previewIds.count <= 5)
        #expect(mac.otherSessionSummary.previewIds.count == min(mac.soloCount, 5))
    }
}
