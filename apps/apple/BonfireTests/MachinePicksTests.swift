import Foundation
import Testing
@testable import Bonfire

struct MachinePicksTests {
    private func makeFleet(
        machines: [(id: String, name: String, online: Bool)] = [
            ("m1", "my-mac", true), ("m2", "my-pc", true), ("m3", "offline-box", false),
        ],
        envs: [(machine: String, env: String, hostKind: String, status: Bonfire_V1_EnvStatus, caps: [String])] = [
            ("m1", "native", "herdr", .online, []),
            ("m1", "runtime", "runtime", .online, ["start", "folders"]),
            ("m2", "native", "herdr", .online, []),
            ("m3", "runtime", "runtime", .online, ["start"]),
        ]
    ) -> Fleet {
        var fleet = Fleet()
        for m in machines {
            fleet.machines[m.id] = .with {
                $0.machineID = m.id
                $0.name = m.name
                $0.online = m.online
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
        return fleet
    }

    @Test func startPicksAreMachineRowsOnRuntimePlusPluginRows() {
        var fleet = makeFleet()
        fleet.envs["m1/plugin"] = .with {
            $0.machineID = "m1"; $0.envID = "plugin"; $0.hostKind = "plugin"
            $0.status = .online; $0.caps = ["start"]; $0.name = "PluginX"
        }
        // A live plugin reports its own host kind and a "plugin:<name>" id
        // (review #3); it must still be offered even though hostKind != "plugin".
        fleet.envs["m2/plugin:echo"] = .with {
            $0.machineID = "m2"; $0.envID = "plugin:echo"; $0.hostKind = "echo"
            $0.status = .online; $0.caps = ["start"]; $0.name = "Echo"
        }

        #expect(MachinePicks.startPicks(hubId: "h", isHubOnline: false, role: "owner", fleet: fleet).isEmpty)
        #expect(MachinePicks.startPicks(hubId: "h", isHubOnline: true, role: "guest", fleet: fleet).isEmpty)

        let picks = MachinePicks.startPicks(hubId: "h", isHubOnline: true, role: "owner", fleet: fleet)
        // Online machines only: m3 (offline) is absent.
        let machineRows = picks.filter { !$0.isPlugin }
        #expect(machineRows.map(\.machineId) == ["m1", "m2"])

        let m1 = machineRows.first { $0.machineId == "m1" }
        #expect(m1?.available == true)
        #expect(m1?.envId == "runtime")
        #expect(m1?.label == "my-mac")
        #expect(m1?.missingRuntime == false)

        let m2 = machineRows.first { $0.machineId == "m2" }
        #expect(m2?.available == false)
        #expect(m2?.missingRuntime == true)
        #expect(m2?.envId == "")
        #expect(m2?.label == "my-pc")

        // The herdr native env is never a start target.
        #expect(!picks.contains { $0.envId == "native" })

        // Plugin envs stay selectable as their own rows, including the live
        // custom-host-kind plugin (review #3).
        let plugins = picks.filter { $0.isPlugin }
        #expect(plugins.map(\.envId).sorted() == ["plugin", "plugin:echo"])
        let placeholder = plugins.first { $0.envId == "plugin" }
        #expect(placeholder?.label == "my-mac · PluginX")
        #expect(placeholder?.available == true)
        let live = plugins.first { $0.envId == "plugin:echo" }
        #expect(live?.label == "my-pc · Echo")
        #expect(live?.available == true)
    }

    @Test func addProjectPicksRequireFoldersCapAndAddProjectCapability() {
        var fleet = makeFleet(envs: [
            ("m1", "native", "herdr", .online, ["folders"]),
            ("m1", "runtime", "runtime", .online, ["start", "folders"]),
            ("m2", "native", "herdr", .online, ["folders"]),
            ("m2", "runtime", "runtime", .online, ["start"]),
        ])
        fleet.envs["m1/plugin"] = .with {
            $0.machineID = "m1"; $0.envID = "plugin"; $0.hostKind = "plugin"
            $0.status = .online; $0.caps = ["folders"]; $0.name = "FolderPlugin"
        }

        #expect(MachinePicks.addProjectPicks(hubId: "h", isHubOnline: true, role: "owner",
                                            hasAddProject: false, fleet: fleet).isEmpty)

        let picks = MachinePicks.addProjectPicks(hubId: "h", isHubOnline: true, role: "owner",
                                                 hasAddProject: true, fleet: fleet)
        let m1 = picks.first { $0.machineId == "m1" && !$0.isPlugin }
        #expect(m1?.available == true)
        #expect(m1?.envId == "runtime")

        // m2 has a runtime but it lacks the folders cap: disabled R3 row.
        let m2 = picks.first { $0.machineId == "m2" && !$0.isPlugin }
        #expect(m2?.missingRuntime == true)
        #expect(m2?.envId == "")

        let plugin = picks.first { $0.isPlugin }
        #expect(plugin?.envId == "plugin")
        #expect(plugin?.label == "my-mac · FolderPlugin")
    }

    @Test func keeperMachineChoicesProjectCandidatesToRuntimeMachines() {
        let fleet = makeFleet()
        let t1 = KeeperTarget(
            hubId: "h", machineId: "m1", envId: "native", project: "api", projectId: "p-api",
            machine: "my-mac", lastActiveMs: 300, cwd: "/home/me/api"
        )
        let t2 = KeeperTarget(
            hubId: "h", machineId: "m2", envId: "native", project: "api", projectId: "p-api",
            machine: "my-pc", lastActiveMs: 100, cwd: "/home/me/other"
        )

        let choices = KeeperMachineChoices.build(from: [t1, t2]) { _ in fleet }
        #expect(KeeperMachineChoices.projectNames(choices) == ["api"])
        let byMachine = Dictionary(uniqueKeysWithValues: choices.map { ($0.machineId, $0) })

        let m1 = byMachine["m1"]
        #expect(m1?.envId == "runtime")
        #expect(m1?.runtimeMissing == false)
        #expect(m1?.cwd == "/home/me/api")
        #expect(m1?.whereLine.contains("my-mac") == true)

        let m2 = byMachine["m2"]
        #expect(m2?.envId == "")
        #expect(m2?.runtimeMissing == true)
        #expect(m2?.whereLine.contains("runtime") == true)

        // Preselection from the machine the user came from, directory exact.
        let askPc = KeeperAsk(project: "api", at: KeeperPlace(hubId: "h", machineId: "m2",
                                                             envId: "native", cwd: "/home/me/other"))
        #expect(KeeperMachineChoices.pick(choices, askPc)?.machineId == "m2")

        let askMac = KeeperAsk(project: "api", at: KeeperPlace(hubId: "h", machineId: "m1",
                                                               envId: "native", cwd: "/home/me/api"))
        #expect(KeeperMachineChoices.pick(choices, askMac)?.envId == "runtime")

        // No ask: the most recently active choice first (t1 lastActive 300).
        #expect(KeeperMachineChoices.pick(choices, KeeperAsk(project: "api"))?.machineId == "m1")
    }

    @Test func keeperChoiceSortUsesLastActiveMsForZeroSessionCandidates() {
        // Review #12: zero-session canonical targets have no `latest` session;
        // their KeeperTarget.lastActiveMs (project creation) must drive order.
        let fleet = makeFleet(envs: [
            ("m1", "native", "herdr", .online, []),
            ("m1", "runtime", "runtime", .online, ["start"]),
            ("m2", "native", "herdr", .online, []),
            ("m2", "runtime", "runtime", .online, ["start"]),
        ])
        let old = KeeperTarget(hubId: "h", machineId: "m1", envId: "native", project: "api", projectId: "p-api",
                               machine: "my-mac", lastActiveMs: 10, cwd: "/old")
        let recent = KeeperTarget(hubId: "h", machineId: "m2", envId: "native", project: "api", projectId: "p-api",
                                  machine: "my-pc", lastActiveMs: 900, cwd: "/new")

        let choices = KeeperMachineChoices.build(from: [old, recent]) { _ in fleet }
        #expect(choices.map(\.machineId) == ["m2", "m1"])
        #expect(choices.first?.lastActiveMs == 900)
        #expect(KeeperMachineChoices.pick(choices, KeeperAsk(project: "api"))?.machineId == "m2")
    }

    @Test func preferredCwdOnlyUsesCameFromDirectoryForSameProject() {
        // Review #4: opening from project A and switching the picker to project
        // B on the same machine must not send A's directory.
        let choice = KeeperMachineChoice(
            hubId: "h", machineId: "m1", fsKey: MachineFilesystem.native, scopeLabel: "my-mac",
            project: "api", projectId: "p-api",
            envId: "runtime", cwd: "/project/choice", lastActiveMs: 1,
            keeper: nil, latest: nil, runtimeMissing: false
        )

        let sameProject = KeeperAsk(project: "api", projectId: "p-api",
                                    at: KeeperPlace(hubId: "h", machineId: "m1", envId: "native", cwd: "/project/from"))
        #expect(choice.preferredCwd(ask: sameProject) == "/project/from")

        let otherProject = KeeperAsk(project: "other",
                                     at: KeeperPlace(hubId: "h", machineId: "m1", cwd: "/project/from"))
        #expect(choice.preferredCwd(ask: otherProject) == "/project/choice")

        let otherProjectId = KeeperAsk(project: "api", projectId: "p-other",
                                        at: KeeperPlace(hubId: "h", machineId: "m1", cwd: "/project/from"))
        #expect(choice.preferredCwd(ask: otherProjectId) == "/project/choice")

        let otherMachine = KeeperAsk(project: "api", projectId: "p-api",
                                     at: KeeperPlace(hubId: "h", machineId: "m2", cwd: "/project/from"))
        #expect(choice.preferredCwd(ask: otherMachine) == "/project/choice")
    }

    // MARK: - Windows + WSL picker scopes (WSL follow-up 2026-12-08)

    private func wslFleet() -> Fleet {
        var fleet = Fleet()
        fleet.machines["win"] = .with {
            $0.machineID = "win"; $0.name = "my-pc"; $0.online = true; $0.os = "windows"
        }
        fleet.envs["win/native"] = .with {
            $0.machineID = "win"; $0.envID = "native"; $0.hostKind = "herdr"; $0.status = .online
        }
        fleet.envs["win/runtime"] = .with {
            $0.machineID = "win"; $0.envID = "runtime"; $0.hostKind = "runtime"
            $0.status = .online; $0.caps = ["start", "folders"]; $0.filesEnvID = "native"
        }
        fleet.envs["win/wsl:Ubuntu"] = .with {
            $0.machineID = "win"; $0.envID = "wsl:Ubuntu"; $0.hostKind = "herdr"; $0.status = .online
        }
        fleet.envs["win/wsl:Ubuntu:runtime"] = .with {
            $0.machineID = "win"; $0.envID = "wsl:Ubuntu:runtime"; $0.hostKind = "runtime"
            $0.status = .online; $0.caps = ["start", "folders"]; $0.filesEnvID = "wsl:Ubuntu"
        }
        return fleet
    }

    @Test func windowsWslPicksAreSeparateScopedRows() {
        var fleet = wslFleet()
        // A physical-machine plugin must appear exactly once even though the
        // Windows machine has two filesystem scopes (native + WSL) (review follow-up).
        fleet.envs["win/plugin:ops"] = .with {
            $0.machineID = "win"; $0.envID = "plugin:ops"; $0.hostKind = "ops"
            $0.status = .online; $0.caps = ["start"]; $0.name = "Ops"
        }

        let picks = MachinePicks.startPicks(hubId: "h", isHubOnline: true, role: "owner", fleet: fleet)
        let machineRows = picks.filter { !$0.isPlugin }
        #expect(machineRows.map(\.label) == ["my-pc", "my-pc · WSL"])
        let native = machineRows.first { $0.fsKey == MachineFilesystem.native }
        let wsl = machineRows.first { $0.fsKey == "wsl:Ubuntu" }
        #expect(native?.envId == "runtime" && native?.available == true)
        #expect(wsl?.envId == "wsl:Ubuntu:runtime" && wsl?.available == true)
        #expect(wsl?.id == "h|scope|win|wsl:Ubuntu")
        // No herdr env is ever a pick target.
        #expect(!picks.contains { $0.envId == "native" || $0.envId == "wsl:Ubuntu" })
        // Plugin row emitted once per physical machine, not once per scope.
        let pluginRows = picks.filter { $0.isPlugin }
        #expect(pluginRows.map(\.envId) == ["plugin:ops"])
        #expect(pluginRows.first?.label == "my-pc · Ops")

        // Add Project requires folders on each scope runtime; both advertise it.
        let addPicks = MachinePicks.addProjectPicks(hubId: "h", isHubOnline: true, role: "owner",
                                                    hasAddProject: true, fleet: fleet)
        #expect(addPicks.filter { !$0.isPlugin }.allSatisfy { $0.available })

        // A WSL runtime lacking folders makes only the WSL scope missing.
        var noFolders = fleet
        noFolders.envs["win/wsl:Ubuntu:runtime"] = .with {
            $0.machineID = "win"; $0.envID = "wsl:Ubuntu:runtime"; $0.hostKind = "runtime"
            $0.status = .online; $0.caps = ["start"]; $0.filesEnvID = "wsl:Ubuntu"
        }
        let blocked = MachinePicks.addProjectPicks(hubId: "h", isHubOnline: true, role: "owner",
                                                   hasAddProject: true, fleet: noFolders)
        let blockedWsl = blocked.first { $0.fsKey == "wsl:Ubuntu" && !$0.isPlugin }
        #expect(blockedWsl?.missingRuntime == true)
        let blockedNative = blocked.first { $0.fsKey == MachineFilesystem.native && !$0.isPlugin }
        #expect(blockedNative?.available == true)
    }

    @Test func keeperChoicesProjectWslCandidateToDistroRuntime() {
        let fleet = wslFleet()
        let tNative = KeeperTarget(
            hubId: "h", machineId: "win", envId: "native", project: "linux-app", projectId: "p-wsl",
            machine: "my-pc", lastActiveMs: 1, cwd: "C:\\Users\\me\\proj"
        )
        let tWsl = KeeperTarget(
            hubId: "h", machineId: "win", envId: "wsl:Ubuntu", project: "linux-app", projectId: "p-wsl",
            machine: "my-pc", lastActiveMs: 2, cwd: "/home/me/proj"
        )

        let choices = KeeperMachineChoices.build(from: [tNative, tWsl]) { _ in fleet }
        // Same project id but two filesystems -> two machine choices.
        #expect(choices.count == 2)
        let wslChoice = choices.first { $0.fsKey == "wsl:Ubuntu" }
        #expect(wslChoice?.scopeLabel == "my-pc · WSL")
        #expect(wslChoice?.envId == "wsl:Ubuntu:runtime")
        #expect(wslChoice?.cwd == "/home/me/proj")
        #expect(wslChoice?.whereLine.contains("my-pc · WSL") == true)
        let nativeChoice = choices.first { $0.fsKey == MachineFilesystem.native }
        #expect(nativeChoice?.envId == "runtime")
        #expect(nativeChoice?.cwd == "C:\\Users\\me\\proj")

        // Coming from the WSL location preselects the WSL scope even though the
        // project name matches both rows.
        let askWsl = KeeperAsk(project: "linux-app", projectId: "p-wsl",
                               at: KeeperPlace(hubId: "h", machineId: "win", envId: "wsl:Ubuntu", cwd: "/home/me/proj"))
        #expect(KeeperMachineChoices.pick(choices, askWsl)?.fsKey == "wsl:Ubuntu")
        #expect(KeeperMachineChoices.pick(choices, askWsl)?.envId == "wsl:Ubuntu:runtime")
    }
}
