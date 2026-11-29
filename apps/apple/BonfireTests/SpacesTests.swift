import Foundation
import Testing
import UserNotifications
@testable import Bonfire

@MainActor
struct SpacesTests {
    private func makeDefaults(_ tag: String = UUID().uuidString) -> UserDefaults {
        let name = "app.bonfire.tests.spaces.\(tag)"
        let d = UserDefaults(suiteName: name)!
        d.removePersistentDomain(forName: name)
        return d
    }

    private func makeAccount(id: String, name: String, url: String = "https://hub.example.com", token: String = "tok") -> HubAccount {
        HubAccount(url: url, hubId: id, hubName: name, deviceId: "dev-\(id)", role: "owner", token: token)
    }

    private func makeSpaceFleet(machine: String, projectId: String, projectName: String,
                                sessionId: String, title: String, waiting: Bool,
                                includeFireKeeper: Bool = true) -> Fleet {
        var f = Fleet()
        f.machines[machine] = .with {
            $0.machineID = machine
            $0.name = machine
            $0.online = true
            $0.os = "darwin"
        }
        f.envs["\(machine)/native"] = .with {
            $0.machineID = machine
            $0.envID = "native"
            $0.hostKind = "herdr"
            $0.status = .online
        }
        f.projects[projectId] = .with {
            $0.id = projectId
            $0.name = projectName
            $0.locations = [.with { $0.machineID = machine; $0.envID = "native"; $0.dir = "/home/me/\(projectName)" }]
        }
        let sRef = SessionRef.with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = "claude:\(sessionId)" }
        f.sessions[sRef.key] = .with {
            $0.ref = sRef
            $0.agent = "claude"
            $0.title = title
            $0.cwd = "/home/me/\(projectName)"
            $0.workspaceName = projectName
            $0.projectID = projectId
            $0.role = .leader
            $0.state = waiting ? .needsYou : .working
            $0.attention = waiting ? .waitingOnYou : .running
            $0.hostStatus = .idle
            $0.pendingInteractions = waiting ? 1 : 0
            $0.updatedAtMs = 1_700_000_000_000
        }
        if includeFireKeeper {
            let fkRef = SessionRef.with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = "claude:fire-keeper" }
            f.sessions[fkRef.key] = .with {
                $0.ref = fkRef
                $0.agent = "claude"
                $0.title = "Fire Keeper"
                $0.cwd = "/home/me"
                $0.role = .fireKeeper
                $0.state = .idle
                $0.attention = .quiet
                $0.hostStatus = .idle
                $0.updatedAtMs = 1_700_000_000_000
            }
        }
        return f
    }

    // MARK: - Selection, switcher visibility, and persistence

    @Test func spaceSelectionAndPersistence() {
        let suite = UUID().uuidString
        let defaults = makeDefaults(suite)
        let a1 = makeAccount(id: "personal", name: "个人", url: "https://personal.example.com")
        let a2 = makeAccount(id: "company", name: "公司", url: "https://company.example.com")
        let f1 = makeSpaceFleet(machine: "my-mac", projectId: "p1", projectName: "bonfire", sessionId: "s1", title: "个人任务", waiting: false)
        let f2 = makeSpaceFleet(machine: "work-mac", projectId: "c1", projectName: "bonfire", sessionId: "s2", title: "公司任务", waiting: true)

        let hubs1 = Hubs(testHubs: [(a1, f1, true, false, nil), (a2, f2, true, false, nil)], defaults: defaults)
        #expect(hubs1.activeHub?.id == "personal")
        #expect(SpaceRules.shouldShowSwitcher(hubCount: hubs1.hubs.count))
        #expect(!SpaceRules.shouldShowSwitcher(hubCount: 1))

        hubs1.selectSpace("company")
        #expect(hubs1.activeHub?.id == "company")

        // Custom appearance persists too.
        let custom = SpaceAppearance(symbol: "briefcase", colorName: "teal")
        hubs1.setAppearance(custom, for: "company")

        // Reloading with the same defaults restores active space and appearance.
        let hubs2 = Hubs(testHubs: [(a1, f1, true, false, nil), (a2, f2, true, false, nil)], defaults: defaults)
        #expect(hubs2.activeHub?.id == "company")
        #expect(hubs2.appearance(for: hubs2.hub("company")!) == custom)

        // Unknown space id is ignored.
        hubs2.selectSpace("missing")
        #expect(hubs2.activeHub?.id == "company")

        // If the persisted space is no longer paired, falls back to the first hub.
        let hubs3 = Hubs(testHubs: [(a1, f1, true, false, nil)], defaults: defaults)
        #expect(hubs3.activeHub?.id == "personal")
    }

    // MARK: - Strict per-space isolation (same project name stays separate)

    @Test func twoHubsWithSameProjectNameStaySeparate() {
        let defaults = makeDefaults()
        let personal = makeAccount(id: "personal", name: "个人")
        let company = makeAccount(id: "company", name: "公司")
        let fPersonal = makeSpaceFleet(machine: "my-mac", projectId: "proj-p", projectName: "bonfire",
                                       sessionId: "p-lead", title: "个人布局调整", waiting: false)
        let fCompany = makeSpaceFleet(machine: "work-mac", projectId: "proj-c", projectName: "bonfire",
                                      sessionId: "c-lead", title: "公司网关发布", waiting: true)

        let hubs = Hubs(testHubs: [(personal, fPersonal, true, false, nil), (company, fCompany, true, false, nil)], defaults: defaults)

        // Personal space sees only personal's bonfire project, sessions, Fire Keeper, and machines.
        let pProjects = hubs.projects(hubId: "personal")
        #expect(pProjects.count == 1)
        #expect(pProjects[0].name == "bonfire")
        #expect(pProjects[0].projectId == "proj-p")
        #expect(pProjects[0].sessions.map(\.session.title) == ["个人布局调整"])
        #expect(HHome(hubs.listed(hubId: "personal")).asking == 0)
        #expect(hubs.fireKeeper(in: "personal")?.0.id == "personal")

        // Company space sees only company's bonfire project, sessions, Fire Keeper, and machines.
        let cProjects = hubs.projects(hubId: "company")
        #expect(cProjects.count == 1)
        #expect(cProjects[0].name == "bonfire")
        #expect(cProjects[0].projectId == "proj-c")
        #expect(cProjects[0].sessions.map(\.session.title) == ["公司网关发布"])
        #expect(HHome(hubs.listed(hubId: "company")).asking == 1)
        #expect(hubs.fireKeeper(in: "company")?.0.id == "company")

        // Canonical lookup by name with hubId never leaks across spaces.
        let resolvedPersonal = hubs.resolveCanonicalProject(hubId: "personal", projectId: nil, name: "bonfire")
        let resolvedCompany = hubs.resolveCanonicalProject(hubId: "company", projectId: nil, name: "bonfire")
        #expect(resolvedPersonal?.project.id == "proj-p")
        #expect(resolvedCompany?.project.id == "proj-c")

        // Space-scoped search never returns the other space's sessions or machines.
        let pSearch = SpaceRules.search(
            query: "公司",
            projects: pProjects,
            sessions: hubs.listed(hubId: "personal"),
            machines: hubs.machines(hubs.hub("personal")!, hubs.hub("personal")!.fleet)
        )
        #expect(pSearch.isEmpty)
        let cSearch = SpaceRules.search(
            query: "公司",
            projects: cProjects,
            sessions: hubs.listed(hubId: "company"),
            machines: hubs.machines(hubs.hub("company")!, hubs.hub("company")!.fleet)
        )
        #expect(cSearch.sessions.count == 1)
        #expect(cSearch.sessions[0].hubId == "company")
    }

    // MARK: - Red dot sources (own fleet when connected, LinkedSpace when disconnected)

    @Test func redDotSourcesDirectAndLinkedSpace() {
        let defaults = makeDefaults()
        let personalAcc = makeAccount(id: "personal", name: "个人")
        let companyAcc = makeAccount(id: "company", name: "公司")

        // Case 1: Company is connected with a waiting session -> red dot from own fleet.
        let fPersonal = makeSpaceFleet(machine: "my-mac", projectId: "p1", projectName: "home", sessionId: "s1", title: "记笔记", waiting: false)
        let fCompanyWaiting = makeSpaceFleet(machine: "work-mac", projectId: "c1", projectName: "billing", sessionId: "s2", title: "对账", waiting: true)
        let hubs1 = Hubs(testHubs: [(personalAcc, fPersonal, true, false, nil), (companyAcc, fCompanyWaiting, true, false, nil)], defaults: defaults)
        #expect(SpaceRules.hasWaiting(hub: hubs1.hub("company")!, hubs: hubs1))
        #expect(!SpaceRules.hasWaiting(hub: hubs1.hub("personal")!, hubs: hubs1))

        // Case 2: Company is connected with ZERO waiting, even if Personal has a stale LinkedSpace count -> own fleet wins (no dot).
        var fPersonalStaleLink = fPersonal
        fPersonalStaleLink.linkedSpaces["company"] = LinkedSpace(hubId: "company", name: "公司", relay: true, waitingCount: 3)
        let fCompanyQuiet = makeSpaceFleet(machine: "work-mac", projectId: "c1", projectName: "billing", sessionId: "s2", title: "对账", waiting: false)
        let hubs2 = Hubs(testHubs: [(personalAcc, fPersonalStaleLink, true, false, nil), (companyAcc, fCompanyQuiet, true, false, nil)], defaults: defaults)
        #expect(!SpaceRules.hasWaiting(hub: hubs2.hub("company")!, hubs: hubs2))

        // Case 3: Company is disconnected, Personal is connected and advertises LinkedSpace(waitingCount: 2) -> red dot ON!
        var fPersonalRelay = fPersonal
        fPersonalRelay.linkedSpaces["company"] = LinkedSpace(hubId: "company", name: "公司", relay: true, waitingCount: 2)
        let hubs3 = Hubs(testHubs: [(personalAcc, fPersonalRelay, true, false, nil), (companyAcc, fCompanyQuiet, true, true, nil)], defaults: defaults)
        #expect(SpaceRules.hasWaiting(hub: hubs3.hub("company")!, hubs: hubs3))

        // Case 4: Company disconnected and LinkedSpace has 0 waiting -> red dot OFF.
        var fPersonalZero = fPersonal
        fPersonalZero.linkedSpaces["company"] = LinkedSpace(hubId: "company", name: "公司", relay: true, waitingCount: 0)
        let hubs4 = Hubs(testHubs: [(personalAcc, fPersonalZero, true, false, nil), (companyAcc, fCompanyWaiting, true, true, nil)], defaults: defaults)
        #expect(!SpaceRules.hasWaiting(hub: hubs4.hub("company")!, hubs: hubs4))
    }

    // MARK: - Notification routing & space-prefixed titles

    @Test func inboxHandlesSpaceSwitchLink() {
        let inbox = Inbox()
        let ok = inbox.take(URL(string: "bonfire://space/company")!)
        #expect(ok)
        #expect(inbox.spaceSwitch == "company")
    }

    @Test func pushContentPrefixesSpaceNameAndRoutesByHubId() {
        let content = UNMutableNotificationContent()
        content.title = "清理旧证书"
        PushContent.dress(content, [
            "kind": "needs_you",
            "hub_id": "company",
            "space": "公司",
            "machine": "work-mac",
            "agent": "claude",
            "ix_kind": "permission",
        ])
        #expect(content.title == "公司 · 清理旧证书")
        #expect(content.subtitle == "Claude 请求授权 · work-mac")

        // Session push carrying hub_id routes to warp with that hub_id and round-trips through Inbox.
        let warpURL = PushContent.routeURL([
            "hub_id": "company",
            "session": "work-mac/native/claude:abc",
        ])
        #expect(warpURL != nil)
        let inbox = Inbox()
        #expect(inbox.take(warpURL!))
        #expect(inbox.warp == "company|work-mac/native/claude:abc")

        // Content-free relayed push carrying only hub_id routes to bonfire://space/<hub_id>.
        let spaceURL = PushContent.routeURL([
            "kind": "space_waiting",
            "hub_id": "company",
        ])
        #expect(spaceURL?.absoluteString == "bonfire://space/company")

        // Legacy `hub` key continues working.
        #expect(PushContent.hubId(["hub": "personal"]) == "personal")
    }

    // MARK: - Unreachable status line & relay route / proxy config

    @Test func unreachableStatusBannerFormatting() {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(secondsFromGMT: 0)!
        let date = cal.date(from: DateComponents(year: 2026, month: 11, day: 29, hour: 14, minute: 15))!

        let banner = SpaceRules.unreachableBanner(
            hubId: "company", hubName: "公司", isUnreachable: true, heardAt: date, calendar: cal
        )
        #expect(banner?.text == "连不上 公司，显示的是 14:15 的缓存")

        let noDate = SpaceRules.unreachableBanner(
            hubId: "company", hubName: "公司", isUnreachable: true, heardAt: nil, calendar: cal
        )
        #expect(noDate?.text == "连不上 公司，显示的是缓存")

        let online = SpaceRules.unreachableBanner(
            hubId: "company", hubName: "公司", isUnreachable: false, heardAt: date, calendar: cal
        )
        #expect(online == nil)

        // Cached sessions stay visible in Layout H when offline, without stale red dots.
        let defaults = makeDefaults()
        let companyAcc = makeAccount(id: "company", name: "公司")
        let fCompany = makeSpaceFleet(machine: "work-mac", projectId: "c1", projectName: "billing",
                                      sessionId: "s1", title: "月末对账", waiting: true)
        let hubs = Hubs(testHubs: [(companyAcc, fCompany, true, true, date)], defaults: defaults)
        let cachedHome = HHome(hubs.listed(hubId: "company"), includeStale: true)
        #expect(cachedHome.sections.leaders.count == 1)
        #expect(cachedHome.asking == 0)
    }

    @Test func relayRouteAndProxyConfiguration() {
        let linked: [String: LinkedSpace] = [
            "company": LinkedSpace(hubId: "company", name: "公司", relay: true, waitingCount: 1, reachable: true),
        ]
        // Plaintext HTTP personal hubs are never accepted as relays.
        let plaintext = SpaceRules.relayRoute(for: "company", candidates: [
            (hubId: "personal", hubName: "个人", url: "http://personal.example.com:8080",
             deviceId: "dev-personal", token: "personal-secret-tok", pin: nil, online: true, linkedSpaces: linked),
        ])
        #expect(plaintext == nil)

        let pin = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        let route = SpaceRules.relayRoute(for: "company", candidates: [
            (hubId: "personal", hubName: "个人", url: "https://personal.example.com:8443",
             deviceId: "dev-personal", token: "personal-secret-tok", pin: pin, online: true, linkedSpaces: linked),
        ])
        #expect(route?.viaHubId == "personal")
        #expect(route?.proxyHost == "personal.example.com")
        #expect(route?.proxyPort == 8443)
        #expect(route?.proxyPin == pin)
        #expect(route?.proxyDeviceId == "dev-personal")
        #expect(route?.proxyToken == "personal-secret-tok")

        let cfg = HubLink.proxyConfiguration(for: route!)
        // Must use Network.ProxyConfiguration (outer CONNECT TLS + Basic credential),
        // never connectionProxyDictionary or httpAdditionalHeaders (which would leak
        // personal hub credentials inside the tunnel to the target space).
        #expect(cfg.proxyConfigurations.count == 1)
        #expect(cfg.connectionProxyDictionary == nil)
        let headers = cfg.httpAdditionalHeaders ?? [:]
        #expect(headers["Proxy-Authorization"] == nil)
        #expect(headers["Authorization"] == nil)
        #expect(!headers.values.contains { String(describing: $0).contains("personal-secret-tok") })

        // Unpinned (CA-signed) personal hub also builds a valid ProxyConfiguration.
        let unpinnedRoute = RelayRoute(
            viaHubId: "personal",
            viaHubName: "个人",
            proxyHost: "personal.example.com",
            proxyPort: 443,
            proxyPin: nil,
            proxyDeviceId: "dev-personal",
            proxyToken: "personal-secret-tok",
            targetSpaceId: "company"
        )
        let unpinnedCfg = HubLink.proxyConfiguration(for: unpinnedRoute)
        #expect(unpinnedCfg.proxyConfigurations.count == 1)
        #expect(unpinnedCfg.connectionProxyDictionary == nil)
        #expect(unpinnedCfg.httpAdditionalHeaders == nil)

        let transport = SpaceTransport.relay(viaHubId: "personal", viaName: "个人")
        #expect(transport.isRelayed)
        #expect(transport.accessibilityLabel == "经个人空间中转")
    }

    // MARK: - Per-space drafts and view memory isolation

    @Test func perSpaceDraftsAndViewMemoryStayIsolated() {
        let key = "my-mac/native/claude:fire-keeper"
        Drafts.save("个人草稿", at: 1000, hub: "space-test-a", session: key)
        Drafts.save("公司草稿", at: 2000, hub: "space-test-b", session: key)
        #expect(Drafts.text(hub: "space-test-a", session: key) == "个人草稿")
        #expect(Drafts.text(hub: "space-test-b", session: key) == "公司草稿")
        Drafts.forget(hub: "space-test-a")
        Drafts.forget(hub: "space-test-b")

        let mem = SpaceViewMemory()
        mem.setPage(.home, for: "personal")
        mem.setAgentsScrollOffset(320, for: "personal")
        mem.setPadDestination(.agents, for: "personal")

        #expect(mem.page(for: "personal") == .home)
        #expect(mem.page(for: "company") == .fireKeeper)
        #expect(mem.agentsScrollOffset(for: "personal") == 320)
        #expect(mem.agentsScrollOffset(for: "company") == 0)
        #expect(mem.padDestination(for: "personal") == .agents)
        #expect(mem.padDestination(for: "company") == .fireKeeper)
        #expect(mem.navigator(for: "personal") !== mem.navigator(for: "company"))
        #expect(mem.asks(for: "personal") !== mem.asks(for: "company"))
    }

    // MARK: - Plugins page scoped to active space

    @Test func pluginsHubScopesStrictlyToActiveSpace() {
        let defaults = makeDefaults()
        let personalOwner = makeAccount(id: "personal", name: "个人")
        let companyOwner = makeAccount(id: "company", name: "公司")
        let companyLimited = HubAccount(url: "https://company.example.com", hubId: "company", hubName: "公司",
                                        deviceId: "dev-company", role: "limited", token: "tok")
        let fPersonal = makeSpaceFleet(machine: "my-mac", projectId: "p1", projectName: "bonfire",
                                       sessionId: "s1", title: "个人任务", waiting: false)
        let fCompany = makeSpaceFleet(machine: "work-mac", projectId: "c1", projectName: "bonfire",
                                      sessionId: "s2", title: "公司任务", waiting: false)

        // Both spaces support plugins -> pluginHub(for:) returns only the active space, switching on selectSpace.
        let bothOwner = Hubs(testHubs: [(personalOwner, fPersonal, true, false, nil),
                                        (companyOwner, fCompany, true, false, nil)], defaults: defaults)
        #expect(bothOwner.pluginHub()?.id == "personal")
        #expect(bothOwner.pluginHub(for: "company")?.id == "company")
        bothOwner.selectSpace("company")
        #expect(bothOwner.pluginHub()?.id == "company")

        // Active space is non-owner -> pluginHub() returns nil even though the other space supports plugins.
        let mixed = Hubs(testHubs: [(personalOwner, fPersonal, true, false, nil),
                                    (companyLimited, fCompany, true, false, nil)], defaults: makeDefaults())
        #expect(mixed.pluginHub()?.id == "personal")
        mixed.selectSpace("company")
        #expect(mixed.pluginHub() == nil)
        #expect(mixed.pluginHub(for: "company") == nil)
    }
}
