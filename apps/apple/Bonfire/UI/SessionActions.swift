import SwiftUI

// What a long press or a swipe does to a session in the lists
// (docs/layout.md §11.5): mute, archive, rename, change the face, end, or
// for a leader stop its team. The menu, the swipes and VoiceOver's actions
// say the same (docs/ui-guidelines.md 7.2, 10.2); the end is last and red,
// and confirmed (1.5, 6.1).

extension View {
    /// The long press's menu and, in a list, the swipes. `board` says how
    /// it went; `onEnd` asks before ending (endConfirmation), nil: no end
    /// here. `showProject`: the menu opens its project.
    func sessionActions(_ item: HubSession, hubs: Hubs, board: NoticeBoard?, showProject: Bool = false,
                        onEnd: ((HubSession) -> Void)?) -> some View {
        modifier(SessionActions(item: item, hubs: hubs, board: board, showProject: showProject, onEnd: onEnd))
    }

    /// Asks before ending a session or stopping a leader's team, then does.
    func endConfirmation(_ ending: Binding<HubSession?>, hubs: Hubs, board: NoticeBoard) -> some View {
        modifier(EndConfirmation(ending: ending, hubs: hubs, board: board))
    }
}

private struct SessionActions: ViewModifier {
    let item: HubSession
    let hubs: Hubs
    let board: NoticeBoard?
    let showProject: Bool
    let onEnd: ((HubSession) -> Void)?
    @Environment(\.appActions) private var actions
    @Environment(Navigator.self) private var nav: Navigator?

    private var hub: Hub? { item.stale ? nil : hubs.hub(item.hubId) }
    private var key: String { item.session.ref.key }
    private var archived: Bool { item.session.archivedAtMs > 0 }
    private var muted: Bool { item.session.muted }

    func body(content: Content) -> some View {
        content
            .contextMenu { menu }
            .swipeActions(edge: .leading) {
                if item.state == .unread {
                    // The system's grey: the state's green is for the state (4.3).
                    Button("标为看过", systemImage: "checkmark") { hubs.markSeen(item.hubId, key: key) }
                }
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                if hub?.canFile == true {
                    Button(archived ? "取消归档" : "归档", systemImage: archived ? "tray.and.arrow.up" : "archivebox") { archive() }
                        .tint(.indigo)
                    Button(muted ? "取消静音" : "静音", systemImage: muted ? "bell" : "bell.slash") { mute() }
                        .tint(.gray)
                }
            }
            .accessibilityActions {
                if item.state == .unread { Button("标为看过") { hubs.markSeen(item.hubId, key: key) } }
                if hub?.canFile == true {
                    Button(muted ? "取消静音" : "静音") { mute() }
                    Button(archived ? "取消归档" : "归档") { archive() }
                }
                if hub?.canRename == true { Button("改名字") { actions.rename(item.hubId, key) } }
                if hub?.canSetEmoji == true { Button("换头像") { actions.changeAvatar(item.hubId, key) } }
            }
    }

    @ViewBuilder private var menu: some View {
        if item.state == .unread {
            Button("标为看过", systemImage: "checkmark") { hubs.markSeen(item.hubId, key: key) }
        }
        if let hub {
            if hub.canFile {
                Button(muted ? "取消静音" : "静音", systemImage: muted ? "bell" : "bell.slash") { mute() }
                Button(archived ? "取消归档" : "归档", systemImage: archived ? "tray.and.arrow.up" : "archivebox") { archive() }
            }
            if hub.canRename {
                Button("改名字", systemImage: "character.cursor.ibeam") { actions.rename(item.hubId, key) }
            }
            if hub.canSetEmoji {
                Button("换头像", systemImage: "face.smiling") { actions.changeAvatar(item.hubId, key) }
            }
        }
        if showProject, let nav {
            let pid = item.projectId.isEmpty ? nil : item.projectId
            Button("打开项目 \(projectTitle(item.project))", systemImage: "folder") {
                nav.open(.project(item.project, at: KeeperPlace(item), hubId: pid != nil ? item.hubId : nil, projectId: pid))
            }
        }
        if !item.session.cwd.isEmpty {
            Button("复制目录", systemImage: "doc.on.doc") { UIPasteboard.general.string = item.session.cwd }
        }
        if let cmd = item.session.resumeCommand {
            Button("复制恢复命令", systemImage: "doc.on.doc") { UIPasteboard.general.string = cmd }
        }
        if let onEnd, let hub, item.running, hub.account.role == "owner", hub.fleet.caps(item.session).end {
            Section {
                if item.role == .leader && hub.canSteer {
                    Button("解散队伍", systemImage: "person.2.slash", role: .destructive) { onEnd(item) }
                } else {
                    Button("结束会话", systemImage: "stop.circle", role: .destructive) { onEnd(item) }
                        .disabled(item.state == .working)
                }
            }
        }
    }

    private func mute() {
        let on = !muted
        run(on ? "正在静音…" : "正在取消静音…", failed: on ? "没静音" : "没取消静音") {
            await hubs.setMuted(item.hubId, key: key, on)
        }
    }

    private func archive() {
        let on = !archived
        run(on ? "正在归档…" : "正在取消归档…", failed: on ? "没归档" : "没取消归档") {
            await hubs.archive(item.hubId, key: key, on)
        }
    }

    private func run(_ text: String, failed: String, _ work: @escaping () async -> String?) {
        Task {
            if let board {
                await board.run(text, done: nil, failed: failed, work)
            } else {
                _ = await work()
            }
        }
    }
}

private struct EndSessionEnvironmentKey: EnvironmentKey {
    static let defaultValue: ((HubSession) -> Void)? = nil
}

extension EnvironmentValues {
    var endSession: ((HubSession) -> Void)? {
        get { self[EndSessionEnvironmentKey.self] }
        set { self[EndSessionEnvironmentKey.self] = newValue }
    }
}

private struct EndConfirmation: ViewModifier {
    @Binding var ending: HubSession?
    let hubs: Hubs
    let board: NoticeBoard

    func body(content: Content) -> some View {
        content
            .environment(\.endSession) { ending = $0 }
            .confirmationDialog(title, isPresented: Binding(get: { ending != nil }, set: { if !$0 { ending = nil } }),
                                   titleVisibility: .visible, presenting: ending) { s in
            if isTeam(s) {
                Button("解散队伍", role: .destructive) { stopTeam(s) }
            } else {
                Button("结束会话", role: .destructive) { end(s, closePane: false) }
                Button("结束并关掉窗格", role: .destructive) { end(s, closePane: true) }
            }
        } message: { s in
            if isTeam(s) {
                Text("「\(s.goal)」的 Leader 和它的 Worker 都会结束，页签关掉，改动留在各自的目录里")
            } else {
                Text("「\(s.goal)」的 agent 会正常退出，对话留在已结束里，可以再恢复")
            }
        }
    }

    private var title: String { ending.map(isTeam) == true ? "解散队伍？" : "结束会话？" }

    private func isTeam(_ s: HubSession) -> Bool { s.role == .leader && hubs.hub(s.hubId)?.canSteer == true }

    private func end(_ s: HubSession, closePane: Bool) {
        Task {
            await board.run("正在结束会话…", done: nil, failed: "会话没结束") {
                await hubs.endSession(s.hubId, key: s.session.ref.key, closePane: closePane)
                    .map { "\($0)。再试一次，或者在电脑上退出 agent" }
            }
        }
    }

    private func stopTeam(_ s: HubSession) {
        Task {
            await board.run("正在解散队伍…", done: "已解散「\(s.goal)」的队伍", failed: "队伍没解散") {
                await hubs.stopTeam(s.hubId, key: s.session.ref.key)
            }
        }
    }
}
