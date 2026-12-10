import SwiftUI

/// Layout H on iPhone (docs/design-system.md 7.1): a single native `NavigationStack`
/// rooted at the unified Home screen (`HHomePage`). Projects, sessions, Fire Keeper,
/// machine details, and settings push natively with system back navigation and edge swipe.
struct HShell: View {
    let hubs: Hubs
    let updates: Updates
    let memory: SpaceViewMemory
    let starting: (String) -> Starting?

    private var spaceId: String { hubs.activeHub?.id ?? "" }
    private var nav: Navigator { memory.navigator(for: spaceId) }
    private var asks: HAsks { memory.asks(for: spaceId) }

    var body: some View {
        @Bindable var boundNav = nav
        NavigationStack(path: $boundNav.path) {
            HHomePage(hubs: hubs, spaceId: spaceId, memory: memory)
                .navigationDestination(for: Route.self) { destination($0) }
        }
        .environment(nav)
        .environment(asks)
        .onDisappear { memory.cancelAllClears() }
    }

    @ViewBuilder
    private func destination(_ route: Route) -> some View {
        switch route {
        case .project(let name, let at, let hubId, let projectId, .sessions):
            HProjectPage(hubs: hubs, name: name, at: at, hubId: hubId ?? spaceId, projectId: projectId)
        default:
            RouteView(hubs: hubs, route: route, wide: false, updates: updates, starting: starting)
        }
    }
}

extension View {
    /// Layout H's glass: interactive Liquid Glass; a solid surface with
    /// Reduce Transparency (ui-guidelines 4.7).
    func hGlass<S: Shape>(_ shape: S) -> some View { modifier(HGlass(shape: shape)) }
}

private struct HGlass<S: Shape>: ViewModifier {
    let shape: S
    @Environment(\.accessibilityReduceTransparency) private var solid

    func body(content: Content) -> some View {
        if solid {
            content
                .background(Color(uiColor: .secondarySystemBackground), in: shape)
                .overlay { shape.stroke(Color(uiColor: .separator), lineWidth: 0.5) }
        } else {
            content.glassEffect(.regular.interactive(), in: shape)
        }
    }
}
