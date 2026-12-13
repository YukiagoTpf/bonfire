import Foundation
import Testing
@testable import Bonfire

struct FleetResumeTests {
    private func cursor(_ seq: UInt64) -> Bonfire_V1_FleetCursor {
        .with { $0.seq = seq; $0.epoch = "checkpoint-\(seq)" }
    }

    @Test func reconnectAndRepair() throws {
        #expect(HubLink.clientCapabilities.contains("fleet_resume"))
        let welcome = Bonfire_V1_Welcome.with { $0.capabilities = ["fleet_resume"] }
        var sub = FleetSubscription()
        var fleet = Fleet()
        #expect(!sub.begin(welcome, fleet: fleet).hasFleetCursor)
        let initial = Bonfire_V1_FleetUpdate.with {
            $0.rev = 5
            $0.full = true
            $0.cursor = cursor(9)
            $0.projects = [.with { $0.id = "p" }]
            $0.spaces = [.with { $0.hubID = "relay" }]
        }
        #expect(sub.receive(initial, fleet: fleet) == .apply)
        fleet = fleet.applying(initial)
        let bytes: Data = try fleet.toUpdate().serializedBytes()
        let disk = try Bonfire_V1_FleetUpdate(serializedBytes: bytes)
        let old = Fleet.cached(disk, writtenBy: "1", current: 2)
        #expect(!sub.begin(welcome, fleet: old).hasFleetCursor)
        fleet = Fleet.cached(disk, writtenBy: "2", current: 2)
        let request = sub.begin(welcome, fleet: fleet)
        #expect(request.fleetCursor == cursor(9) && request.since == 0)
        let gap = Bonfire_V1_FleetUpdate.with {
            $0.afterCursor = cursor(10)
            $0.cursor = cursor(11)
            $0.deleted = [.with { $0.kind = "project"; $0.key = "p" }]
        }
        #expect(sub.receive(gap, fleet: fleet) == .resubscribe)
        #expect(sub.request(fleet).fleetCursor == cursor(9))
        #expect(sub.receive(gap, fleet: fleet) == .ignore)
        #expect(fleet.projects["p"] != nil)
        let catchUp = Bonfire_V1_FleetUpdate.with {
            $0.rev = 7
            $0.afterCursor = cursor(9)
            $0.cursor = cursor(11)
            $0.replaceSpaces = true
            $0.replay = [
                .with { $0.deleted = gap.deleted },
                .with { $0.projects = [.with { $0.id = "p"; $0.name = "new" }] },
            ]
        }
        #expect(sub.receive(catchUp, fleet: fleet) == .apply)
        fleet = fleet.applying(catchUp)
        #expect(fleet.projects["p"]?.name == "new" && fleet.linkedSpaces.isEmpty)
        #expect(fleet.cursor == cursor(11) && !sub.waiting)
        var fork = gap
        fork.afterCursor = cursor(11)
        fork.afterCursor.epoch = "other"
        #expect(sub.receive(fork, fleet: fleet) == .resubscribe)
        let reset = Bonfire_V1_FleetUpdate.with { $0.cursor = cursor(2); $0.full = true; $0.rev = 1 }
        #expect(sub.receive(reset, fleet: fleet) == .apply)
        fleet = fleet.applying(reset)
        #expect(fleet.projects.isEmpty && fleet.cursor == cursor(2) && fleet.rev == 1)
        let legacy = sub.begin(.init(), fleet: fleet)
        #expect(legacy.since == 1 && !legacy.hasFleetCursor)
        let update = Bonfire_V1_FleetUpdate.with { $0.rev = 3 }
        #expect(sub.receive(update, fleet: fleet) == .apply)
        #expect(fleet.applying(update).cursor == nil)
    }

    @Test func orderedReplayMatchesReplacement() throws {
        var seed: UInt64 = 7
        var expected: [String: HubTask] = [:]
        var batches: [Bonfire_V1_FleetUpdate] = []
        for i in 1...128 {
            seed = seed &* 6364136223846793005 &+ 1
            let id = String((seed >> 32) % 8)
            var u = Bonfire_V1_FleetUpdate()
            u.rev = UInt64(i)
            if seed % 3 == 0 {
                expected[id] = nil
                u.deleted = [.with { $0.kind = "task"; $0.key = id }]
            } else {
                let task = HubTask.with { $0.id = id; $0.goal = String(i) }
                expected[id] = task
                u.tasks = [task]
            }
            batches.append(u)
        }
        let delta = Bonfire_V1_FleetUpdate.with {
            $0.afterCursor = cursor(0)
            $0.cursor = cursor(128)
            $0.rev = 128
            $0.replay = batches
        }
        let full = Bonfire_V1_FleetUpdate.with {
            $0.full = true
            $0.rev = delta.rev
            $0.cursor = delta.cursor
            $0.tasks = Array(expected.values)
        }
        let bytes: Data = try delta.serializedBytes()
        let base = Fleet().applying(.with { $0.full = true; $0.cursor = cursor(0) })
        #expect(base.applying(try .init(serializedBytes: bytes)) == Fleet().applying(full))
    }
}
