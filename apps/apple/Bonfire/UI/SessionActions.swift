import SwiftUI

// What a long press or a swipe does to a session in the lists
// (docs/layout.md §11.5): mute, archive, rename, change the face, end, or
// for a leader stop its team. The menu and the swipe say the same
// (docs/ui-guidelines.md 7.2); the end is last and red, and confirmed (1.5, 6.1).

extension View {
    /// The long press's menu and, in a list, the swipes.
    func sessionActions(_ item: HubSession, hubs: Hubs, board: NoticeBoard,
                        onEnd: @escaping (HubSession) -> Void) -> some View {
        modifier(SessionActions(item: item, hubs: hubs, board: board, onEnd: onEnd))
    }

    /// Asks before ending a session or stopping a leader's team, then does.
    func endConfirmation(_ ending: Binding<HubSession?>, hubs: Hubs, board: NoticeBoard) -> some View {
        modifier(EndConfirmation(ending: ending, hubs: hubs, board: board))
    }
}

private struct SessionActions: ViewModifier {
    let item: HubSession
    let hubs: Hubs
    let board: NoticeBoard
    let onEnd: (HubSession) -> Void
    @Environment(\.appActions) private var actions

    private var hub: Hub? { hubs.hub(item.hubId) }
    private var key: String { item.session.ref.key }

    func body(content: Content) -> some View {
        content
            .contextMenu { menu }
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                if hub?.canFile == true {
                    Button { archive() } label: {
                        Label(archived ? "取消归档" : "归档", systemImage: archived ? "tray.and.arrow.up" : "archivebox")
                    }
                    .tint(.indigo)
                    Button { mute() } label: {
                        Label(item.session.muted ? "取消静音" : "静音", systemImage: item.session.muted ? "bell" : "bell.slash")
                    }
                    .tint(.gray)
                }
            }
    }

    private var archived: Bool { item.session.archivedAtMs > 0 }

    @ViewBuilder private var menu: some View {
        if let hub {
            if hub.canFile {
                Button(item.session.muted ? "取消静音" : "静音", systemImage: item.session.muted ? "bell" : "bell.slash") { mute() }
                Button(archived ? "取消归档" : "归档", systemImage: archived ? "tray.and.arrow.up" : "archivebox") { archive() }
            }
            if item.state == .unread {
                Button("标为看过", systemImage: "checkmark") { hubs.markSeen(item.hubId, key: key) }
            }
            if hub.canRename {
                Button("改名字", systemImage: "character.cursor.ibeam") { actions.rename(item.hubId, key) }
            }
            if hub.canSetEmoji {
                Button("换头像", systemImage: "face.smiling") { actions.changeAvatar(item.hubId, key) }
            }
            if item.running && hub.account.role == "owner" && hub.fleet.caps(item.session).end {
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
    }

    private func mute() {
        let on = !item.session.muted
        Task {
            await board.run(on ? "正在静音…" : "正在取消静音…", done: nil, failed: on ? "没静音" : "没取消静音") {
                await hubs.setMuted(item.hubId, key: key, on)
            }
        }
    }

    private func archive() {
        let on = !archived
        Task {
            await board.run(on ? "正在归档…" : "正在取消归档…", done: nil, failed: on ? "没归档" : "没取消归档") {
                await hubs.archive(item.hubId, key: key, on)
            }
        }
    }
}

private struct EndConfirmation: ViewModifier {
    @Binding var ending: HubSession?
    let hubs: Hubs
    let board: NoticeBoard

    func body(content: Content) -> some View {
        content.confirmationDialog(title, isPresented: Binding(get: { ending != nil }, set: { if !$0 { ending = nil } }),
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
