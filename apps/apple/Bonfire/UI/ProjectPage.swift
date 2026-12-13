import SwiftUI

/// A row that folds the rows under it in its section: what they are, and a
/// chevron that turns.
struct FoldRow: View {
    let text: String
    let open: Bool
    /// One level in, under another fold row.
    var inset = false
    let toggle: () -> Void

    var body: some View {
        Button { Motion.animate(Motion.snappy) { toggle() } } label: {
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

/// A long press on a project: pin it, start a Leader or session in it, or remove it (owner + cap).
struct ProjectMenu: View {
    let project: Project
    var fleet: Fleet? = nil
    var canStartLeader: Bool = false
    var canRemove: Bool = false
    var isRemoving: Bool = false
    var onRemove: (() -> Void)? = nil
    @Environment(PinnedProjects.self) private var pins
    @Environment(\.appActions) private var actions

    var body: some View {
        let pinned = pins.contains(project.name)
        Button(pinned ? "取消置顶" : "置顶", systemImage: pinned ? "pin.slash" : "pin") {
            Motion.animate(Motion.snappy) { pins.toggle(project.name) }
        }
        if let new = actions.newSession, let seed = newSessionSeed(project, fleet: fleet) {
            if canStartLeader {
                Button("新建 Leader", systemImage: BonfireIcon.leader.systemName) {
                    var leaderSeed = seed
                    leaderSeed.role = .leader
                    new(leaderSeed)
                }
            }
            Button(canStartLeader ? "在这个项目里新建任务" : "在这个项目里新建会话", systemImage: "plus") { new(seed) }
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

/// A new session in a project (docs/layout.md §3.3, spec R2 + WSL follow-up):
/// the seed names the project's filesystem scope (the host native FS or one
/// WSL distro) and that scope's runtime env (`runtime` or
/// `wsl:<distro>:runtime`), resolved via `MachineGroups`/`MachineFilesystem`
/// so a WSL project never starts in the Windows runtime with a Linux path.
/// The cwd is the project directory in that scope; a scope's herdr and
/// runtime share one filesystem (R1). All known location directories are
/// carried in `locationCwds` keyed by their recorded `"hubId|machine/env"`.
/// With a fleet that has no usable runtime for the project's scope this
/// returns nil: the caller hides the start action and the picker shows R3,
/// never targeting the herdr env or another filesystem's runtime silently.
func newSessionSeed(_ p: Project, fleet: Fleet? = nil) -> NewSessionSeed? {
    var locationCwds: [String: String] = [:]
    /// Scope key "hub|machine|fs" -> project directories in canonical order.
    var dirsByScope: [String: [String]] = [:]

    func fsKey(envId: String) -> String { MachineFilesystem.key(forEnvID: envId) }
    func scopeKey(hub: String, machine: String, envId: String) -> String {
        "\(hub)|\(machine)|\(fsKey(envId: envId))"
    }
    func addDir(_ sk: String, _ dir: String) {
        guard !dir.isEmpty else { return }
        dirsByScope[sk, default: []].append(dir)
    }

    if let hubId = p.hubId, let hp = p.hubProject {
        for loc in hp.locations where !loc.dir.isEmpty {
            locationCwds["\(hubId)|\(loc.machineID)/\(loc.envID)"] = loc.dir
            addDir(scopeKey(hub: hubId, machine: loc.machineID, envId: loc.envID), loc.dir)
        }
    }
    for s in p.sessions where !s.session.cwd.isEmpty {
        let mid = s.session.ref.machineID
        let envId = s.session.ref.envID
        locationCwds["\(s.hubId)|\(mid)/\(envId)"] = s.session.cwd
        let sk = scopeKey(hub: s.hubId, machine: mid, envId: envId)
        if !(dirsByScope[sk] ?? []).contains(s.session.cwd) {
            addDir(sk, s.session.cwd)
        }
    }

    let activeSessions = p.running.isEmpty ? p.sessions : p.running
    let latestStartable = activeSessions.filter(\.canStart)
        .max(by: { $0.session.updatedAtMs < $1.session.updatedAtMs })

    // Candidate scopes in priority order: latest startable session's scope,
    // then canonical locations in order, then session cwd scopes.
    var candidates: [(hubId: String, machineId: String, fsKey: String, envId: String)] = []
    var seenCandidates = Set<String>()
    func addCandidate(_ hubId: String, _ machineId: String, _ envId: String) {
        guard !machineId.isEmpty else { return }
        let fs = fsKey(envId: envId)
        let key = "\(hubId)|\(machineId)|\(fs)"
        guard seenCandidates.insert(key).inserted else { return }
        candidates.append((hubId, machineId, fs, envId))
    }
    if let latest = latestStartable {
        addCandidate(latest.hubId, latest.session.ref.machineID, latest.session.ref.envID)
    }
    if let hp = p.hubProject {
        for loc in hp.locations where !loc.dir.isEmpty {
            addCandidate(p.hubId ?? "", loc.machineID, loc.envID)
        }
    }
    for s in p.sessions where !s.session.cwd.isEmpty {
        addCandidate(s.hubId, s.session.ref.machineID, s.session.ref.envID)
    }
    guard let firstCandidate = candidates.first else { return nil }

    var chosen = firstCandidate
    var envId = ""

    if let fleet {
        // R2/R3 + WSL: choose the first candidate scope with a usable runtime
        // in THAT filesystem (never the machine's native runtime for a WSL scope).
        guard let c = candidates.first(where: {
            MachineGroups.startableRuntime(in: fleet, machineId: $0.machineId, fsKey: $0.fsKey) != nil
        }) else { return nil }
        chosen = c
        envId = MachineGroups.startableRuntime(in: fleet, machineId: chosen.machineId, fsKey: chosen.fsKey)!.envID
    } else {
        // No fleet (context menu without a hold): keep the priority scope's
        // recorded env; the sheet remaps to that scope's runtime.
        envId = chosen.envId
    }

    let chosenScopeKey = "\(chosen.hubId)|\(chosen.machineId)|\(chosen.fsKey)"
    // Best cwd: a canonical location recorded for the resolved runtime env
    // (older data), else the latest session cwd in the scope, else the first
    // canonical directory in the scope (the hub now keys locations by files env).
    let cwd: String = {
        if let hp = p.hubProject,
           let exact = hp.locations.first(where: {
               $0.machineID == chosen.machineId && $0.envID == envId && !$0.dir.isEmpty
           }) {
            return exact.dir
        }
        if let s = latestStartable,
           s.hubId == chosen.hubId,
           s.session.ref.machineID == chosen.machineId,
           fsKey(envId: s.session.ref.envID) == chosen.fsKey,
           !s.session.cwd.isEmpty {
            return s.session.cwd
        }
        return dirsByScope[chosenScopeKey]?.first ?? ""
    }()
    if !cwd.isEmpty {
        locationCwds["\(chosen.hubId)|\(chosen.machineId)/\(envId)"] = cwd
    }

    if let latest = latestStartable,
       latest.hubId == chosen.hubId,
       latest.session.ref.machineID == chosen.machineId,
       fsKey(envId: latest.session.ref.envID) == chosen.fsKey {
        let s = latest.session
        let ws = s.workspaceName.trimmingCharacters(in: .whitespaces)
        return NewSessionSeed(hubId: chosen.hubId, machineId: chosen.machineId, envId: envId, cwd: cwd,
                              launcher: s.launcher, agent: s.agent,
                              workspace: ws == p.name ? ws : "",
                              locationCwds: locationCwds,
                              projectId: p.projectId ?? "",
                              projectName: p.name)
    }
    return NewSessionSeed(hubId: chosen.hubId, machineId: chosen.machineId, envId: envId, cwd: cwd,
                          locationCwds: locationCwds,
                          projectId: p.projectId ?? "",
                          projectName: p.name)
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
        let effectiveHubId = hubId ?? hubs.activeHub?.id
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
        let effectiveHubId = hubId ?? hubs.activeHub?.id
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
        let scopeId = hubId ?? hubs.activeHub?.id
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
            let boards = hubs.boards(hubId: scopeId, hold.fleet).filter { boardIDs.contains($0.id) }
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
                    Button("新建任务", systemImage: "bubble.left") { actions.askKeeper(KeeperAsk(project: name, at: at)) }
                }
            }
            if let new = actions.newSession, let seed = newSessionSeed(project, fleet: hubs.hub(project.hubId ?? "").map { hold.fleet($0) }) {
                Section {
                    Button(hubs.hub(seed.hubId)?.hasUserLeaders == true ? "在这个项目里新建任务" : "在这个项目里新建会话", systemImage: "plus") { new(seed) }
                }
            }
            if !parts.leaders.isEmpty { leaders(parts.leaders, home) }
            // On their own, by what their host files them under (a plugin's
            // kinds, docs/layout.md §6); a group with something going opens
            // by itself, until the user folds it.
            ForEach(parts.solo) { g in
                if g.name.isEmpty {
                    Section(parts.leaders.isEmpty && keepers.isEmpty ? "工作中" : "其他会话") {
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
        .motion(Motion.sheet, value: project.sessions.map { "\($0.id)\($0.state.rawValue)\($0.attention.rawValue)" })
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
                    Motion.animate(Motion.snappy) { pins.toggle(name) }
                }
                Menu("\(projectTitle(name)) 的更多操作", systemImage: "ellipsis.circle") {
                    ProjectMenu(
                        project: project,
                        canStartLeader: hubs.hub(project.hubId ?? "")?.hasUserLeaders == true
                    )
                }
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
            Text("工作中的 Leader")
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
                    .onTapGesture { Motion.animate(Motion.snappy) { showFullDirs.toggle() } }
            }
            StateCounts(needsYou: p.count(.needsYou), working: p.count(.working), unread: p.count(.unread))
        }
        .frame(maxWidth: .infinity)
    }
}
