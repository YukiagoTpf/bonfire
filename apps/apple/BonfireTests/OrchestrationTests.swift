import Foundation
import Testing
@testable import Bonfire

@MainActor
struct OrchestrationTests {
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
