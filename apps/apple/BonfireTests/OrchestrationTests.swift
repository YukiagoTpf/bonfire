import Foundation
import Testing
@testable import Bonfire

@MainActor
struct OrchestrationTests {
    @Test func groupedTaskAndFinish() async throws {
        let leader = SessionRef(key: "lab/runtime/leader")
        let legacy = HubTask.with { $0.leaderSessionID = leader.key }
        #expect(legacy.leaderKeys == [leader.key])
        var task = legacy
        task.leaderSessionIds = [leader.key, "lab/runtime/peer"]
        #expect(task.leaderKeys.count == 2)
        let started = try await Hub.startLeader(in: "g", request: .init(), supported: true) { request, _ in
            #expect(request.startSession.taskID == "g")
            #expect(request.startSession.role == .leader)
            return .with { $0.sessionSummary = .with { $0.taskID = "g" } }
        }
        #expect(started.taskID == "g")
        let busy = try await Hub.finish(.with { $0.taskID = "g"; $0.requestID = "check" }, supported: true) { request, _ in
            #expect(request.finish.taskID == "g")
            #expect(request.finish.requestID == "check")
            #expect(!request.finish.confirm)
            return .with { $0.finishResult = .with { $0.running = [leader] } }
        }
        #expect(busy.map(\.key) == [leader.key])
    }

    @Test func workerReferencesSurviveTransportAndFleetCache() throws {
        let worker = SessionRef(key: "lab/runtime/child")
        let original = Turn.with {
            $0.launchedWorkers = [worker]
            $0.workerNotices = [.with {
                $0.worker = worker
                $0.launchTurnID = "parent-turn"
                $0.atMs = 123
                $0.outcome = .needsYou
            }]
        }
        let turn = try Turn(serializedBytes: original.serializedData())
        #expect(turn.launchedWorkerKeys == [worker.key])
        #expect(turn.workerNotices.first?.worker.key == worker.key)
        #expect(turn.workerNotices.first?.outcome == .needsYou)
        #expect(turn.workerNotices.first?.atMs == 123)
        #expect(turn.workerNotices.first?.launchTurnID == "parent-turn")
        let fleet = Fleet().applying(.with {
            $0.sessions = [.with {
                $0.ref = SessionRef(key: "lab/runtime/leader")
                $0.waitingForWorkers = true
            }]
        })
        #expect(Fleet().applying(fleet.toUpdate()).sessions["lab/runtime/leader"]?.waitingForWorkers == true)
    }
}
