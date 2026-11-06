import Foundation
import Testing
@testable import Bonfire

struct KeeperTargetsTests {
    private func item(_ id: String, hub: String = "home", machine: String = "mac-mini", env: String = "native",
                      project: String = "tidepool", cwd: String = "/home/me/tidepool", at: Int64,
                      role: SessionRole = .unspecified, running: Bool = true, canStart: Bool = true) -> HubSession {
        let s = SessionSummary.with {
            $0.ref = .with { $0.machineID = machine; $0.envID = env; $0.sessionID = id }
            $0.state = running ? .idle : .offline
            $0.hostStatus = running ? .idle : .notRunning
            $0.updatedAtMs = at
            $0.workspaceName = project
            $0.cwd = cwd
            $0.role = role
        }
        return HubSession(hubId: hub, session: s, machine: machine, canStart: canStart)
    }

    // The bug: two hubs, a project of the same name on each; the keeper of
    // the other hub's machine is not this one's.
    private var twoHubs: [HubSession] {
        [
            item("a", hub: "home", machine: "mac-mini", at: 1),
            item("b", hub: "work", machine: "my-pc", cwd: "/home/me/work/tidepool", at: 5),
            item("k", hub: "work", machine: "my-pc", at: 4, role: .keeper),
        ]
    }

    @Test func sameNameOnTwoHubsIsTwoPlaces() {
        let ts = KeeperTargets.build(twoHubs, steering: ["home", "work"])
        #expect(ts.map(\.id) == ["work|my-pc/native|tidepool", "home|mac-mini/native|tidepool"])
        #expect(KeeperTargets.projects(ts) == ["tidepool"])
        // The other hub's keeper is not this machine's.
        #expect(ts[1].keeper == nil)
        #expect(ts[1].whereLine == "还没有 Keeper，会在 mac-mini 上开一个")
        #expect(ts[1].cwd == "/home/me/tidepool")
        #expect(ts[0].keeper?.id == "work|my-pc/native/k")
        #expect(ts[0].whereLine == "my-pc 上的 Keeper")
    }

    @Test func fromAMachineItsPlaceIsPicked() {
        let ts = KeeperTargets.build(twoHubs, steering: ["home", "work"])
        let at = KeeperPlace(hubId: "home", machineId: "mac-mini")
        let t = KeeperTargets.pick(ts, KeeperAsk(project: "tidepool", at: at))
        #expect(t?.id == "home|mac-mini/native|tidepool")
        // Without where, the latest; the other hub's here.
        #expect(KeeperTargets.pick(ts, KeeperAsk(project: "tidepool"))?.id == "work|my-pc/native|tidepool")
        #expect(KeeperTargets.pick(ts, KeeperAsk())?.id == "work|my-pc/native|tidepool")
    }

    @Test func twoMachinesOfAHubAreTwoPlaces() {
        let ts = KeeperTargets.build([
            item("a", machine: "my-mac", at: 1),
            item("b", machine: "my-pc", at: 3),
            item("k", machine: "my-pc", at: 2, role: .keeper),
        ], steering: ["home"])
        #expect(ts.map(\.machineId) == ["my-pc", "my-mac"])
        #expect(ts[1].keeper == nil)
        #expect(ts[0].keeper?.session.ref.sessionID == "k")
        let t = KeeperTargets.pick(ts, KeeperAsk(project: "tidepool", at: KeeperPlace(hubId: "home", machineId: "my-mac")))
        #expect(t?.machineId == "my-mac" && t?.keeper == nil)
    }

    @Test func environmentsAreTwoPlacesEachWithItsKeeper() {
        let ts = KeeperTargets.build([
            item("a", env: "native", at: 1),
            item("b", env: "wsl:Ubuntu", at: 3),
            item("k", env: "native", at: 2, role: .keeper),
        ], steering: ["home"])
        #expect(ts.map(\.envId) == ["wsl:Ubuntu", "native"])
        // The machine's own keeper is not WSL's.
        #expect(ts[0].keeper == nil)
        #expect(ts[1].keeper?.session.ref.sessionID == "k")
        let at = KeeperPlace(hubId: "home", machineId: "mac-mini", envId: "native")
        #expect(KeeperTargets.pick(ts, KeeperAsk(project: "tidepool", at: at))?.envId == "native")
        // A machine without that environment: its latest.
        let other = KeeperPlace(hubId: "home", machineId: "mac-mini", envId: "plaza")
        #expect(KeeperTargets.pick(ts, KeeperAsk(project: "tidepool", at: other))?.envId == "wsl:Ubuntu")
    }

    @Test func onlyHubsThatSteerAndPlacesThatStart() {
        let ts = KeeperTargets.build([
            item("a", hub: "home", at: 1),
            item("b", hub: "old", at: 5),
            item("c", hub: "home", machine: "board", at: 6, canStart: false),
            item("d", hub: "home", project: "", cwd: "", at: 7),
        ], steering: ["home"])
        #expect(ts.map(\.id) == ["home|mac-mini/native|tidepool"])
    }

    @Test func stoppedKeepersAreNone() {
        let ts = KeeperTargets.build([
            item("a", at: 1),
            item("k", at: 2, role: .keeper, running: false),
        ], steering: ["home"])
        #expect(ts.count == 1 && ts[0].keeper == nil)
    }

    @Test func aProjectPagesKeepersAreOneAPlaceOnlyThatMachines() {
        let sessions = [
            item("k1", hub: "work", machine: "my-pc", at: 9, role: .keeper),
            item("k0", hub: "work", machine: "my-pc", at: 3, role: .keeper),
            item("k2", hub: "home", machine: "mac-mini", at: 2, role: .keeper),
            item("x", hub: "home", machine: "mac-mini", at: 8, role: .keeper, running: false),
        ]
        #expect(KeeperTargets.keepers(sessions, at: nil).map(\.session.ref.sessionID) == ["k1", "k2"])
        let at = KeeperPlace(hubId: "home", machineId: "mac-mini")
        let ks = KeeperTargets.keepers(sessions, at: at)
        // From a machine: only its keepers.
        #expect(ks.map(\.session.ref.sessionID) == ["k2"])
        #expect(KeeperTargets.has(ks, at: at))
        #expect(!KeeperTargets.has(ks, at: KeeperPlace(hubId: "home", machineId: "my-pc")))
        // Another environment of the machine: another place.
        #expect(!KeeperTargets.has(ks, at: KeeperPlace(hubId: "home", machineId: "mac-mini", envId: "wsl:Ubuntu")))
        #expect(KeeperTargets.has(ks, at: KeeperPlace(hubId: "home", machineId: "mac-mini", envId: "native")))
    }

    @Test func aMachineWithTwoEnvironmentsHasTwoKeepers() {
        let ks = KeeperTargets.keepers([
            item("k1", env: "native", at: 2, role: .keeper),
            item("k2", env: "wsl:Ubuntu", at: 3, role: .keeper),
        ], at: KeeperPlace(hubId: "home", machineId: "mac-mini", envId: "native"))
        #expect(ks.map(\.session.ref.sessionID) == ["k1", "k2"])
    }
}
