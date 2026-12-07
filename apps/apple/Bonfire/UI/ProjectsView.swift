import SwiftUI

/// The Projects tab (docs/layout.md §3.2): finding a project or a session.
/// The pinned, the latest active, then all of them A–Z; a search over
/// projects, sessions, machines and what the app can do.
struct ProjectsView: View {
    let hubs: Hubs

    @Environment(PinnedProjects.self) private var pins
    @Environment(\.appActions) private var actions
    @Environment(Navigator.self) private var nav
    @State private var hold = FleetHold()
    @State private var query = ""
    /// R4 machine group expand/collapse overrides, persisted per group.
    @State private var expansion = MachineGroupExpansion()
    @State private var board = NoticeBoard()
    @State private var removingProject: Project?
    @State private var removingProjectId: String?
    @State private var ending: HubSession?

    var body: some View {
        let scopeId = AppLayout.current == .h ? hubs.activeHub?.id : nil
        let listed = hubs.listed(hubId: scopeId, hold.fleet)
        let projects = hubs.projects(hubId: scopeId, hold.fleet)
        let scopeHubs = scopeId.flatMap { hubs.hub($0).map { [$0] } } ?? hubs.scopedHubs
        let groups = scopeHubs.flatMap { h in
            MachineGroups.build(hubId: h.id, fleet: hold.fleet(h), projects: projects, sessions: listed)
        }
        // Machines with no project and no solo session have nothing to show
        // here; they remain in the Machines tab.
        let visibleGroups = groups.filter { !$0.projects.isEmpty || !$0.solo.isEmpty }
        List {
            if query.isEmpty && hubs.scopedHubs.allSatisfy({ $0.fleet.machines.isEmpty }) {
                Section { NoMachinesRow(hubs: hubs) }
            }
            if query.trimmingCharacters(in: .whitespaces).isEmpty {
                browse(projects, groups: visibleGroups)
            } else {
                found(projects, listed)
            }
        }
        .listStyle(.insetGrouped)
        .holdsFleets(hold, hubs)
        .animation(.smooth, value: projects.map { "\($0.name)\($0.count(.needsYou))\($0.count(.working))\($0.count(.unread))" })
        .animation(.smooth, value: groups.map { "\($0.id)\($0.projectCount)\($0.waitingCount)\($0.online)" })
        .overlay {
            if !query.isEmpty && searchActions.isEmpty && Projects.matching(projects, query).isEmpty
                        && !listed.contains(where: matches) && foundMachines.isEmpty {
                ContentUnavailableView.search(text: query)
            }
        }
        .navigationTitle("项目")
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "搜索项目、会话、电脑")
        .refreshable { await hubs.refresh() }
        .safeAreaInset(edge: .bottom) {
            if let n = board.current {
                NoticeLine(kind: n.kind, text: n.text, action: n.action)
                    .font(.footnote)
                    .noticeSurface()
                    .contentShape(.rect)
                    .onTapGesture { if n.kind != .progress { board.clear() } }
                    .padding(.horizontal, 16).padding(.bottom, 8)
                    .transition(.blurReplace)
                    .id(n.id)
            }
        }
        .animation(.snappy, value: board.shape)
        .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board)
        .endConfirmation($ending, hubs: hubs, board: board)
        .toolbar {
            if let new = actions.newSession {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("新建会话", systemImage: "plus") { new(NewSessionSeed()) }
                }
            }
        }
    }

    // MARK: - Browsing (R4: machine first)

    @ViewBuilder private func browse(_ projects: [Project], groups: [MachineGroup]) -> some View {
        let pinned = pins.names.map { n in projects.first { $0.name == n } ?? Project(name: n, sessions: []) }
        if !pinned.isEmpty {
            Section("置顶") {
                ForEach(pinned) { link($0) }
            }
        }
        // Phone has no local machine: groups arrive ordered by latest
        // activity and the most recent one starts expanded (spec R4).
        let defaultExpandedId = groups.first?.id
        ForEach(groups) { g in
            machineSection(g, defaultExpanded: g.id == defaultExpandedId)
        }
        if groups.isEmpty && pinned.isEmpty && hubs.scopedHubs.contains(where: { !$0.fleet.machines.isEmpty }) {
            Section {
                ContentUnavailableView {
                    Label("还没有项目", systemImage: "folder")
                } description: {
                    Text("在一台电脑上添加项目，或新建一个会话。")
                } actions: {
                    Button("添加项目", systemImage: "plus") { actions.addProject(nil) }
                        .buttonStyle(.bordered)
                }
            }
        }
    }

    @ViewBuilder
    private func machineSection(_ g: MachineGroup, defaultExpanded: Bool) -> some View {
        let expanded = expansion.isExpanded(g.id, defaultExpanded: defaultExpanded)
        Section {
            if expanded {
                ForEach(g.projects) { p in link(p) }
                ForEach(g.solo) { s in
                    SessionItem(hubs: hubs, item: s, showProject: false, quiet: s.waiting, onEnd: { ending = $0 })
                        .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
                }
            }
        } header: {
            MachineGroupHeader(group: g, expanded: expanded) {
                withAnimation(.snappy) { expansion.toggle(g.id, defaultExpanded: defaultExpanded) }
            }
        }
    }

    /// A project's row, opening its page; a long press pins it.
    private func link(_ p: Project) -> some View {
        let pinned = pins.contains(p.name)
        return NavigationLink(value: Route.project(p.name, hubId: p.hubId, projectId: p.projectId)) { ProjectRow(project: p) }
            .contextMenu {
                ProjectMenu(
                    project: p,
                    canRemove: hubs.canRemoveProject(p),
                    isRemoving: removingProjectId == p.projectId
                ) {
                    removingProject = p
                }
            }
            // The long press's main action, named for VoiceOver too (10.2).
            .accessibilityAction(named: pinned ? "取消置顶" : "置顶") { withAnimation(.smooth) { pins.toggle(p.name) } }
    }

    // MARK: - Searching

    @ViewBuilder private func found(_ projects: [Project], _ listed: [HubSession]) -> some View {
        let acts = searchActions
        if !acts.isEmpty {
            Section {
                ForEach(acts) { a in
                    Button(action: a.run) { Label(a.title, systemImage: a.symbol) }
                }
            }
        }
        let ps = Projects.matching(projects, query)
        if !ps.isEmpty {
            Section("项目") { ForEach(ps) { link($0) } }
        }
        let ss = listOrder(listed.filter(matches))
        if !ss.isEmpty {
            Section("会话") { ForEach(ss.prefix(50)) { SessionItem(hubs: hubs, item: $0) } }
        }
        let ms = foundMachines
        if !ms.isEmpty {
            Section("电脑") {
                ForEach(ms, id: \.1.machineID) { h, m in
                    NavigationLink(value: Route.machine(hub: h.id, machine: m.machineID)) {
                        Label(m.name, systemImage: "desktopcomputer")
                    }
                }
            }
        }
    }

    /// A session a search finds: by its title, project, directory or last
    /// words. Its machine's name finds the machine (Projects.matching).
    private func matches(_ s: HubSession) -> Bool {
        let q = query.trimmingCharacters(in: .whitespaces)
        return [s.session.displayTitle, s.project, s.session.cwd, s.session.lastText]
            .contains { $0.localizedCaseInsensitiveContains(q) }
    }

    private var foundMachines: [(Hub, Bonfire_V1_Machine)] {
        let q = query.trimmingCharacters(in: .whitespaces)
        return hubs.scopedHubs.flatMap { h in hubs.machines(h, h.fleet).filter { $0.name.localizedCaseInsensitiveContains(q) }.map { (h, $0) } }
    }

    /// What a search can do besides finding things (docs/ui-polish.md U10).
    private struct SearchAction: Identifiable {
        let id: String
        let title: String
        let symbol: String
        let words: [String]
        let run: () -> Void
    }

    private var searchActions: [SearchAction] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return [] }
        var all: [SearchAction] = []
        if let new = actions.newSession {
            all.append(SearchAction(id: "new", title: "新建会话", symbol: "plus", words: ["新建", "会话", "new", "start"]) { new(NewSessionSeed()) })
            // R2/R3: one search action per machine runtime target (and plugin
            // env); herdr envs and machines without a runtime are not offered.
            for h in hubs.hubs where h.account.role == "owner" {
                let picks = MachinePicks.startPicks(
                    hubId: h.id,
                    isHubOnline: h.demo ? !h.debugOffline : h.status.isOnline,
                    role: h.account.role,
                    fleet: h.fleet
                ) { hubs.shows(h, machineID: $0) }
                for p in picks where p.available {
                    all.append(SearchAction(
                        id: "new|\(p.hubId)|\(p.machineId)|\(p.envId)",
                        title: "在 \(p.label) 上新建会话",
                        symbol: "desktopcomputer",
                        words: [p.label.lowercased(), p.machineId.lowercased(), p.envId.lowercased(), "新建"]
                    ) {
                        new(NewSessionSeed(hubId: p.hubId, machineId: p.machineId, envId: p.envId))
                    })
                }
            }
        }
        all.append(SearchAction(id: "notify", title: "通知", symbol: "bell", words: ["通知", "推送", "notify"], run: actions.notifySettings))
        all.append(SearchAction(id: "avatars", title: "头像", symbol: "face.smiling", words: ["头像", "人设", "emoji", "avatar"]) {
            nav.open(.avatars)
        })
        all.append(SearchAction(id: "update", title: "检查更新", symbol: "arrow.down.circle", words: ["更新", "版本", "update"], run: actions.updates))
        all.append(SearchAction(id: "hub", title: "添加 Firelink", symbol: "plus", words: ["firelink", "hub", "配对", "添加"], run: actions.addHub))
        return all.filter { a in a.title.lowercased().contains(q) || a.words.contains { $0.contains(q) || (q.count > 1 && q.contains($0)) } }
    }
}

/// A machine group's header (R4): the computer name, the waiting count as
/// a badge, the project count and a fold chevron. The whole row is one
/// VoiceOver element and a 44-point-ish tap target (ui-guidelines 2.2, 10.2).
private struct MachineGroupHeader: View {
    let group: MachineGroup
    let expanded: Bool
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: 8) {
                Image(systemName: "desktopcomputer")
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(group.online ? Color.secondary : Color.tertiary)
                    .accessibilityHidden(true)
                Text(group.name)
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(group.online ? Color.primary : Color.secondary)
                    .lineLimit(1)
                if group.hasWaiting {
                    Text("等你 \(group.waitingCount)")
                        .font(.caption2.weight(.semibold).monospacedDigit())
                        .foregroundStyle(.white)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(StateTone.needsYouBadge, in: .capsule)
                        .accessibilityHidden(true)
                }
                Spacer(minLength: 4)
                Text("\(group.projectCount) 个项目")
                    .font(.caption)
                    .foregroundStyle(Color.secondary)
                    .lineLimit(1)
                    .accessibilityHidden(true)
                Image(systemName: "chevron.right")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Color.tertiary)
                    .rotationEffect(.degrees(expanded ? 90 : 0))
                    .accessibilityHidden(true)
            }
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(spokenLabel)
        .accessibilityValue(expanded ? "已展开" : "已收起")
        .accessibilityAddTraits(.isHeader)
    }

    private var spokenLabel: String {
        var parts = [group.name, "\(group.projectCount) 个项目"]
        if group.hasWaiting { parts.append("\(group.waitingCount) 个等你") }
        if !group.online { parts.append("离线") }
        return parts.joined(separator: "，")
    }
}

/// A row that folds the rows under it in its section: what they are, and a
/// chevron that turns.
struct FoldRow: View {
    let text: String
    let open: Bool
    /// One level in, under another fold row.
    var inset = false
    let toggle: () -> Void

    var body: some View {
        Button { withAnimation(.snappy) { toggle() } } label: {
            HStack {
                Text(text).foregroundStyle(.secondary)
                    .padding(.leading, inset ? 16 : 0)
                Spacer()
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                    .rotationEffect(.degrees(open ? 90 : 0))
            }
            .contentShape(.rect)
        }
        .accessibilityValue(open ? "已展开" : "已收起")
    }
}

/// A long press on a project: pin it, start a session in it, or remove it (owner + cap).
struct ProjectMenu: View {
    let project: Project
    var fleet: Fleet? = nil
    var canRemove: Bool = false
    var isRemoving: Bool = false
    var onRemove: (() -> Void)? = nil
    @Environment(PinnedProjects.self) private var pins
    @Environment(\.appActions) private var actions

    var body: some View {
        let pinned = pins.contains(project.name)
        Button(pinned ? "取消置顶" : "置顶", systemImage: pinned ? "pin.slash" : "pin") {
            withAnimation(.smooth) { pins.toggle(project.name) }
        }
        if let new = actions.newSession, let seed = newSessionSeed(project, fleet: fleet) {
            Button("在这个项目里新建会话", systemImage: "plus") { new(seed) }
        }
        if let dir = project.directories.first {
            Button("复制目录", systemImage: "doc.on.doc") { UIPasteboard.general.string = dir }
        }
        if canRemove, let onRemove {
            Section {
                Button("移除项目", systemImage: "trash", role: .destructive, action: onRemove)
                    .disabled(isRemoving)
            }
        }
    }
}

extension View {
    /// Asks before removing a canonical project from the list, then calls `RemoveProject`
    /// and navigates back if that project is currently shown (docs/protocol.md §5.9).
    func removeProjectConfirmation(
        _ removing: Binding<Project?>,
        inFlight: Binding<String?>? = nil,
        hubs: Hubs,
        board: NoticeBoard,
        nav: Navigator? = nil,
        onRemoved: ((Project) -> Void)? = nil
    ) -> some View {
        modifier(RemoveProjectConfirmation(
            removing: removing,
            inFlight: inFlight,
            hubs: hubs,
            board: board,
            nav: nav,
            onRemoved: onRemoved
        ))
    }
}

private struct RemoveProjectConfirmation: ViewModifier {
    @Binding var removing: Project?
    var inFlight: Binding<String?>?
    let hubs: Hubs
    let board: NoticeBoard
    let nav: Navigator?
    let onRemoved: ((Project) -> Void)?

    @Environment(Navigator.self) private var envNav: Navigator?

    func body(content: Content) -> some View {
        content.alert(
            removing.map { ProjectRemoval.confirmTitle(projectName: $0.name) } ?? "",
            isPresented: Binding(
                get: { removing != nil },
                set: { if !$0 { removing = nil } }
            ),
            presenting: removing
        ) { project in
            Button("移除", role: .destructive) {
                removing = nil
                runRemove(project)
            }
            Button("取消", role: .cancel) {
                removing = nil
            }
        } message: { _ in
            Text(ProjectRemoval.confirmMessage)
        }
    }

    private func runRemove(_ project: Project) {
        guard let hubId = project.hubId, let projectId = project.projectId, !projectId.isEmpty else {
            board.fail("没移除成：这个项目还不支持移除")
            return
        }
        guard inFlight?.wrappedValue != projectId else { return }
        inFlight?.wrappedValue = projectId
        let noticeId = board.progress("正在移除项目…")
        Task {
            let res = await hubs.removeProjectResult(hubId, projectId: projectId)
            if inFlight?.wrappedValue == projectId {
                inFlight?.wrappedValue = nil
            }
            if let err = res.error {
                if res.maybeDone {
                    board.warn(err)
                } else {
                    board.fail(err)
                }
                return
            }
            board.finish(noticeId, done: "已移除项目「\(projectTitle(project.name))」")
            (nav ?? envNav)?.closeProject(hubId: hubId, projectId: projectId, name: project.name)
            onRemoved?(project)
        }
    }
}

/// A new session in a project (docs/layout.md §3.3, spec R2): the seed names
/// the project's machine and that machine's runtime env (host_kind "runtime",
/// resolved by `MachineGroups`). The cwd is the project directory on that
/// machine; `native` and `runtime` share one filesystem per R1. All known
/// location directories are carried in `locationCwds` keyed by their recorded
/// `"hubId|machine/env"` so switching machines in the sheet prefills a dir.
/// With a fleet that has no runtime on the chosen machine this returns nil:
/// the caller hides the start action and the picker shows the R3 guidance,
/// never targeting the herdr env silently.
func newSessionSeed(_ p: Project, fleet: Fleet? = nil) -> NewSessionSeed? {
    var locationCwds: [String: String] = [:]
    /// Machine id -> hub id that owns the project presence.
    var hubByMachine: [String: String] = [:]
    /// Machine id -> project directories in canonical-location order.
    var dirsByMachine: [String: [String]] = [:]

    if let hubId = p.hubId, let hp = p.hubProject {
        for loc in hp.locations where !loc.dir.isEmpty {
            locationCwds["\(hubId)|\(loc.machineID)/\(loc.envID)"] = loc.dir
            dirsByMachine[loc.machineID, default: []].append(loc.dir)
            hubByMachine[loc.machineID] = hubId
        }
    }
    for s in p.sessions where !s.session.cwd.isEmpty {
        let mid = s.session.ref.machineID
        locationCwds["\(s.hubId)|\(mid)/\(s.session.ref.envID)"] = s.session.cwd
        if !(dirsByMachine[mid] ?? []).contains(s.session.cwd) {
            dirsByMachine[mid, default: []].append(s.session.cwd)
        }
        hubByMachine[mid] = s.hubId
    }

    let activeSessions = p.running.isEmpty ? p.sessions : p.running
    let latestStartable = activeSessions.filter(\.canStart)
        .max(by: { $0.session.updatedAtMs < $1.session.updatedAtMs })

    // Candidate machines in priority order: the latest startable session's
    // machine, canonical locations in order, then any known directory machine.
    var candidates: [(hubId: String, machineId: String)] = []
    var seenCandidates = Set<String>()
    func addCandidate(_ hubId: String, _ machineId: String) {
        guard !machineId.isEmpty else { return }
        let key = hubId + "|" + machineId
        guard seenCandidates.insert(key).inserted else { return }
        candidates.append((hubId, machineId))
    }
    if let latest = latestStartable {
        addCandidate(latest.hubId, latest.session.ref.machineID)
    }
    if let hp = p.hubProject {
        for loc in hp.locations where !loc.dir.isEmpty {
            addCandidate(p.hubId ?? hubByMachine[loc.machineID] ?? "", loc.machineID)
        }
    }
    for mid in dirsByMachine.keys.sorted() {
        addCandidate(hubByMachine[mid] ?? p.hubId ?? "", mid)
    }
    guard let firstCandidate = candidates.first else { return nil }

    var chosenHubId = firstCandidate.hubId
    var chosenMachine = firstCandidate.machineId
    var envId = ""

    if let fleet {
        // R2/R3: choose the first candidate machine that reports a runtime.
        // A project presence on a runtime-less machine must not fall back to
        // that machine's herdr env; with no runtime anywhere the seed is nil.
        guard let chosen = candidates.first(where: {
            MachineGroups.runtimeEnv(in: fleet, machineId: $0.machineId) != nil
        }) else { return nil }
        chosenHubId = chosen.hubId
        chosenMachine = chosen.machineId
        if let runtime = MachineGroups.startableRuntime(in: fleet, machineId: chosenMachine)
            ?? MachineGroups.runtimeEnv(in: fleet, machineId: chosenMachine) {
            envId = runtime.envID
        } else {
            return nil
        }
    } else {
        // No fleet in this context (e.g. a context menu without a hold): keep
        // the priority candidate's recorded env; the sheet remaps to runtime.
        envId = latestStartable?.session.ref.envID
            ?? p.hubProject?.locations.first(where: { $0.machineID == chosenMachine })?.envID
            ?? "runtime"
    }

    // Best cwd on the chosen machine: a location recorded for the runtime
    // env, else the latest session cwd there, else the first known directory.
    let cwd: String = {
        if let hp = p.hubProject,
           let match = hp.locations.first(where: { $0.machineID == chosenMachine && $0.envID == envId && !$0.dir.isEmpty }) {
            return match.dir
        }
        if let s = latestStartable,
           s.hubId == chosenHubId,
           s.session.ref.machineID == chosenMachine,
           !s.session.cwd.isEmpty {
            return s.session.cwd
        }
        return dirsByMachine[chosenMachine]?.first ?? ""
    }()
    if !cwd.isEmpty {
        locationCwds["\(chosenHubId)|\(chosenMachine)/\(envId)"] = cwd
    }

    if let latest = latestStartable,
       latest.hubId == chosenHubId,
       latest.session.ref.machineID == chosenMachine {
        let s = latest.session
        let ws = s.workspaceName.trimmingCharacters(in: .whitespaces)
        return NewSessionSeed(hubId: chosenHubId, machineId: chosenMachine, envId: envId, cwd: cwd,
                              launcher: s.launcher, agent: s.agent,
                              workspace: ws == p.name ? ws : "",
                              locationCwds: locationCwds)
    }
    return NewSessionSeed(hubId: chosenHubId, machineId: chosenMachine, envId: envId, cwd: cwd,
                          locationCwds: locationCwds)
}

/// A project's page (docs/layout.md §3.3, §11.4): where it runs, its
/// keeper, its leaders at work (their workers fold under them), its
/// sessions on their own, then the finished ones folded.
struct ProjectPage: View {
    let hubs: Hubs
    let name: String
    /// The machine it was opened from: its keeper first, "跟 Keeper 说"
    /// there (docs/layout.md §11.2).
    var at: KeeperPlace?
    /// Canonical hub and project id when opened from a hub with `ledger`.
    var hubId: String? = nil
    var projectId: String? = nil
    var initialTab: ProjectTab = .sessions

    @Environment(PinnedProjects.self) private var pins
    @Environment(\.appActions) private var actions
    @State private var hold = FleetHold()
    /// On the page, not on rows an update rebuilds (docs/ui-research.md R8).
    @State private var showEnded = false
    /// Groups the user opened or folded; the others go by whether something
    /// in them is going.
    @State private var folds: [String: Bool] = [:]
    /// Leaders whose workers show.
    @State private var teams: Set<String> = []
    @State private var board = NoticeBoard()
    @State private var ending: HubSession?
    @State private var mergedProjectId: String?
    /// Tapping a directory in the header shows them in full (cut in the middle by default).
    @State private var showFullDirs = false

    private var effectiveProjectId: String? { mergedProjectId ?? projectId }

    private var missingExplicitKey: String? {
        let effectiveHubId = hubId ?? (AppLayout.current == .h ? hubs.activeHub?.id : nil)
        if case .missingExplicit(let missingHubId, let missingProjectId) = hubs.resolveProjectRoute(
            hubId: effectiveHubId,
            projectId: effectiveProjectId,
            name: name
        ) {
            return "\(missingHubId)|\(missingProjectId)"
        }
        return nil
    }

    var body: some View {
        let effectiveHubId = hubId ?? (AppLayout.current == .h ? hubs.activeHub?.id : nil)
        Group {
            if let resolved = hubs.resolveCanonicalProject(
                hubId: effectiveHubId,
                projectId: effectiveProjectId,
                name: name,
                fleet: hold.fleet
            ), missingExplicitKey == nil {
                ProjectLedgerPage(
                    hubs: hubs,
                    hub: resolved.hub,
                    initialProjectId: resolved.project.id,
                    at: at,
                    initialTab: initialTab,
                    onMergedProject: { mergedProjectId = $0 }
                )
            } else if missingExplicitKey != nil {
                Color.clear
            } else {
                legacyBody
            }
        }
        .onChange(of: missingExplicitKey, initial: true) { _, key in
            guard key != nil else { return }
            _ = nav.closeIfMissingExplicitProject(
                hubs: hubs,
                hubId: effectiveHubId,
                projectId: effectiveProjectId,
                name: name,
                defaultHubId: effectiveHubId
            )
        }
    }

    @ViewBuilder
    private var legacyBody: some View {
        let scopeId = AppLayout.current == .h ? (hubId ?? hubs.activeHub?.id) : nil
        let project = Projects.group(hubs.listed(hubId: scopeId, hold.fleet)).first { $0.name == name } ?? Project(name: name, sessions: [])
        let home = HomeSections(project.sessions)
        let parts = ProjectParts(project)
        // One a hub and machine, never another hub's for this one's.
        let keepers = KeeperTargets.keepers(project.sessions, at: at)
        List {
            Section { header(project) }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))
            // A platform's board, on top: its cards are its sessions (docs/layout.md §6).
            let boardIDs = Set(project.sessions.filter(\.onBoard).map { $0.hubId + "|" + $0.session.ref.machineID + "/" + $0.session.ref.envID })
            let boards = hubs.boards(hold.fleet).filter { boardIDs.contains($0.id) }
            if !boards.isEmpty {
                Section {
                    ForEach(boards) { BoardEntryRow(entry: $0) }
                }
            }
            // Its keepers first, or the way to one (docs/layout.md §11.4):
            // with none on the machine it was opened from, the way to one there.
            if !keepers.isEmpty {
                Section {
                    ForEach(keepers) { k in
                        Button { open(k) } label: {
                            KeeperRow(item: k, team: home.team(k), leaders: home.leaders(of: k), link: hubs.hub(k.hubId)?.link,
                                      asker: hubs.hub(k.hubId).flatMap { hold.fleet($0).asker(of: k.session) },
                                      place: keepers.count > 1 ? hubs.placeName(k) : nil,
                                      hubs: hubs,
                                      onOpen: { open(k) })
                        }
                        .buttonStyle(.plain)
                        .sessionActions(k, hubs: hubs, board: board, onEnd: { ending = $0 })
                    }
                }
            }
            if keepers.isEmpty || at.map({ !KeeperTargets.has(keepers, at: $0) }) == true,
               actions.newSession != nil, project.sessions.contains(where: { hubs.hub($0.hubId)?.canSteer == true }) {
                Section {
                    Button(AppLayout.current == .h ? "派活" : "跟 Keeper 说", systemImage: "bubble.left") { actions.askKeeper(KeeperAsk(project: name, at: at)) }
                }
            }
            if let new = actions.newSession, let seed = newSessionSeed(project, fleet: hubs.hub(project.hubId ?? "").map { hold.fleet($0) }) {
                Section {
                    Button("在这个项目里新建会话", systemImage: "plus") { new(seed) }
                }
            }
            if !parts.leaders.isEmpty { leaders(parts.leaders, home) }
            // On their own, by what their host files them under (a plugin's
            // kinds, docs/layout.md §6); a group with something going opens
            // by itself, until the user folds it.
            ForEach(parts.solo) { g in
                if g.name.isEmpty {
                    Section(parts.leaders.isEmpty && keepers.isEmpty ? "在跑" : "独行") {
                        ForEach(g.sessions) { item($0) }
                    }
                } else {
                    let open = folds[g.name] ?? g.active
                    Section {
                        FoldRow(text: "\(g.name) · \(g.sessions.count)", open: open) { folds[g.name] = !open }
                        if open {
                            if g.subgroups.isEmpty {
                                ForEach(g.sessions) { item($0) }
                            } else {
                                // One level more inside (docs/ui-guidelines.md 7.6).
                                ForEach(g.subgroups) { sub in
                                    let key = g.name + "\u{0}" + sub.name
                                    let subOpen = sub.name.isEmpty || (folds[key] ?? sub.active)
                                    if !sub.name.isEmpty {
                                        FoldRow(text: "\(sub.name) · \(sub.sessions.count)", open: subOpen, inset: true) { folds[key] = !subOpen }
                                    }
                                    if subOpen {
                                        ForEach(sub.sessions) { item($0) }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            if !parts.finished.isEmpty {
                Section {
                    FoldRow(text: "已完成 \(parts.finished.count) 个", open: showEnded) { showEnded.toggle() }
                    if showEnded {
                        ForEach(parts.finished) { item($0) }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .holdsFleets(hold, hubs)
        .animation(.smooth, value: project.sessions.map { "\($0.id)\($0.state.rawValue)\($0.attention.rawValue)" })
        .navigationTitle(projectTitle(name))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await hubs.refresh() }
        .safeAreaInset(edge: .bottom) {
            if let n = board.current {
                NoticeLine(kind: n.kind, text: n.text, action: n.action).font(.footnote).noticeSurface()
                    .padding(.horizontal, 16).padding(.bottom, 8)
            }
        }
        .environment(board)
        .endConfirmation($ending, hubs: hubs, board: board)
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                let pinned = pins.contains(name)
                Button(pinned ? "取消置顶" : "置顶", systemImage: pinned ? "pin.slash" : "pin") {
                    withAnimation(.smooth) { pins.toggle(name) }
                }
                Menu("\(projectTitle(name)) 的更多操作", systemImage: "ellipsis.circle") { ProjectMenu(project: project) }
            }
        }
    }

    /// The leaders at work, each with its workers folded under it.
    private func leaders(_ list: [HubSession], _ home: HomeSections) -> some View {
        Section {
            ForEach(list) { l in
                leader(l, home)
                let workers = home.workers(of: l)
                if !workers.isEmpty {
                    let shown = teams.contains(l.id)
                    FoldRow(text: "Worker · \(workers.count)", open: shown, inset: true) {
                        if shown { teams.remove(l.id) } else { teams.insert(l.id) }
                    }
                    if shown {
                        ForEach(workers) { w in
                            Button { open(w) } label: { WorkerCard(item: w, plain: true).padding(.leading, 16) }
                                .buttonStyle(.plain)
                                .openHighlight(nav.wide && nav.detail == Route.session(hub: w.hubId, key: w.session.ref.key))
                                .sessionActions(w, hubs: hubs, board: board, onEnd: nil)
                        }
                    }
                }
            }
        } header: {
            Text("在跑的 Leader")
        }
    }

    @Environment(Navigator.self) private var nav

    private func open(_ s: HubSession) { nav.open(.session(hub: s.hubId, key: s.session.ref.key)) }

    private func item(_ s: HubSession) -> some View {
        SessionItem(hubs: hubs, item: s, showProject: false, quiet: s.waiting, onEnd: { ending = $0 })
    }

    /// A leader as its brief, with its answer when it waits on you.
    private func leader(_ l: HubSession, _ home: HomeSections) -> some View {
        let hub = hubs.hub(l.hubId)
        let card = hub.flatMap { hold.fleet($0).userCard(l.session) }
        let route = Route.session(hub: l.hubId, key: l.session.ref.key)
        return Button { open(l) } label: {
            BriefCard(item: l, team: home.team(l), card: card,
                      link: hub?.link, asker: hub.flatMap { hold.fleet($0).asker(of: l.session) },
                      hubs: hubs,
                      onAnswer: { r in
                          guard let card else { return "这个问题不在了" }
                          return await answerCard(hubs, hub: l.hubId, interaction: card.id, r)
                      },
                      onOpen: { open(l) })
                .padding(.vertical, 4)
        }
        .buttonStyle(.plain)
        .listRowBackground(BriefBackground(waits: l.waitsOnYou, open: nav.wide && nav.detail == route))
        .sessionActions(l, hubs: hubs, board: board, onEnd: { ending = $0 })
    }

    /// Its tile, its name, where it runs and in which directories.
    private func header(_ p: Project) -> some View {
        VStack(spacing: 8) {
            ProjectFace(project: p, size: 64)
            Text(projectTitle(p.name)).font(.title2.weight(.bold)).multilineTextAlignment(.center)
            if !p.machines.isEmpty {
                Text(p.machines.joined(separator: " · ")).font(.subheadline).foregroundStyle(.secondary)
            }
            ForEach(p.directories.prefix(3), id: \.self) { d in
                Text(d).font(.mono).foregroundStyle(.secondary)
                    .lineLimit(showFullDirs ? nil : 1).truncationMode(.middle)
                    .textSelection(.enabled)
                    .onTapGesture { withAnimation(.snappy) { showFullDirs.toggle() } }
            }
            StateCounts(needsYou: p.count(.needsYou), working: p.count(.working), unread: p.count(.unread))
        }
        .frame(maxWidth: .infinity)
    }
}
