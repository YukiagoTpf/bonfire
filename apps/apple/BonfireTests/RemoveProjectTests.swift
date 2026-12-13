import Foundation
import Testing
@testable import Bonfire

@MainActor
struct RemoveProjectTests {
    private func makeAccount(id: String = "h1", role: String = "owner") -> HubAccount {
        HubAccount(
            url: "https://hub.example.com",
            hubId: id,
            hubName: "Home",
            deviceId: "dev-1",
            role: role,
            token: "tok",
            pin: nil
        )
    }

    private func makeProject(
        id: String,
        name: String,
        machine: String = "m1",
        env: String = "native",
        dir: String
    ) -> HubProject {
        .with {
            $0.id = id
            $0.name = name
            $0.keys = ["dir:\(machine):\(env):\(dir)"]
            $0.locations = [.with { $0.machineID = machine; $0.envID = env; $0.dir = dir }]
        }
    }

    private func makeSession(
        id: String,
        machine: String = "m1",
        env: String = "native",
        cwd: String,
        projectId: String,
        role: Bonfire_V1_SessionRole = .unspecified
    ) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = machine; $0.envID = env; $0.sessionID = id }
            $0.cwd = cwd
            $0.projectID = projectId
            $0.role = role
            $0.state = .idle
            $0.hostStatus = .idle
            $0.updatedAtMs = 100
        }
    }

    // MARK: - Capability announcement & gating

    @Test func clientHelloAnnouncesRemoveProjectCapability() {
        #expect(HubLink.clientCapabilities.contains("remove_project"))
    }

    @Test func capabilityGatingRequiresOnlineOwnerCapAndCanonicalProject() {
        #expect(ProjectRemoval.canRemove(isOnline: true, role: "owner", capabilities: ["ledger", "remove_project"], isCanonical: true))
        #expect(!ProjectRemoval.canRemove(isOnline: false, role: "owner", capabilities: ["ledger", "remove_project"], isCanonical: true))
        #expect(!ProjectRemoval.canRemove(isOnline: true, role: "limited", capabilities: ["ledger", "remove_project"], isCanonical: true))
        #expect(!ProjectRemoval.canRemove(isOnline: true, role: "readonly", capabilities: ["ledger", "remove_project"], isCanonical: true))
        #expect(!ProjectRemoval.canRemove(isOnline: true, role: "owner", capabilities: ["ledger"], isCanonical: true))
        #expect(!ProjectRemoval.canRemove(isOnline: true, role: "owner", capabilities: [], isCanonical: true))
        #expect(!ProjectRemoval.canRemove(isOnline: true, role: "owner", capabilities: ["ledger", "remove_project"], isCanonical: false))

        let hp = makeProject(id: "p1", name: "bonfire", dir: "/home/me/bonfire")
        var fleet = Fleet()
        fleet.projects[hp.id] = hp

        let canonical = Project(name: "bonfire", sessions: [], hubId: "h1", projectId: hp.id, hubProject: hp)
        let legacy = Project(name: "bonfire", sessions: [], hubId: "h1", projectId: nil, hubProject: nil)

        let ownerHubs = Hubs(testHubs: [(makeAccount(id: "h1", role: "owner"), fleet, true, false, nil)])
        #expect(ownerHubs.canRemoveProject(canonical) == true)
        #expect(ownerHubs.canRemoveProject(legacy) == false)

        let limitedHubs = Hubs(testHubs: [(makeAccount(id: "h1", role: "limited"), fleet, true, false, nil)])
        #expect(limitedHubs.canRemoveProject(canonical) == false)

        let offlineHubs = Hubs(testHubs: [(makeAccount(id: "h1", role: "owner"), fleet, true, true, nil)])
        #expect(offlineHubs.canRemoveProject(canonical) == false)
    }

    // MARK: - Request, re-homing, error mapping, and demo restore

    @Test func removeProjectSendsRequestRehomesSessionsAndMapsErrors() async {
        let parent = makeProject(id: "p-root", name: "mono", dir: "/home/me/mono")
        let child = makeProject(id: "p-sub", name: "api", dir: "/home/me/mono/apps/api")
        let sibling = makeProject(id: "p-other", name: "other", dir: "/home/me/other")

        var fleet = Fleet()
        fleet.projects = [parent.id: parent, child.id: child, sibling.id: sibling]
        fleet.sessions = [
            "m1/native/s-sub": makeSession(id: "s-sub", cwd: "/home/me/mono/apps/api/src", projectId: child.id),
            "m1/native/s-other": makeSession(id: "s-other", cwd: "/home/me/other", projectId: sibling.id),
            "m1/native/fk": makeSession(id: "fk", cwd: "/home/me/mono/apps/api", projectId: "", role: .fireKeeper),
        ]
        fleet.tasks["t1"] = .with { $0.id = "t1"; $0.projectID = child.id; $0.goal = "Keep task" }

        let hubs = Hubs(testHubs: [(makeAccount(id: "h1", role: "owner"), fleet, false, false, nil)])

        // Failure leaves fleet untouched and maps expected error lines.
        let notFound = await hubs.removeProjectResult("h1", projectId: child.id) { _, _, _ in
            throw HubError(code: "not_found", message: "missing")
        }
        #expect(notFound.error == "没移除成：这个项目已经不在了")
        #expect(notFound.maybeDone == false)
        #expect(hubs.hub("h1")?.fleet.projects[child.id] != nil)

        let timeout = await hubs.removeProjectResult("h1", projectId: child.id) { _, _, _ in
            throw HubError(code: "timeout", message: "timed out", inFlight: true)
        }
        #expect(timeout.error == "可能已经移除了，请看看项目列表")
        #expect(timeout.maybeDone == true)

        #expect(ProjectRemoval.errorMessage(HubError(code: "forbidden", message: "no")) == ("没移除成：只有 owner 设备能移除项目", false))
        #expect(ProjectRemoval.errorMessage(HubError(code: "disconnected", message: "lost")) == ("没移除成：没连上 Firelink", false))
        #expect(ProjectRemoval.errorMessage(HubError(code: "unsupported", message: "old")) == ("没移除成：这个 Firelink 还不支持移除项目", false))

        // Success sends RemoveProject{projectID}, removes child, re-homes s-sub to deepest remaining project (p-root),
        // leaves tasks intact.
        var sent: [Envelope] = []
        let ok = await hubs.removeProjectResult("h1", projectId: child.id) { _, env, _ in
            sent.append(env)
            return Envelope.with { $0.ok = .init() }
        }
        #expect(ok.error == nil)
        #expect(ok.maybeDone == false)
        #expect(sent.last?.removeProject.projectID == child.id)
        #expect(hubs.hub("h1")?.fleet.projects[child.id] == nil)
        #expect(hubs.hub("h1")?.fleet.sessions["m1/native/s-sub"]?.projectID == parent.id)
        #expect(hubs.hub("h1")?.fleet.tasks["t1"]?.projectID == child.id)

        // Removing the remaining parent project turns s-sub into solo (empty projectID).
        let ok2 = await hubs.removeProjectResult("h1", projectId: parent.id) { _, _, _ in
            Envelope.with { $0.ok = .init() }
        }
        #expect(ok2.error == nil)
        #expect(hubs.hub("h1")?.fleet.sessions["m1/native/s-sub"]?.projectID == "")
    }

    @Test func demoHubRemovesProjectAndRestoresOnReAddWithTasksAndLedger() async {
        let fleet = DemoFleet.h()
        let hubs = Hubs(testHubs: [(makeAccount(id: "demo", role: "owner"), fleet, true, false, nil)])
        let hub = hubs.hub("demo")!
        let beforeTaskCount = hub.fleet.tasks.values.filter { $0.projectID == "proj-quiz" }.count
        #expect(beforeTaskCount > 0)
        #expect(!hub.demoLedger.notes(projectId: "proj-quiz").isEmpty)

        // Remove quiz-plugin in demo mode.
        let err = await hubs.removeProject("demo", projectId: "proj-quiz")
        #expect(err == nil)
        #expect(hub.fleet.projects["proj-quiz"] == nil)
        #expect(hub.fleet.sessions.values.allSatisfy { $0.projectID != "proj-quiz" })
        // Tasks and ledger remain preserved for restoration.
        #expect(hub.fleet.tasks.values.filter { $0.projectID == "proj-quiz" }.count == beforeTaskCount)
        #expect(!hub.demoLedger.notes(projectId: "proj-quiz").isEmpty)

        // Re-adding the same folder restores the original project id and re-attaches its sessions.
        let added = await hubs.addProject("demo", machineId: "my-mac", envId: "native", dir: "/home/me/quiz-plugin")
        #expect(added.error == nil)
        #expect(added.project?.id == "proj-quiz")
        #expect(hub.fleet.projects["proj-quiz"] != nil)
        #expect(hub.fleet.sessions.values.contains { $0.projectID == "proj-quiz" })
    }

    @Test func confirmationCopyMatchesSpec() {
        #expect(ProjectRemoval.confirmTitle(projectName: "bonfire") == "移除项目「bonfire」？")
        #expect(ProjectRemoval.confirmTitle(projectName: "") == "移除项目「其它」？")
        #expect(ProjectRemoval.confirmMessage == "只从列表里拿掉，文件夹不动。会话会归到上一级项目或「其他会话」；任务和账本保留，再添加这个文件夹就会回来。")
    }

    // MARK: - Navigation back when showing removed project

    @Test func navigatorAndPadMemoryNavigateBackOnlyForRemovedProject() {
        let rBonfireSessions = Route.project("bonfire", hubId: "h1", projectId: "proj-bonfire", tab: .sessions)
        let rBonfireLog = Route.project("bonfire", hubId: "h1", projectId: "proj-bonfire", tab: .log)
        let rSameNameOtherId = Route.project("bonfire", hubId: "h1", projectId: "proj-bonfire-2", tab: .sessions)
        let rOtherHub = Route.project("bonfire", hubId: "h2", projectId: "proj-bonfire", tab: .sessions)
        let rMachine = Route.machine(hub: "h1", machine: "m1")

        #expect(rBonfireSessions.matchesProject(hubId: "h1", projectId: "proj-bonfire", name: "bonfire"))
        #expect(rBonfireLog.matchesProject(hubId: "h1", projectId: "proj-bonfire", name: "bonfire"))
        #expect(!rSameNameOtherId.matchesProject(hubId: "h1", projectId: "proj-bonfire", name: "bonfire"))
        #expect(!rOtherHub.matchesProject(hubId: "h1", projectId: "proj-bonfire", name: "bonfire"))
        #expect(!rMachine.matchesProject(hubId: "h1", projectId: "proj-bonfire", name: "bonfire"))

        let nav = Navigator()
        nav.path = [rMachine, rSameNameOtherId, rBonfireSessions, rBonfireLog]
        nav.detail = rBonfireSessions
        nav.closeProject(hubId: "h1", projectId: "proj-bonfire", name: "bonfire")

        #expect(nav.detail == nil)
        #expect(nav.path == [rMachine, rSameNameOtherId])
        #expect(nav.lastClosedProject?.token == 1)
        #expect(nav.lastClosedProject?.projectId == "proj-bonfire")

        // iPad SpaceViewMemory resets matching project destination to .fireKeeper while preserving other spaces/projects.
        let mem = SpaceViewMemory()
        mem.setPadDestination(.project(name: "bonfire", hubId: "h1", projectId: "proj-bonfire", tab: .sessions), for: "h1")
        mem.setPadDestination(.project(name: "bonfire", hubId: "h2", projectId: "proj-bonfire", tab: .sessions), for: "h2")
        mem.navigator(for: "h1").path = [rBonfireSessions, rBonfireLog]

        mem.didRemoveProject(hubId: "h1", projectId: "proj-bonfire", name: "bonfire")
        #expect(mem.padDestination(for: "h1") == .fireKeeper)
        #expect(mem.navigator(for: "h1").path.isEmpty)
        #expect(mem.padDestination(for: "h2") == .project(name: "bonfire", hubId: "h2", projectId: "proj-bonfire", tab: .sessions))
    }

    @Test func removedProjectRouteDoesNotFallBackToSameName() {
        let other = Project(name: "app", sessions: [], hubId: "h1", projectId: "proj-other",
                            hubProject: makeProject(id: "proj-other", name: "app", dir: "/home/me/other/app"))
        let gone = HProjectPage.resolve([other], name: "app", projectId: "proj-removed", hubId: "h1")
        #expect(gone.projectId == "proj-removed")
        #expect(gone.hubProject == nil)
        #expect(gone.sessions.isEmpty)
        let legacy = HProjectPage.resolve([other], name: "app", projectId: nil, hubId: "h1")
        #expect(legacy.projectId == "proj-other")
    }

    @Test func hubsResolutionDoesNotFallBackByNameAfterRemovalAndNavigatesBack() async {
        let first = makeProject(id: "proj-1", name: "bonfire", dir: "/home/me/work/bonfire")
        let second = makeProject(id: "proj-2", name: "bonfire", dir: "/home/me/personal/bonfire")
        var fleet = Fleet()
        fleet.projects = [first.id: first, second.id: second]

        let hubs = Hubs(testHubs: [(makeAccount(id: "h1", role: "owner"), fleet, true, false, nil)])
        #expect(hubs.resolveCanonicalProject(hubId: "h1", projectId: first.id, name: "bonfire")?.project.id == first.id)
        #expect(hubs.resolveCanonicalProject(hubId: nil, projectId: first.id, name: "bonfire")?.project.id == first.id)

        let nav = Navigator()
        let rRemoved = Route.project("bonfire", hubId: "h1", projectId: first.id, tab: .sessions)
        let rRemovedLog = Route.project("bonfire", hubId: "h1", projectId: first.id, tab: .log)
        let rSecond = Route.project("bonfire", hubId: "h1", projectId: second.id, tab: .sessions)
        nav.path = [rSecond, rRemoved, rRemovedLog]

        // Before removal, explicit route still exists and does not close.
        #expect(!HProjectPage.closeIfMissing(hubs: hubs, hubId: "h1", projectId: first.id, name: "bonfire", nav: nav))
        #expect(nav.path == [rSecond, rRemoved, rRemovedLog])

        // Remove proj-1 while proj-2 with the exact same name remains.
        let err = await hubs.removeProject("h1", projectId: first.id)
        #expect(err == nil)

        // Hubs.resolveCanonicalProject and resolveProjectRoute must NOT resolve proj-1 to proj-2.
        #expect(hubs.resolveCanonicalProject(hubId: "h1", projectId: first.id, name: "bonfire") == nil)
        #expect(hubs.resolveCanonicalProject(hubId: nil, projectId: first.id, name: "bonfire") == nil)
        #expect(hubs.resolveCanonicalProject(hubId: "h1", projectId: nil, name: "bonfire")?.project.id == second.id)

        if case .missingExplicit(let missingHub, let missingId) = hubs.resolveProjectRoute(hubId: "h1", projectId: first.id, name: "bonfire") {
            #expect(missingHub == "h1")
            #expect(missingId == first.id)
        } else {
            Issue.record("Expected .missingExplicit for removed explicit project ID even when same-named proj-2 exists")
        }

        // HProjectPage disappearance handling navigates back only for proj-1, keeping proj-2 open.
        #expect(HProjectPage.closeIfMissing(hubs: hubs, hubId: "h1", projectId: first.id, name: "bonfire", nav: nav))
        #expect(nav.path == [rSecond])
        #expect(nav.lastClosedProject?.projectId == first.id)
        #expect(nav.lastClosedProject?.hubId == "h1")
    }
}
