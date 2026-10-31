import SwiftUI

/// A session's page: its turns, the composer, and its cards.
struct SessionView: View {
    let hubs: Hubs
    let hub: Hub
    let key: String
    var onBack: (() -> Void)?

    var body: some View {
        let s = hub.fleet.sessions[key]
        VStack(spacing: 0) {
            PageHeader(title: s?.displayTitle ?? "会话", onBack: onBack) {
                if let s {
                    HStack(spacing: Space.s) {
                        StateDot(state: s.state, size: 7)
                        Text([stateLabel(s.state), agentLabel(s.agent), hub.fleet.machines[s.ref.machineID]?.name ?? ""]
                            .filter { !$0.isEmpty }.joined(separator: " · "))
                            .font(.label).foregroundStyle(Palette.textSecondary).lineLimit(1)
                    }
                }
            } actions: {
                EmptyView()
            }
            Spacer()
        }
        .background(Palette.page)
    }
}
