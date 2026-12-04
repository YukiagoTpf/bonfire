import Foundation
import Testing
@testable import Bonfire

struct AddProjectTests {
    private func makeFleet(
        machines: [(id: String, name: String, online: Bool)] = [("m1", "my-mac", true), ("m2", "my-pc", true)],
        envs: [(machine: String, env: String, name: String, hostKind: String, status: Bonfire_V1_EnvStatus, caps: [String])] = [],
        sessions: [SessionSummary] = [],
        projects: [HubProject] = []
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
                $0.name = e.name
                $0.hostKind = e.hostKind
                $0.status = e.status
                $0.caps = e.caps
            }
        }
        for s in sessions {
            fleet.sessions[s.ref.key] = s
        }
        for p in projects {
            fleet.projects[p.id] = p
        }
        return fleet
    }

    private func session(
        id: String,
        machine: String = "m1",
        env: String = "native",
        project: String = "acme-api",
        updatedAtMs: Int64 = 100
    ) -> SessionSummary {
        .with {
            $0.ref = .with {
                $0.machineID = machine
                $0.envID = env
                $0.sessionID = id
            }
            $0.workspaceName = project
            $0.updatedAtMs = updatedAtMs
            $0.state = .idle
            $0.hostStatus = .idle
        }
    }

    private func folderEntry(
        path: String,
        name: String,
        source: String = "scan",
        git: Bool = true,
        branch: String = "",
        remote: String = "",
        agent: String = "",
        projectID: String = ""
    ) -> Bonfire_V1_FolderEntry {
        .with {
            $0.path = path
            $0.name = name
            $0.source = source
            $0.git = git
            $0.branch = branch
            $0.remote = remote
            $0.agent = agent
            $0.projectID = projectID
        }
    }

    @Test func clientHelloAnnouncesAddProjectCapability() {
        #expect(HubLink.clientCapabilities.contains("add_project"))
    }

    @Test func eligibleAddProjectPlacesEnforcesHubRoleCapsAndSortsMRU() {
        let fleet = makeFleet(
            machines: [
                ("m1", "my-mac", true),
                ("m2", "my-pc", true),
                ("m3", "offline-box", false),
            ],
            envs: [
                ("m1", "native", "Native", "herdr", .online, ["folders"]),
                ("m1", "rt", "Docker", "runtime", .online, ["folders"]),
                ("m1", "old-herdr", "Old", "herdr", .online, []),
                ("m1", "plugin", "Plugin", "plugin", .online, []),
                ("m2", "wsl:Ubuntu", "wsl:Ubuntu", "herdr", .online, ["folders"]),
                ("m2", "down", "Down", "runtime", .offline, ["folders"]),
                ("m3", "native", "Native", "herdr", .online, ["folders"]),
            ],
            sessions: [
                session(id: "s-old", machine: "m1", env: "native", updatedAtMs: 10),
                session(id: "s-new", machine: "m2", env: "wsl:Ubuntu", updatedAtMs: 999),
            ]
        )

        #expect(eligibleAddProjectPlaces(hubId: "h", isOnline: false, role: "owner", hasAddProject: true, fleet: fleet).isEmpty)
        #expect(eligibleAddProjectPlaces(hubId: "h", isOnline: true, role: "guest", hasAddProject: true, fleet: fleet).isEmpty)
        #expect(eligibleAddProjectPlaces(hubId: "h", isOnline: true, role: "owner", hasAddProject: false, fleet: fleet).isEmpty)

        let places = eligibleAddProjectPlaces(hubId: "h", isOnline: true, role: "owner", hasAddProject: true, fleet: fleet)
        #expect(places.map { "\($0.machineId)/\($0.envId)" } == ["m2/wsl:Ubuntu", "m1/native", "m1/rt"])
        #expect(places.map(\.label) == ["my-pc · wsl:Ubuntu", "my-mac", "my-mac · Docker"])

        let filtered = eligibleAddProjectPlaces(
            hubId: "h",
            isOnline: true,
            role: "owner",
            hasAddProject: true,
            fleet: fleet,
            showsMachine: { $0 == "m1" }
        )
        #expect(filtered.map { "\($0.machineId)/\($0.envId)" } == ["m1/native", "m1/rt"])
    }

    @Test func pathDetectionAndDrilling() {
        #expect(AddProjectQuery.isPath("/Users/demo/code"))
        #expect(AddProjectQuery.isPath("~/code"))
        #expect(AddProjectQuery.isPath("\\work\\repo"))
        #expect(AddProjectQuery.isPath("C:"))
        #expect(AddProjectQuery.isPath("c:/work"))
        #expect(!AddProjectQuery.isPath(""))
        #expect(!AddProjectQuery.isPath("   "))
        #expect(!AddProjectQuery.isPath("acme-api"))
        #expect(!AddProjectQuery.isPath("web ui"))

        #expect(AddProjectQuery.drillPath("/Users/demo/code") == "/Users/demo/code/")
        #expect(AddProjectQuery.drillPath("/Users/demo/code/") == "/Users/demo/code/")
        #expect(AddProjectQuery.drillPath("C:\\work\\repo") == "C:\\work\\repo\\")
        #expect(AddProjectQuery.drillPath("D:") == "D:\\")
    }

    @Test func displayTildeGroupingRemotesAndErrors() {
        #expect(AddProjectDisplay.tildePath("/Users/demo/code/app", home: "/Users/demo/") == "~/code/app")
        #expect(AddProjectDisplay.tildePath("/Users/demo", home: "/Users/demo") == "~")
        #expect(AddProjectDisplay.tildePath("/Users/demo-other/app", home: "/Users/demo") == "/Users/demo-other/app")

        let entries = [
            folderEntry(path: "/s", name: "scan", source: "scan", branch: "main", remote: "github.com/acme/repo"),
            folderEntry(path: "/r", name: "recent", source: "recent"),
            folderEntry(path: "/w", name: "ws", source: "workspace", branch: "feat/add"),
            folderEntry(path: "/a", name: "run", source: "running", agent: "codex"),
        ]
        let groups = AddProjectDisplay.groupSuggestions(entries)
        #expect(groups.map(\.kind) == [.running, .workspace, .recent, .scan])
        #expect(groups.map(\.title) == ["在跑的 agent", "herdr 工作区", "最近", "其他检出"])
        #expect(AddProjectDisplay.groupSuggestions([folderEntry(path: "/r", name: "recent", source: "recent")]).map(\.kind) == [.recent])

        let existingProject = HubProject.with {
            $0.id = "p1"
            $0.name = "existing"
            $0.remote = "github.com/acme/existing"
        }
        let dupEntries = [
            folderEntry(path: "/1", name: "a", remote: "github.com/acme/repo"),
            folderEntry(path: "/2", name: "b", remote: "github.com/acme/repo"),
            folderEntry(path: "/3", name: "c", remote: "github.com/acme/existing"),
            folderEntry(path: "/4", name: "d", remote: "github.com/acme/unique"),
        ]
        #expect(AddProjectDisplay.duplicateRemotes(in: dupEntries, existingProjects: [existingProject]) == [
            "github.com/acme/repo",
            "github.com/acme/existing",
        ])

        #expect(AddProjectDisplay.folderSummary(folderEntry(path: "/g", name: "g", git: true, branch: "main", remote: "github.com/acme/g"))
            == "git 检出 · main · github.com/acme/g")
        #expect(AddProjectDisplay.folderSummary(folderEntry(path: "/n", name: "n", git: false))
            == "不是 git 仓库，按文件夹名建项目")

        #expect(AddProjectDisplay.errorMessage(HubError(code: "not_found", message: "missing")) == ("找不到这个文件夹", false))
        #expect(AddProjectDisplay.errorMessage(HubError(code: "forbidden", message: "denied")) == ("这台电脑的设置不允许用这个文件夹", false))
        #expect(AddProjectDisplay.errorMessage(HubError(code: "env_offline", message: "off")) == ("这台电脑现在不在线", false))
        #expect(AddProjectDisplay.errorMessage(HubError(code: "disconnected", message: "lost")) == ("没连上 Firelink", false))
        #expect(AddProjectDisplay.errorMessage(HubError(code: "unsupported", message: "no")) == ("这台电脑或 Firelink 还不支持添加项目", false))
        #expect(AddProjectDisplay.errorMessage(HubError(code: "timeout", message: "timed out")) == ("可能已经加上了，请看看项目列表", true))
        #expect(AddProjectDisplay.errorMessage(HubError(code: "busy", message: "still going", inFlight: true)) == ("可能已经加上了，请看看项目列表", true))
        #expect(AddProjectDisplay.errorMessage(HubError(code: "internal", message: "disk full")) == ("没加成：disk full", false))
    }

    @Test func sameNamedProjectsDisambiguateByMachineAndFolder() {
        let p1 = Project(
            name: "api",
            sessions: [],
            hubId: "h",
            projectId: "p1",
            hubProject: .with {
                $0.id = "p1"
                $0.name = "api"
                $0.locations = [.with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/Users/demo/work/api" }]
            }
        )
        let p2 = Project(
            name: "api",
            sessions: [],
            hubId: "h",
            projectId: "p2",
            hubProject: .with {
                $0.id = "p2"
                $0.name = "api"
                $0.locations = [.with { $0.machineID = "m2"; $0.envID = "native"; $0.dir = "/Users/demo/forks/api" }]
            }
        )
        let unique = Project(name: "docs", sessions: [])
        let fleet = makeFleet()
        #expect(AddProjectDisplay.duplicateNames(in: [p1, p2, unique]) == ["api"])
        #expect(AddProjectDisplay.disambiguator(for: p1, fleet: fleet) == "my-mac · work/api")
        #expect(AddProjectDisplay.disambiguator(for: p2, fleet: fleet) == "my-pc · forks/api")
    }

    @Test func keeperTargetsAndNewSessionSeedSupportZeroSessionCanonicalProjects() {
        let hp1 = HubProject.with {
            $0.id = "dir:m1:native:/Users/demo/work/api"
            $0.name = "api"
            $0.locations = [.with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/Users/demo/work/api" }]
        }
        let hp2 = HubProject.with {
            $0.id = "dir:m1:native:/Users/demo/forks/api"
            $0.name = "api"
            $0.locations = [.with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/Users/demo/forks/api" }]
        }
        let hpOffline = HubProject.with {
            $0.id = "dir:m2:native:/Users/demo/down"
            $0.name = "down"
            $0.locations = [.with { $0.machineID = "m2"; $0.envID = "native"; $0.dir = "/Users/demo/down" }]
        }
        let hpMulti = HubProject.with {
            $0.id = "dir:m1:native:/Users/demo/multi"
            $0.name = "multi"
            $0.locations = [
                .with { $0.machineID = "m2"; $0.envID = "native"; $0.dir = "/Users/demo/m2-off" },
                .with { $0.machineID = "m1"; $0.envID = "ro-rt"; $0.dir = "/workspace/ro" },
                .with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/Users/demo/m1-on" },
                .with { $0.machineID = "m1"; $0.envID = "rt"; $0.dir = "/workspace/rt-on" },
            ]
        }

        let p1 = Project(name: "api", sessions: [], hubId: "h", projectId: hp1.id, hubProject: hp1, locationMachines: ["my-mac"], locationDirs: ["/Users/demo/work/api"])
        let p2 = Project(name: "api", sessions: [], hubId: "h", projectId: hp2.id, hubProject: hp2, locationMachines: ["my-mac"], locationDirs: ["/Users/demo/forks/api"])
        let pOff = Project(name: "down", sessions: [], hubId: "h", projectId: hpOffline.id, hubProject: hpOffline)
        let pMulti = Project(name: "multi", sessions: [], hubId: "h", projectId: hpMulti.id, hubProject: hpMulti)

        let targets = KeeperTargets.build(
            [],
            projects: [p1, p2, pOff],
            steering: ["h"],
            canStartEnv: { _, m, _ in m == "m1" }
        )
        #expect(targets.count == 2)
        #expect(targets.allSatisfy { $0.latest == nil })
        let picked = KeeperTargets.pick(
            targets,
            KeeperAsk(
                project: "api",
                at: KeeperPlace(hubId: "h", machineId: "m1", envId: "native", cwd: "/Users/demo/forks/api")
            )
        )
        #expect(picked?.cwd == "/Users/demo/forks/api")

        let fleet = makeFleet(
            machines: [("m1", "my-mac", true), ("m2", "my-pc", true)],
            envs: [
                ("m1", "native", "Native", "herdr", .online, ["folders"]),
                ("m1", "rt", "Docker", "runtime", .online, ["start", "folders"]),
                ("m1", "ro-rt", "ReadOnly", "runtime", .online, ["folders"]),
                ("m2", "native", "Native", "herdr", .offline, ["folders"]),
            ]
        )

        #expect(newSessionSeed(pOff, fleet: fleet) == nil)
        let seed = newSessionSeed(pMulti, fleet: fleet)
        #expect(seed?.machineId == "m1")
        #expect(seed?.envId == "native")
        #expect(seed?.cwd == "/Users/demo/m1-on")
        #expect(seed?.locationCwds == [
            "h|m1/native": "/Users/demo/m1-on",
            "h|m1/rt": "/workspace/rt-on",
        ])
    }

    @Test func askKeeperSendsProjectIdForCanonicalProjects() async {
        let pidWork = "dir:m1:native:/Users/demo/work/api"
        let pidForks = "dir:m1:native:/Users/demo/forks/api"
        let pidUnique = "dir:m1:native:/Users/demo/unique"
        let fleet = makeFleet(
            machines: [("m1", "my-mac", true)],
            envs: [("m1", "native", "Native", "herdr", .online, ["folders"])],
            projects: [
                .with {
                    $0.id = pidWork
                    $0.name = "api"
                    $0.locations = [.with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/Users/demo/work/api" }]
                },
                .with {
                    $0.id = pidForks
                    $0.name = "api"
                    $0.locations = [.with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/Users/demo/forks/api" }]
                },
                .with {
                    $0.id = pidUnique
                    $0.name = "unique"
                    $0.locations = [.with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/Users/demo/unique" }]
                },
            ]
        )

        let account = HubAccount(url: "https://example.invalid", hubId: "h", hubName: "Home",
                                 deviceId: "dev-1", role: "owner", token: "tok", pin: nil)
        let hubs = Hubs(testHubs: [(account, fleet, false, false, nil)])

        var sent: [Envelope] = []
        let okReply = Envelope.with {
            $0.keeperReply = .with {
                $0.keeper = .with {
                    $0.ref = .with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = "k1" }
                }
            }
        }

        // Explicit projectId on canonical askKeeper carries project_id = 7.
        let r1 = await hubs.askKeeper(
            "h",
            project: "api",
            projectId: pidForks,
            machineId: "m1",
            envId: "native",
            cwd: "/Users/demo/forks/api",
            text: "build check"
        ) { _, env, _ in
            sent.append(env)
            return okReply
        }
        #expect((try? r1.get()) == "m1/native/k1")
        #expect(sent.last?.askKeeper.projectID == pidForks)

        // Subfolder cwd resolves deepest canonical project_id even when projectId omitted.
        _ = await hubs.askKeeper(
            "h",
            project: "api",
            machineId: "m1",
            envId: "native",
            cwd: "/Users/demo/forks/api/packages/app",
            text: "sub check"
        ) { _, env, _ in
            sent.append(env)
            return okReply
        }
        #expect(sent.last?.askKeeper.projectID == pidForks)

        // Unique canonical project name resolves without ambiguity; ambiguous name without cwd stays empty.
        _ = await hubs.askKeeper("h", project: "unique", machineId: "m1", envId: "native", cwd: "", text: "hi") { _, env, _ in
            sent.append(env)
            return okReply
        }
        #expect(sent.last?.askKeeper.projectID == pidUnique)

        _ = await hubs.askKeeper("h", project: "api", machineId: "m1", envId: "native", cwd: "", text: "hi") { _, env, _ in
            sent.append(env)
            return okReply
        }
        #expect(sent.last?.askKeeper.projectID == "")

        // Hub without ledger or canonical projects sends empty project_id.
        let legacyHubs = Hubs(testHubs: [(
            HubAccount(url: "https://example.invalid", hubId: "old", hubName: "Old",
                       deviceId: "dev-1", role: "owner", token: "tok", pin: nil),
            makeFleet(),
            false,
            false,
            nil
        )])
        _ = await legacyHubs.askKeeper("old", project: "api", machineId: "m1", envId: "native", cwd: "/work/api", text: "hi") { _, env, _ in
            sent.append(env)
            return okReply
        }
        #expect(sent.last?.askKeeper.projectID == "")
    }
}
