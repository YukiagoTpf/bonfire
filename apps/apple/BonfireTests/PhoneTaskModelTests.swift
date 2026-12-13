import Foundation
import Testing
@testable import Bonfire

private final class PhoneTaskModelFixtureBundle {}

@MainActor
struct PhoneTaskModelTests {
    private func ref(_ machine: String, _ session: String, env: String = "runtime") -> SessionRef {
        .with { $0.machineID = machine; $0.envID = env; $0.sessionID = session }
    }

    private func repoRootURL() -> URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent() // BonfireTests
            .deletingLastPathComponent() // apple
            .deletingLastPathComponent() // apps
            .deletingLastPathComponent() // repo root
    }

    private func loadTaskModelFixture(resource: String, repoRelativePath: String) throws -> Data {
        let bundle = Bundle(for: PhoneTaskModelFixtureBundle.self)
        if let url = bundle.url(forResource: resource, withExtension: "json", subdirectory: "task-model") {
            return try Data(contentsOf: url)
        }
        return try Data(contentsOf: repoRootURL().appendingPathComponent(repoRelativePath))
    }

    @Test func sharedTaskModelVectors() throws {
        let data = try loadTaskModelFixture(resource: "vectors", repoRelativePath: "testdata/task-model/vectors.json")
        let vectors = try #require(JSONSerialization.jsonObject(with: data) as? [[String: Any]])
        #expect(!vectors.isEmpty)
        for vector in vectors {
            let name = try #require(vector["name"] as? String)
            let now = try #require(vector["now"] as? Int64)
            let fleetObj = try #require(vector["fleet"] as? [String: Any])
            let update = try Bonfire_V1_FleetUpdate(jsonUTF8Bytes: JSONSerialization.data(withJSONObject: fleetObj))
            let expected = try #require(vector["expected"] as? NSDictionary)
            let finishingTaskIds = Set((vector["finishingTaskIds"] as? [String]) ?? [])
            let finishingSessionIds = Set((vector["finishingSessionIds"] as? [String]) ?? [])
            let fleet = Fleet().applying(update)
            let model = buildTaskModel(
                fleet,
                now: now,
                options: TaskModelOptions(
                    finishingTaskIds: finishingTaskIds,
                    finishingSessionIds: finishingSessionIds
                )
            )
            let actual = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(model)) as? NSDictionary)
            #expect(actual == expected, "\(name): \(actual)")
        }
    }

    @Test func sharedPhoneHomeVectors() throws {
        let data = try loadTaskModelFixture(resource: "phone-home", repoRelativePath: "testdata/task-model/phone-home.json")
        let vectors = try #require(JSONSerialization.jsonObject(with: data) as? [[String: Any]])
        #expect(!vectors.isEmpty)
        for vector in vectors {
            let name = try #require(vector["name"] as? String)
            let now = try #require(vector["now"] as? Int64)
            let selectedMachineId = vector["selectedMachineId"] as? String
            let fleetObj = try #require(vector["fleet"] as? [String: Any])
            let update = try Bonfire_V1_FleetUpdate(jsonUTF8Bytes: JSONSerialization.data(withJSONObject: fleetObj))
            let expected = try #require(vector["expected"] as? NSDictionary)
            let fleet = Fleet().applying(update)
            let model = buildPhoneHomeModel(
                fleet,
                now: now,
                ledger: true,
                owner: true,
                worktrees: true,
                trouble: true,
                selectedMachineId: selectedMachineId
            )
            let actual = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(model)) as? NSDictionary)
            #expect(actual == expected, "\(name): \(actual)")
        }
    }

    @Test func sharedPhoneVectorsFromWeb() throws {
        let data = try loadTaskModelFixture(resource: "phone-vectors", repoRelativePath: "testdata/task-model/phone-vectors.json")
        let vectors = try #require(JSONSerialization.jsonObject(with: data) as? [[String: Any]])
        #expect(!vectors.isEmpty)
        for vector in vectors {
            let name = try #require(vector["name"] as? String)
            let now = try #require(vector["now"] as? Int64)
            let legacy = (vector["legacy"] as? Bool) ?? false
            let selectedMachineId = vector["selectedMachineId"] as? String
            let finishingTaskIds = Set((vector["finishingTaskIds"] as? [String]) ?? [])
            let finishingSessionIds = Set((vector["finishingSessionIds"] as? [String]) ?? [])
            let fleetObj = try #require(vector["fleet"] as? [String: Any])
            let update = try Bonfire_V1_FleetUpdate(jsonUTF8Bytes: JSONSerialization.data(withJSONObject: fleetObj))
            let expected = try #require(vector["expected"] as? NSDictionary)
            let fleet = Fleet().applying(update)
            let model = buildSharedPhoneHomeModel(
                fleet,
                now: now,
                options: SharedPhoneHomeOptions(
                    selectedMachineId: selectedMachineId,
                    finishingTaskIds: finishingTaskIds,
                    finishingSessionIds: finishingSessionIds,
                    ledger: !legacy,
                    owner: true,
                    userLeaders: !legacy,
                    trouble: !legacy
                )
            )
            let actual = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(model)) as? NSDictionary)
            #expect(actual == expected, "\(name): \(actual)")

            // Compare every computer before filtering so the native UI exercises the same project cases.
            let native = buildPhoneHomeModel(
                fleet, now: now, ledger: !legacy, worktrees: !legacy, trouble: !legacy,
                hiddenTaskIds: finishingTaskIds, hiddenSessionKeys: finishingSessionIds
            )
            for machine in model.machines {
                let group = try #require(native.machines.first { $0.id == machine.id })
                #expect(group.projects.map(\.id) == machine.projects.map(\.id), "\(name) active")
                #expect(group.quietProjects.map(\.id) == machine.quietProjects.map(\.id), "\(name) quiet")
                #expect((group.soloSessionIds ?? []) == machine.otherSessionIds, "\(name) other session order")
                #expect(group.otherSessionSummary == machine.otherSessionSummary, "\(name) other session summary")
                for project in group.quietProjects {
                    let shared = try #require(machine.quietProjects.first { $0.id == project.id })
                    #expect((project.finishedTaskCount ?? 0) == shared.doneTaskIds.count)
                }
            }
        }
    }

    private func makeMultiComputerFleet(now: Int64 = 10_000) -> Fleet {
        var f = Fleet()
        f.machines["my-mac"] = .with { $0.machineID = "my-mac"; $0.name = "my-mac"; $0.online = true }
        f.machines["work-pc"] = .with { $0.machineID = "work-pc"; $0.name = "work-pc"; $0.online = true }
        f.machines["lab-box"] = .with { $0.machineID = "lab-box"; $0.name = "lab-box"; $0.online = false; $0.lastSeenMs = now - 3 * 3600_000 }

        f.projects["p-api"] = .with {
            $0.id = "p-api"
            $0.name = "acme-api"
            $0.locations = [.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.dir = "/home/me/acme-api" }]
        }
        f.projects["p-client"] = .with {
            $0.id = "p-client"
            $0.name = "game-client"
            $0.locations = [.with { $0.machineID = "work-pc"; $0.envID = "runtime"; $0.dir = "/home/me/game-client" }]
        }

        let keeper = ref("my-mac", "keeper-api")
        f.sessions[keeper.key] = .with {
            $0.ref = keeper; $0.role = .keeper; $0.projectID = "p-api"
            $0.hostStatus = .idle; $0.state = .idle; $0.attention = .quiet
            $0.updatedAtMs = now - 5000
        }

        let l1 = ref("my-mac", "claude:plan")
        let l2 = ref("my-mac", "codex:review")
        let w1 = ref("my-mac", "codex:migrate")
        let w2 = ref("my-mac", "claude:tests")
        let w3 = ref("my-mac", "claude:done-w")

        f.tasks["t-auth"] = .with {
            $0.id = "t-auth"
            $0.projectID = "p-api"
            $0.goal = "重构 auth 会话层"
            $0.state = .working
            $0.leaderSessionID = l1.key
            $0.leaderSessionIds = [l1.key, l2.key]
            $0.updatedAtMs = now - 100
        }
        f.sessions[l1.key] = .with {
            $0.ref = l1; $0.role = .leader; $0.projectID = "p-api"; $0.taskID = "t-auth"
            $0.agent = "claude"; $0.title = "方案和实现"; $0.userDriven = true
            $0.hostStatus = .idle; $0.state = .idle; $0.attention = .quiet
            $0.waitingForWorkers = true; $0.updatedAtMs = now - 200
        }
        f.sessions[l2.key] = .with {
            $0.ref = l2; $0.role = .leader; $0.projectID = "p-api"; $0.taskID = "t-auth"
            $0.agent = "codex"; $0.title = "审每个 diff"; $0.userDriven = true
            $0.hostStatus = .idle; $0.state = .idle; $0.attention = .quiet
            $0.updatedAtMs = now - 300
        }
        f.sessions[w1.key] = .with {
            $0.ref = w1; $0.role = .worker; $0.parent = l1; $0.projectID = "p-api"; $0.taskID = "t-auth"
            $0.agent = "codex"; $0.title = "写迁移脚本"
            $0.hostStatus = .idle; $0.state = .needsYou; $0.attention = .waitingOnYou
            $0.updatedAtMs = now - 150
        }
        f.sessions[w2.key] = .with {
            $0.ref = w2; $0.role = .worker; $0.parent = l1; $0.projectID = "p-api"; $0.taskID = "t-auth"
            $0.agent = "claude"; $0.title = "跑 auth 测试"
            $0.hostStatus = .working; $0.state = .working; $0.attention = .running
            $0.activity = "运行 go test ./internal/auth/..."
            $0.turnStartedAtMs = now - 41_000
            $0.updatedAtMs = now - 120
        }
        f.sessions[w3.key] = .with {
            $0.ref = w3; $0.role = .worker; $0.parent = l1; $0.projectID = "p-api"; $0.taskID = "t-auth"
            $0.agent = "claude"; $0.title = "建表脚本"
            $0.hostStatus = .notRunning; $0.state = .offline; $0.attention = .archived
            $0.finishedAtMs = now - 800; $0.archivedAtMs = now - 800; $0.updatedAtMs = now - 800
        }
        f.interactions["ix-drop"] = .with {
            $0.id = "ix-drop"; $0.session = w1; $0.state = .pending; $0.createdAtMs = now - 140
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = "psql -c DROP"
                $0.input = "{\"command\":\"psql -c DROP\"}"
                $0.destructive = true
            }
        }

        let lDone = ref("my-mac", "claude:old")
        f.tasks["t-done"] = .with {
            $0.id = "t-done"; $0.projectID = "p-api"; $0.goal = "修限流器"; $0.state = .done
            $0.leaderSessionID = lDone.key; $0.leaderSessionIds = [lDone.key]; $0.updatedAtMs = now - 3000
        }
        f.sessions[lDone.key] = .with {
            $0.ref = lDone; $0.role = .leader; $0.projectID = "p-api"; $0.taskID = "t-done"
            $0.hostStatus = .notRunning; $0.state = .offline; $0.attention = .archived
            $0.finishedAtMs = now - 3000; $0.archivedAtMs = now - 3000; $0.updatedAtMs = now - 3000
        }

        return f
    }

    @Test func workerCardSortingAndSummaryPill() throws {
        let fleet = makeMultiComputerFleet(now: 50_000)
        let keys = [
            "my-mac/runtime/claude:done-w",
            "my-mac/runtime/claude:tests",
            "my-mac/runtime/codex:migrate",
        ]
        let (active, finished, pill) = buildWorkerCards(for: keys, in: fleet, now: 50_000)
        #expect(active.map(\.id) == ["my-mac/runtime/codex:migrate", "my-mac/runtime/claude:tests"])
        #expect(active[0].stateWord == "待批准")
        #expect(active[0].agentName == "Codex")
        #expect(active[1].stateWord == "工作中")
        #expect(active[1].agentName == "Claude Code")
        #expect(active[1].elapsedMs == 41_000)
        #expect(finished.map(\.id) == ["my-mac/runtime/claude:done-w"])
        #expect(pill == WorkerSummaryPillModel(total: 3, errors: 0, waiting: 1, working: 1, done: 1))
        #expect(!pill.allDone)
    }

    @Test func finishedTasksResolutionAndHiddenFiltering() throws {
        let fleet = makeMultiComputerFleet()
        let base = buildHomeModel(fleet, now: 10_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let api = try #require(base.machines.first?.projects.first { $0.id == "p-api" })
        let finished = HomeLayoutRules.finishedTasks(for: api, machineId: "my-mac", in: fleet, ledger: true)
        #expect(finished.map(\.id) == ["t-done"])

        // Hiding an active task during the 5 s undo window removes it from active tasks and needs.
        let hiddenModel = buildPhoneHomeModel(fleet, now: 10_000, hiddenTaskIds: ["t-auth"])
        let hiddenApi = try #require(hiddenModel.machines.first?.quietProjects.first { $0.id == "p-api" })
        #expect(hiddenApi.tasks.isEmpty)
        #expect(hiddenModel.needs.total == 0)
    }

    @Test func finishUndoHoldsRequestAndCancelsOnUndo() async {
        let fleet = makeMultiComputerFleet()
        var sent: [Bonfire_V1_Finish] = []
        let controller = FinishUndoController(
            undoDelay: .milliseconds(200),
            fleetProvider: { _ in fleet },
            sender: { _, req in
                sent.append(req)
                return .success([])
            }
        )

        let idleTarget = FinishTarget.session(
            hubId: "h1",
            sessionKey: "my-mac/runtime/codex:review",
            title: "审每个 diff",
            memberKeys: ["my-mac/runtime/codex:review"]
        )
        controller.requestFinish(idleTarget, fleet: fleet, now: 10_000)
        #expect(controller.pendingConfirm == nil)
        #expect(controller.activeUndo?.target == idleTarget)
        #expect(controller.isSessionHidden("my-mac/runtime/codex:review"))
        #expect(sent.isEmpty)

        controller.undoActive()
        #expect(controller.activeUndo == nil)
        #expect(!controller.isSessionHidden("my-mac/runtime/codex:review"))
        try? await Task.sleep(for: .milliseconds(260))
        #expect(sent.isEmpty)
    }

    @Test func finishBusyTaskPromptsConfirmHoldsUndoThenFlushesOnBackground() async throws {
        let fleet = makeMultiComputerFleet()
        var sent: [Bonfire_V1_Finish] = []
        let controller = FinishUndoController(
            undoDelay: .seconds(5),
            fleetProvider: { _ in fleet },
            sender: { _, req in
                sent.append(req)
                return .success([])
            }
        )

        let taskTarget = FinishTarget.task(
            hubId: "h1",
            taskId: "t-auth",
            title: "重构 auth 会话层",
            memberKeys: [
                "my-mac/runtime/claude:plan",
                "my-mac/runtime/codex:review",
                "my-mac/runtime/codex:migrate",
                "my-mac/runtime/claude:tests",
                "my-mac/runtime/claude:done-w",
            ]
        )
        controller.requestFinish(taskTarget, fleet: fleet, now: 10_000)
        let prompt = try #require(controller.pendingConfirm)
        #expect(prompt.busy.count == 3)
        #expect(sent.isEmpty)

        controller.confirmPending()
        #expect(controller.pendingConfirm == nil)
        #expect(controller.activeUndo?.confirm == true)
        #expect(controller.isTaskHidden("t-auth"))
        #expect(sent.isEmpty)

        controller.flushAll()
        try? await Task.sleep(for: .milliseconds(40))
        #expect(sent.count == 1)
        #expect(sent[0].taskID == "t-auth")
        #expect(sent[0].confirm == true)
        #expect(!sent[0].requestID.isEmpty)
    }

    @Test func finishTimerExpirySendsAndHandlesServerReturnedRunning() async {
        let fleet = makeMultiComputerFleet()
        var sent: [Bonfire_V1_Finish] = []
        let controller = FinishUndoController(
            undoDelay: .milliseconds(40),
            fleetProvider: { _ in fleet },
            sender: { _, req in
                sent.append(req)
                return .success([SessionRef(key: "my-mac/runtime/claude:tests")])
            }
        )

        let target = FinishTarget.session(
            hubId: "h1",
            sessionKey: "my-mac/runtime/codex:review",
            title: "审每个 diff",
            memberKeys: ["my-mac/runtime/codex:review"]
        )
        controller.requestFinish(target, fleet: fleet, now: 10_000)
        try? await Task.sleep(for: .milliseconds(120))
        #expect(sent.count == 1)
        #expect(sent[0].confirm == false)
        #expect(!controller.isSessionHidden("my-mac/runtime/codex:review"))
        #expect(controller.pendingConfirm?.busy.map(\.key) == ["my-mac/runtime/claude:tests"])
    }

    // MARK: - Slice 3: TaskPageDetail, Worker placement, Dock dedup & Icons

    @Test func taskPageDetailResolvesMultiLeaderOriginAndWaitingState() throws {
        let fleet = makeMultiComputerFleet()
        let detail = try #require(TaskPageDetail.resolve(taskId: "t-auth", in: fleet, now: 10_000))
        #expect(detail.title == "重构 auth 会话层")
        #expect(detail.contextSubtitle == "my-mac · acme-api")
        #expect(detail.leaders.map(\.id) == ["my-mac/runtime/claude:plan", "my-mac/runtime/codex:review"])
        #expect(detail.workerPill.total == 3)
        #expect(detail.workerPill.waiting == 1)
        #expect(detail.workerPill.working == 1)
        #expect(detail.workerPill.done == 1)
        #expect(detail.waitingForWorkers(selectedLeaderKey: "my-mac/runtime/claude:plan"))
        #expect(!detail.waitingForWorkers(selectedLeaderKey: "my-mac/runtime/codex:review"))

        let workerOrigin = detail.originSender(forWorkerKey: "my-mac/runtime/codex:migrate", in: fleet)
        #expect(workerOrigin == .leader(name: "方案和实现", agent: "claude"))
        #expect(detail.originSender(forLeaderKey: "my-mac/runtime/claude:plan", in: fleet) == nil)
    }

    @Test func taskTurnWorkerPlacementMatchesLaunchedWorkersAndAnchorsFinishedFold() {
        let fleet = makeMultiComputerFleet()
        let built = buildWorkerCards(
            for: [
                "my-mac/runtime/codex:migrate",
                "my-mac/runtime/claude:tests",
                "my-mac/runtime/claude:done-w",
            ],
            in: fleet,
            now: 10_000
        )

        let turn1 = Turn.with {
            $0.turnID = "turn-1"
            $0.startedAtMs = 4_000
            $0.launchedWorkers = [
                SessionRef(key: "my-mac/runtime/codex:migrate"),
                SessionRef(key: "my-mac/runtime/claude:done-w"),
            ]
        }
        let turn2 = Turn.with {
            $0.turnID = "turn-2"
            $0.startedAtMs = 8_500
        }

        let placed = TaskTurnWorkerPlacement.place(
            turns: [turn1, turn2],
            activeWorkers: built.active,
            finishedWorkers: built.finished,
            leaderKey: "my-mac/runtime/claude:plan",
            isSingleLeader: false,
            fleet: fleet
        )
        #expect(placed.activeAfterTurn["turn-1"]?.map(\.id) == ["my-mac/runtime/codex:migrate"])
        #expect(placed.activeAfterTurn["turn-2"]?.map(\.id) == ["my-mac/runtime/claude:tests"])
        #expect(placed.unplacedActive.isEmpty)
        #expect(placed.finishedWorkers.map(\.id) == ["my-mac/runtime/claude:done-w"])
        #expect(placed.finishedAnchorTurnId == "turn-2")
    }

    @Test func workerDockPartitionDeduplicatesOpenWorkerIntoOneLineLink() {
        let fleet = makeMultiComputerFleet()
        let leader = fleet.sessions["my-mac/runtime/claude:plan"]
        let raw = SessionCardDockBuilder.items(session: leader, fleet: fleet, hasUserLeaders: true)
        #expect(raw.count == 1)

        let partitioned = WorkerDockPartition.partition(items: raw, openWorkerKey: "my-mac/runtime/codex:migrate")
        #expect(partitioned.items.isEmpty)
        #expect(partitioned.link?.workerKey == "my-mac/runtime/codex:migrate")
        #expect(partitioned.link?.workerTitle == "写迁移脚本")
        #expect(partitioned.link?.stateWord == "待批准")

        let untouched = WorkerDockPartition.partition(items: raw, openWorkerKey: nil)
        #expect(untouched.link == nil)
        #expect(untouched.items.count == 1)
    }

    @Test func taskHeadlinesElapsedFormattingAndCanonicalToolSymbols() {
        let runIx = Interaction.with {
            $0.id = "ix-run"
            $0.permission = .with { $0.toolName = "Bash"; $0.summary = "psql" }
        }
        let editIx = Interaction.with {
            $0.id = "ix-edit"
            $0.permission = .with { $0.toolName = "Edit"; $0.summary = "token.go" }
        }
        let planIx = Interaction.with {
            $0.id = "ix-plan"
            $0.plan = .with { $0.planMarkdown = "step 1" }
        }
        #expect(TaskWorkerHeadline.title(for: runIx, workerTitle: "写迁移脚本") == "「写迁移脚本」申请运行命令")
        #expect(TaskWorkerHeadline.title(for: runIx, workerTitle: nil) == "申请运行命令")
        #expect(TaskWorkerHeadline.title(for: editIx, workerTitle: "改签发") == "「改签发」申请修改文件")
        #expect(TaskWorkerHeadline.title(for: planIx, workerTitle: nil) == "计划待批")

        #expect(TaskTimeFormat.elapsed(ms: 41_000) == "0:41")
        #expect(TaskTimeFormat.elapsed(ms: 65_000) == "1:05")
        #expect(TaskTimeFormat.elapsed(ms: 3_725_000) == "1:02:05")

        #expect(toolSymbol(.read) == BonfireIcon.readFile.systemName)
        #expect(toolSymbol(.edit) == BonfireIcon.editFile.systemName)
        #expect(toolSymbol(.search) == BonfireIcon.search.systemName)
        #expect(toolSymbol(.run) == BonfireIcon.terminal.systemName)
        #expect(toolSymbol(.agent) == BonfireIcon.subagent.systemName)
        #expect(toolSymbol(.tasks) == BonfireIcon.todo.systemName)
        #expect(toolSymbol(.unspecified) == BonfireIcon.thinking.systemName)
    }

    // MARK: - Slice 4: NewTaskSheetRules, DecisionQueueState & iPad Task Split Routing

    @Test func newTaskSheetRulesOrderMachinesAgentsKeeperAndWorktrees() {
        let targets: [NewTaskSheetRules.TargetOption] = [
            .init(
                hubId: "h1", machineId: "work-pc", machineName: "work-pc", envId: "runtime", fsKey: "native",
                online: true, available: true, missingRuntime: false, isPlugin: false, herdr: false,
                projectId: "p-client", projectName: "game-client", cwd: "/home/me/game-client", workspace: "", lastActiveMs: 100
            ),
            .init(
                hubId: "h1", machineId: "my-mac", machineName: "my-mac", envId: "runtime", fsKey: "native",
                online: true, available: true, missingRuntime: false, isPlugin: false, herdr: false,
                projectId: "p-api", projectName: "acme-api", cwd: "/home/me/acme-api", workspace: "", lastActiveMs: 200
            ),
        ]
        let groups = NewTaskSheetRules.groupByMachine(
            targets,
            offlineMachines: [("h1", "lab-box", "lab-box")]
        )
        #expect(groups.map(\.machineName) == ["my-mac", "work-pc", "lab-box"])
        #expect(groups.map(\.online) == [true, true, false])

        let launchers: [Bonfire_V1_Launcher] = [
            .with { $0.name = "claude"; $0.agent = "claude"; $0.description_p = "Claude Code" },
            .with { $0.name = "codex"; $0.agent = "codex"; $0.description_p = "Codex" },
        ]
        let taskAgents = NewTaskSheetRules.buildAgentOptions(
            launchers: launchers,
            loaded: true,
            includeProjectKeeper: true,
            projectName: "acme-api"
        )
        #expect(taskAgents.map(\.label) == ["Claude Code", "Codex", "Pi", "Antigravity", "Grok", "acme-api Keeper"])
        #expect(taskAgents.filter { !$0.isInstalled }.map(\.label) == ["Pi", "Antigravity", "Grok"])
        #expect(taskAgents.last?.isKeeper == true)

        let workerAgents = NewTaskSheetRules.buildAgentOptions(
            launchers: launchers,
            loaded: true,
            includeProjectKeeper: false,
            projectName: "acme-api"
        )
        let hasWorkerKeeper = workerAgents.contains(where: \.isKeeper)
        #expect(!hasWorkerKeeper)

        #expect(NewTaskSheetRules.worktreeChoices(for: .newTask()).map(\.label) == ["新 worktree", "项目目录"])
        #expect(NewTaskSheetRules.defaultWorktree(for: .newTask()) == .newWorktree)
        #expect(NewTaskSheetRules.worktreeChoices(for: .newLeader(hubId: "h1", taskId: "t1", machineId: "m1", projectId: nil, projectName: "p", cwd: "/tmp")).map(\.label) == ["同一个 worktree", "新 worktree"])
        #expect(NewTaskSheetRules.worktreeChoices(for: .newWorker(hubId: "h1", taskId: "t1", leaders: [], defaultLeaderKey: "", machineId: "m1", projectId: nil, projectName: "p", cwd: "/tmp")).map(\.label) == ["Leader 的 worktree", "新 worktree"])
        #expect(NewTaskSheetRules.defaultWorktree(for: .newWorker(hubId: "h1", taskId: "t1", leaders: [], defaultLeaderKey: "", machineId: "m1", projectId: nil, projectName: "p", cwd: "/tmp")) == .leaderWorktree)
    }

    @Test func padDestinationAndRoutingSupportTaskRoute() {
        let route = Route.task(hub: "h1", taskId: "task-auth", initialLeaderKey: "l1", openWorkerKey: "w1", openAtAsk: true)
        let dest = AppRouting.padDestination(for: route)
        #expect(dest == .task(hubId: "h1", taskId: "task-auth", initialLeaderKey: "l1", openWorkerKey: "w1"))
        #expect(dest?.remembered == .task(hubId: "h1", taskId: "task-auth", initialLeaderKey: "l1", openWorkerKey: nil))

        let receiptA = DecisionQueueState.Receipt(cardId: "c1", text: "已批准计划", at: Date(timeIntervalSince1970: 100))
        let receiptB = DecisionQueueState.Receipt(cardId: "c1", text: "已批准计划", at: Date(timeIntervalSince1970: 200))
        #expect(receiptA == receiptB)

        // Legacy synthetic task IDs use "session:<key>" and finish via session ref (layout 13.1).
        let legacyFinish = FinishTarget.task(
            hubId: "h1",
            taskId: "session:my-mac/native/l1",
            title: "修结账流程",
            memberKeys: ["my-mac/native/l1"]
        ).makeRequest(confirm: false, requestId: "req-1")
        #expect(legacyFinish.taskID.isEmpty)
        #expect(legacyFinish.session.key == "my-mac/native/l1")

        // Destructive approval card drops redundant {"command":...} JSON when command is already shown.
        let dropReq = Bonfire_V1_PermissionRequest.with {
            $0.toolName = "Bash"
            $0.summary = "psql \"$DB\" -c \"DROP TABLE sessions_legacy\""
            $0.input = "{\"command\":\"psql \\\"$DB\\\" -c \\\"DROP TABLE sessions_legacy\\\"\"}"
            $0.destructive = true
            $0.destructiveReason = "会删除表 sessions_legacy"
        }
        let dropDisplay = PermissionDisplayModel.build(from: dropReq)
        #expect(dropDisplay.subject == "psql \"$DB\" -c \"DROP TABLE sessions_legacy\"")
        #expect(dropDisplay.extraInput == nil)
        #expect(destructiveLine(dropReq) == "改不回来：会删除表 sessions_legacy")
    }
}
