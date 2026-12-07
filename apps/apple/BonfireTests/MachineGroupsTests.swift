import Foundation
import Testing
@testable import Bonfire

struct MachineGroupsTests {
    private func makeFleet(
        machines: [(id: String, name: String, online: Bool, lastSeenMs: Int64)] = [
            ("m1", "my-mac", true, 0), ("m2", "my-pc", true, 0), ("m3", "offline-box", false, 0),
        ],
        envs: [(machine: String, env: String, hostKind: String, status: Bonfire_V1_EnvStatus, caps: [String])] = [
            ("m1", "native", "herdr", .online, []),
            ("m1", "runtime", "runtime", .online, ["start", "folders"]),
            ("m2", "native", "herdr", .online, []),
            ("m3", "native", "herdr", .online, []),
        ],
        sessions: [SessionSummary] = [],
        projects: [HubProject] = []
    ) -> Fleet {
        var fleet = Fleet()
        for m in machines {
            fleet.machines[m.id] = .with {
                $0.machineID = m.id
                $0.name = m.name
                $0.online = m.online
                $0.lastSeenMs = m.lastSeenMs
            }
        }
        for e in envs {
            fleet.envs["\(e.machine)/\(e.env)"] = .with {
                $0.machineID = e.machine
                $0.envID = e.env
                $0.hostKind = e.hostKind
                $0.status = e.status
                $0.caps = e.caps
            }
        }
        for s in sessions { fleet.sessions[s.ref.key] = s }
        for p in projects { fleet.projects[p.id] = p }
        return fleet
    }

    private func session(
        id: String,
        machine: String = "m1",
        env: String = "native",
        state: Bonfire_V1_SessionState = .idle,
        role: Bonfire_V1_SessionRole = .unspecified,
        updatedAtMs: Int64 = 100,
        projectID: String = ""
    ) -> SessionSummary {
        .with {
            $0.ref = .with {
                $0.machineID = machine
                $0.envID = env
                $0.sessionID = id
            }
            $0.state = state
            $0.role = role
            $0.updatedAtMs = updatedAtMs
            $0.projectID = projectID
            $0.hostStatus = .idle
        }
    }

    private func hubSession(_ s: SessionSummary, hubId: String = "h", machine: String? = nil) -> HubSession {
        HubSession(hubId: hubId, session: s, machine: machine ?? s.ref.machineID)
    }

    @Test func ordersOnlineMachinesByActivityAndOfflineLast() {
        let fleet = makeFleet(sessions: [
            session(id: "off", machine: "m3", updatedAtMs: 9999),
            session(id: "pc", machine: "m2", updatedAtMs: 500),
            session(id: "mac", machine: "m1", updatedAtMs: 100),
        ])
        let listed = fleet.sessions.values.map { hubSession($0) }

        let groups = MachineGroups.build(hubId: "h", fleet: fleet, projects: [], sessions: listed)

        #expect(groups.map(\.machineId) == ["m2", "m1", "m3"])
        #expect(groups.map(\.online) == [true, true, false])
        #expect(MachineGroups.defaultExpandedId(groups) == "h|m2")
        #expect(groups.first?.lastActiveMs == 500)
        // The offline machine's newer activity does not lift it above online ones.
        #expect(groups.last?.lastActiveMs == 9999)
    }

    @Test func filtersMachinesThroughShowsMachine() {
        let fleet = makeFleet()
        let groups = MachineGroups.build(
            hubId: "h", fleet: fleet, projects: [], sessions: [],
            showsMachine: { $0 == "m1" }
        )
        #expect(groups.map(\.machineId) == ["m1"])
    }

    @Test func resolvesRuntimeByHostKindAndLegacyEnvId() {
        let fleet = makeFleet(envs: [
            ("m1", "native", "herdr", .online, []),
            ("m1", "runtime", "runtime", .online, ["start"]),
            ("m2", "native", "herdr", .online, []),
            ("m3", "runtime", "", .online, ["start"]),
            ("m4", "custom-rt", "runtime", .online, ["start"]),
            ("m5", "runtime", "runtime", .offline, ["start"]),
        ])

        #expect(MachineGroups.runtimeEnv(in: fleet, machineId: "m1")?.envID == "runtime")
        #expect(MachineGroups.runtimeEnv(in: fleet, machineId: "m2") == nil)
        // Old fleet without host_kind: env id "runtime" is accepted.
        #expect(MachineGroups.runtimeEnv(in: fleet, machineId: "m3")?.envID == "runtime")
        // A runtime-kind env with a custom id is still the runtime.
        #expect(MachineGroups.runtimeEnv(in: fleet, machineId: "m4")?.envID == "custom-rt")
        // startableRuntime requires online + start cap.
        #expect(MachineGroups.startableRuntime(in: fleet, machineId: "m1")?.envID == "runtime")
        #expect(MachineGroups.startableRuntime(in: fleet, machineId: "m5") == nil)
        #expect(MachineGroups.startableRuntime(in: fleet, machineId: "m2") == nil)
    }

    @Test func groupsProjectsByLocationAndSessionsAndCountsWaitingAndSolo() {
        let keeper = session(id: "k1", machine: "m1", env: "runtime", state: .needsYou,
                             role: .keeper, updatedAtMs: 300, projectID: "p-api")
        let leader = session(id: "l1", machine: "m1", env: "runtime", state: .working,
                             role: .leader, updatedAtMs: 200, projectID: "p-api")
        let solo = session(id: "solo", machine: "m1", env: "native", state: .idle,
                           updatedAtMs: 150)
        let gwKeeper = session(id: "gk", machine: "m2", env: "runtime", state: .idle,
                               role: .keeper, updatedAtMs: 100, projectID: "p-gw")
        let fire = session(id: "claude:fire-keeper", machine: "m1", env: "runtime",
                           role: .fireKeeper, updatedAtMs: 1000)

        let hpApi = HubProject.with {
            $0.id = "p-api"
            $0.name = "api"
            $0.locations = [.with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/home/me/api" }]
        }
        let hpGw = HubProject.with {
            $0.id = "p-gw"
            $0.name = "gateway"
            $0.locations = [.with { $0.machineID = "m2"; $0.envID = "native"; $0.dir = "/home/me/gateway" }]
        }
        let pApi = Project(name: "api", sessions: [hubSession(keeper), hubSession(leader)],
                           hubId: "h", projectId: "p-api", hubProject: hpApi)
        let pGw = Project(name: "gateway", sessions: [hubSession(gwKeeper)],
                          hubId: "h", projectId: "p-gw", hubProject: hpGw)

        let fleet = makeFleet(sessions: [keeper, leader, solo, gwKeeper, fire],
                              projects: [hpApi, hpGw])
        let listed = fleet.sessions.values.map { hubSession($0) }
        let groups = MachineGroups.build(hubId: "h", fleet: fleet, projects: [pApi, pGw], sessions: listed)
        let byId = Dictionary(uniqueKeysWithValues: groups.map { ($0.machineId, $0) })

        let m1 = byId["m1"]
        #expect(m1?.projects.map(\.name) == ["api"])
        #expect(m1?.projectCount == 1)
        // Only the needs-you keeper counts; the working leader and the Fire
        // Keeper (above all groups) do not.
        #expect(m1?.waitingCount == 1)
        // Keeper and leader are folded into the project; only the bare solo
        // session remains in the machine's solo list.
        #expect(m1?.solo.map(\.id) == [hubSession(solo).id])
        #expect(m1?.runtimeEnvId == "runtime")

        let m2 = byId["m2"]
        #expect(m2?.projects.map(\.name) == ["gateway"])
        #expect(m2?.solo.isEmpty == true)
        #expect(m2?.waitingCount == 0)
    }

    @Test func aProjectOnTwoMachinesAppearsInBothGroups() {
        let hpMulti = HubProject.with {
            $0.id = "p-multi"
            $0.name = "multi"
            $0.locations = [
                .with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/home/me/multi" },
                .with { $0.machineID = "m2"; $0.envID = "native"; $0.dir = "/home/me/multi" },
            ]
        }
        let pMulti = Project(name: "multi", sessions: [], hubId: "h", projectId: "p-multi", hubProject: hpMulti)
        let fleet = makeFleet(projects: [hpMulti])

        let groups = MachineGroups.build(hubId: "h", fleet: fleet, projects: [pMulti], sessions: [])
        let byId = Dictionary(uniqueKeysWithValues: groups.map { ($0.machineId, $0) })
        #expect(byId["m1"]?.projects.map(\.id) == ["h|p-multi"])
        #expect(byId["m2"]?.projects.map(\.id) == ["h|p-multi"])
        // m3 has no project and no session: still a group (the View filters it).
        #expect(byId["m3"]?.projects.isEmpty == true)
    }

    @Test func projectWithoutMachinePresenceGetsFallbackGroup() {
        let fleet = makeFleet()
        let orphan = Project(name: "ghost", sessions: [], hubId: "h", projectId: "p-ghost")

        let groups = MachineGroups.build(hubId: "h", fleet: fleet, projects: [orphan], sessions: [])
        let fallback = groups.first { $0.machineId.isEmpty }
        #expect(fallback?.name == "未知电脑")
        #expect(fallback?.projects.map(\.name) == ["ghost"])
        #expect(fallback?.online == false)
    }

    @Test func expansionStorePersistsManualOverrides() {
        let suiteName = "bonfire.machine-groups.tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defaults.removePersistentDomain(forName: suiteName)
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let store = MachineGroupExpansion(defaults: defaults)
        #expect(store.isExpanded("h|m1", defaultExpanded: true) == true)
        #expect(store.isExpanded("h|m2", defaultExpanded: false) == false)

        store.toggle("h|m1", defaultExpanded: true)
        #expect(store.isExpanded("h|m1", defaultExpanded: true) == false)
        store.toggle("h|m2", defaultExpanded: false)
        #expect(store.isExpanded("h|m2", defaultExpanded: false) == true)

        // A new store instance reads the persisted overrides.
        let reopened = MachineGroupExpansion(defaults: defaults)
        #expect(reopened.isExpanded("h|m1", defaultExpanded: true) == false)
        #expect(reopened.isExpanded("h|m2", defaultExpanded: false) == true)
        // Untouched groups keep the caller default.
        #expect(reopened.isExpanded("h|m3", defaultExpanded: true) == true)

        reopened.reset()
        let afterReset = MachineGroupExpansion(defaults: defaults)
        #expect(afterReset.isExpanded("h|m1", defaultExpanded: true) == true)
    }
}
