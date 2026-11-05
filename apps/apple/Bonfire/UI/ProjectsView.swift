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
    @AppStorage("projects.showAll") private var showAll = false

    var body: some View {
        let listed = hubs.listed(hold.fleet)
        let projects = Projects.group(listed)
        List {
            if query.isEmpty && hubs.hubs.allSatisfy({ $0.fleet.machines.isEmpty }) {
                Section { NoMachinesRow(hubs: hubs) }
            }
            if query.trimmingCharacters(in: .whitespaces).isEmpty {
                browse(projects)
            } else {
                found(projects, listed)
            }
        }
        .listStyle(.insetGrouped)
        .holdsFleets(hold, hubs)
        .animation(.smooth, value: projects.map { "\($0.name)\($0.count(.needsYou))\($0.count(.working))\($0.count(.unread))" })
        .overlay {
            if !query.isEmpty && searchActions.isEmpty && Projects.matching(projects, query).isEmpty
                        && !listed.contains(where: matches) && foundMachines.isEmpty {
                ContentUnavailableView.search(text: query)
            }
        }
        .navigationTitle("项目")
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "搜索项目、会话、电脑")
        .refreshable { await hubs.refresh() }
        .toolbar {
            if let new = actions.newSession {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("新建会话", systemImage: "plus") { new(NewSessionSeed()) }
                }
            }
        }
    }

    // MARK: - Browsing

    @ViewBuilder private func browse(_ projects: [Project]) -> some View {
        let pinned = pins.names.map { n in projects.first { $0.name == n } ?? Project(name: n, sessions: []) }
        if !pinned.isEmpty {
            Section("置顶") {
                ForEach(pinned) { link($0) }
            }
        }
        // Pinned ones are above already.
        let recent = Projects.recent(projects.filter { !pins.contains($0.name) })
        if !recent.isEmpty {
            Section("最近") {
                ForEach(recent) { link($0) }
            }
        }
        if !projects.isEmpty {
            Section {
                Button { withAnimation(.snappy) { showAll.toggle() } } label: {
                    HStack {
                        Text("全部 \(projects.count) 个项目").foregroundStyle(.primary)
                        Spacer()
                        Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                            .rotationEffect(.degrees(showAll ? 90 : 0))
                    }
                }
                if showAll {
                    ForEach(projects) { link($0) }
                }
            }
        }
    }

    /// A project's row, opening its page; a long press pins it.
    private func link(_ p: Project) -> some View {
        let pinned = pins.contains(p.name)
        return NavigationLink(value: Route.project(p.name)) { ProjectRow(project: p) }
            .contextMenu { ProjectMenu(project: p) }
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
        return hubs.hubs.flatMap { h in hubs.machines(h, h.fleet).filter { $0.name.localizedCaseInsensitiveContains(q) }.map { (h, $0) } }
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
            for h in hubs.hubs where h.account.role == "owner" {
                for e in h.fleet.envs.values where e.status == .online && EnvCaps(e).start && hubs.shows(h, machineID: e.machineID) {
                    let m = h.fleet.machines[e.machineID]?.name ?? e.machineID
                    let place = e.envID == "native" ? m : "\(m) · \(e.envID)"
                    all.append(SearchAction(id: "new|\(h.id)|\(e.machineID)|\(e.envID)", title: "在 \(place) 上新建会话", symbol: "desktopcomputer",
                                            words: [m.lowercased(), e.envID.lowercased(), "新建"]) {
                        new(NewSessionSeed(hubId: h.id, machineId: e.machineID, envId: e.envID))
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

/// A long press on a project: pin it, start a session in it.
struct ProjectMenu: View {
    let project: Project
    @Environment(PinnedProjects.self) private var pins
    @Environment(\.appActions) private var actions

    var body: some View {
        let pinned = pins.contains(project.name)
        Button(pinned ? "取消置顶" : "置顶", systemImage: pinned ? "pin.slash" : "pin") {
            withAnimation(.smooth) { pins.toggle(project.name) }
        }
        if let new = actions.newSession, let seed = newSessionSeed(project) {
            Button("在这个项目里新建会话", systemImage: "plus") { new(seed) }
        }
        if let dir = project.directories.first {
            Button("复制目录", systemImage: "doc.on.doc") { UIPasteboard.general.string = dir }
        }
    }
}

/// A new session in a project (docs/layout.md §3.3): where its latest
/// session ran, in its directory and workspace, with the same agent.
func newSessionSeed(_ p: Project) -> NewSessionSeed? {
    guard let h = (p.running.isEmpty ? p.sessions : p.running).filter(\.canStart).max(by: { $0.session.updatedAtMs < $1.session.updatedAtMs })
    else { return nil }
    let s = h.session
    let ws = s.workspaceName.trimmingCharacters(in: .whitespaces)
    return NewSessionSeed(hubId: h.hubId, machineId: s.ref.machineID, envId: s.ref.envID, cwd: s.cwd,
                          launcher: s.launcher, agent: s.agent, workspace: ws == p.name ? ws : "")
}

/// A project's page (docs/layout.md §3.3): where it runs, starting a
/// session in it, its sessions in state order, the ended ones folded.
struct ProjectPage: View {
    let hubs: Hubs
    let name: String

    @Environment(PinnedProjects.self) private var pins
    @Environment(\.appActions) private var actions
    @State private var hold = FleetHold()
    /// On the page, not on rows an update rebuilds (docs/ui-research.md R8).
    @State private var showEnded = false
    /// Groups the user opened or folded; the others go by whether something
    /// in them is going.
    @State private var folds: [String: Bool] = [:]

    var body: some View {
        let project = Projects.group(hubs.listed(hold.fleet)).first { $0.name == name } ?? Project(name: name, sessions: [])
        let ended = project.ended
        List {
            Section { header(project) }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))
            if let new = actions.newSession, let seed = newSessionSeed(project) {
                Section {
                    Button("在这个项目里新建会话", systemImage: "plus") { new(seed) }
                }
            }
            // Folded by what their host files them under (a plugin's kinds,
            // docs/layout.md §6); a group with something going opens by
            // itself, until the user folds it.
            ForEach(project.groups) { g in
                if g.name.isEmpty {
                    Section("在跑") {
                        ForEach(g.sessions) { SessionItem(hubs: hubs, item: $0, showProject: false, quiet: $0.waiting) }
                    }
                } else {
                    let open = folds[g.name] ?? g.active
                    Section {
                        FoldRow(text: "\(g.name) · \(g.sessions.count)", open: open) { folds[g.name] = !open }
                        if open {
                            if g.subgroups.isEmpty {
                                ForEach(g.sessions) { SessionItem(hubs: hubs, item: $0, showProject: false, quiet: $0.waiting) }
                            } else {
                                // One level more inside (docs/ui-guidelines.md 7.6).
                                ForEach(g.subgroups) { sub in
                                    let key = g.name + "\u{0}" + sub.name
                                    let subOpen = sub.name.isEmpty || (folds[key] ?? sub.active)
                                    if !sub.name.isEmpty {
                                        FoldRow(text: "\(sub.name) · \(sub.sessions.count)", open: subOpen, inset: true) { folds[key] = !subOpen }
                                    }
                                    if subOpen {
                                        ForEach(sub.sessions) { SessionItem(hubs: hubs, item: $0, showProject: false, quiet: $0.waiting) }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            if !ended.isEmpty {
                Section {
                    FoldRow(text: "已结束 \(ended.count) 个", open: showEnded) { showEnded.toggle() }
                    if showEnded {
                        ForEach(ended) { SessionItem(hubs: hubs, item: $0, showProject: false) }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .holdsFleets(hold, hubs)
        .animation(.smooth, value: project.sessions.map { "\($0.id)\($0.state.rawValue)" })
        .navigationTitle(projectTitle(name))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await hubs.refresh() }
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

    /// Its tile, its name, where it runs and in which directories.
    private func header(_ p: Project) -> some View {
        VStack(spacing: 8) {
            ProjectFace(project: p, size: 64)
            Text(projectTitle(p.name)).font(.title2.weight(.bold)).multilineTextAlignment(.center)
            if !p.machines.isEmpty {
                Text(p.machines.joined(separator: " · ")).font(.subheadline).foregroundStyle(.secondary)
            }
            ForEach(p.directories.prefix(3), id: \.self) { d in
                Text(d).font(.mono).foregroundStyle(.secondary).lineLimit(1).truncationMode(.head)
                    .textSelection(.enabled)
            }
            StateCounts(needsYou: p.count(.needsYou), working: p.count(.working), unread: p.count(.unread))
        }
        .frame(maxWidth: .infinity)
    }
}
