import Foundation
import Testing
@testable import Bonfire

struct BackgroundTasksTests {
    @Test func historyOrdersByEndTimeWithStartFallbackAndCapsOnlyFinishedTasks() {
        let finished = (1...23).map {
            task("\($0)", state: "completed", started: Int64(24 - $0), ended: Int64($0 * 100))
        }
        let fallback = task("fallback", state: "failed", started: 2_250)
        let running = task("running", state: "running")
        let history = BackgroundTasks.history([running, fallback] + finished, hostStatus: .idle)

        #expect(history.running.map(\.toolUseID) == ["running"])
        #expect(history.finished.map(\.toolUseID) == ["23", "fallback"] + (5...22).reversed().map { "\($0)" })
        #expect(history.finished.count == 20)
        #expect(history.moreCount == 4)
        #expect(BackgroundTasks.history([fallback], hostStatus: .idle).moreCount == 0)
    }

    @Test func hostNotRunningDoesNotCountRecordedRunningTasksAsActive() {
        let tasks = [task("running", state: "running")]

        #expect(BackgroundTasks.runningCount(tasks, hostStatus: .idle) == 1)
        #expect(BackgroundTasks.runningCount(tasks, hostStatus: .notRunning) == 0)
        let history = BackgroundTasks.history(tasks, hostStatus: .notRunning)
        #expect(history.running.isEmpty)
        #expect(history.finished.map(\.toolUseID) == ["running"])
    }

    @Test func chipVisibilityIncludesLingerAndPopoverAnchor() {
        let end = Date(timeIntervalSince1970: 100)
        let finished = [task("finished", state: "completed")]
        let running = [task("running", state: "running")]

        func visible(_ tasks: [BackgroundTask], hostStatus: Bonfire_V1_HostStatus = .idle,
                     secondsAfterEnd: TimeInterval = 0, popoverOpen: Bool = false, lastRunningEnd: Date? = nil) -> Bool {
            BackgroundTasks.chipVisible(tasks: tasks, hostStatus: hostStatus, now: end.addingTimeInterval(secondsAfterEnd),
                                        popoverOpen: popoverOpen, lastRunningEnd: lastRunningEnd)
        }

        #expect(visible(running))
        #expect(!visible(running, hostStatus: .notRunning))
        #expect(!visible(finished))
        #expect(visible(finished, lastRunningEnd: end))
        #expect(visible(finished, secondsAfterEnd: 4.999, lastRunningEnd: end))
        #expect(!visible(finished, secondsAfterEnd: 5, lastRunningEnd: end))
        #expect(visible(finished, secondsAfterEnd: 20, popoverOpen: true, lastRunningEnd: end))
        #expect(visible([], secondsAfterEnd: 20, popoverOpen: true))
        #expect(!visible(finished, secondsAfterEnd: 20, lastRunningEnd: end))
        #expect(visible(running, secondsAfterEnd: 20, lastRunningEnd: end))
    }

    @Test func soloWithOnlyFinishedBackgroundTasksCanOpenInspector() {
        let session = SessionSummary.with {
            $0.agent = "claude"
            $0.background = [task("finished", state: "completed")]
        }

        #expect(SessionInspectorRules.canInspect(session: session, turns: [], fleet: Fleet(), hasCanonicalProject: false))
        #expect(!SessionInspectorRules.canInspectChanges(session: session, turns: [], hasCanonicalProject: false))
    }

    @Test func declaredCapabilityControlsInspectionWithoutDependingOnStopPermission() {
        let session = SessionSummary.with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "native" }
            $0.agent = "claude"
            $0.background = [task("finished", state: "completed")]
        }
        let env = Bonfire_V1_Env.with {
            $0.agents = [.with { $0.kind = "claude"; $0.caps = Bonfire_V1_AgentCaps() }]
        }
        var fleet = Fleet(envs: ["my-mac/native": env])
        #expect(!SessionInspectorRules.canInspect(session: session, turns: [], fleet: fleet, hasCanonicalProject: false))

        fleet.envs["my-mac/native"]?.agents[0].caps.backgroundTasks = true
        #expect(!fleet.actions(session).contains("background.stop"))
        #expect(SessionInspectorRules.canInspect(session: session, turns: [], fleet: fleet, hasCanonicalProject: false))
    }

    @Test func foldedCountSaysWhatRunsElseHowMany() {
        let finished = (1...23).map { task("\($0)", state: "completed", ended: Int64($0)) }
        #expect(BackgroundTasks.foldedCount(BackgroundTasks.history(finished, hostStatus: .idle)) == "23 个")
        let mixed = [task("r", state: "running")] + finished
        #expect(BackgroundTasks.foldedCount(BackgroundTasks.history(mixed, hostStatus: .idle)) == "1 个工作中")
        #expect(BackgroundTasks.foldedCount(BackgroundTasks.history(mixed, hostStatus: .notRunning)) == "24 个")
    }

    private func task(_ id: String, state: String, started: Int64 = 0, ended: Int64 = 0) -> BackgroundTask {
        .with {
            $0.toolUseID = id
            $0.state = state
            $0.startedAtMs = started
            $0.endedAtMs = ended
        }
    }
}
