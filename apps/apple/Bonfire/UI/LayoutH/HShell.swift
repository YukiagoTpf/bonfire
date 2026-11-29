import SwiftUI

/// The strip's pages, left to right.
enum HPage: Int, Hashable {
    case sidebar, fireKeeper, home
}

/// Where the strip is as the finger moves it. The bar reads it every
/// frame; the pages do not, so they are not redrawn while it slides.
@Observable
final class StripMotion {
    /// The strip's offset, from its leading edge.
    var offset: CGFloat = 0
    /// A page's width, and the sidebar's.
    var width: CGFloat = 1
    var sidebarWidth: CGFloat = 1

    /// 0 on the Fire Keeper, 1 on the home; −1 with the sidebar all in.
    var progress: CGFloat {
        let x = offset - sidebarWidth
        return x < 0 ? max(-1, x / sidebarWidth) : min(1, x / width)
    }

    /// The page nearest the offset now.
    var nearest: HPage {
        progress < -0.5 ? .sidebar : progress < 0.5 ? .fireKeeper : .home
    }
}

/// Layout H on a phone (docs/layout.md 12.3): one strip, sidebar | Fire Keeper |
/// home, opening on the Fire Keeper. It follows the finger: a fling or past
/// half turns the page, else it springs back; the bar's switch and buttons
/// do the same. Sessions and the sidebar's pages are pushed over the
/// strip, which stays as it was underneath (scroll, drafts), and come back
/// with the system's own edge swipe. Vertical scrolling never turns a page.
struct HShell: View {
    let hubs: Hubs
    let updates: Updates
    @Bindable var nav: Navigator
    let starting: (String) -> Starting?

    @Environment(\.appActions) private var actions
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var position = ScrollPosition(id: HPage.fireKeeper)
    /// The page the strip rests on.
    @State private var page = HPage.fireKeeper
    @State private var motion = StripMotion()
    @State private var asks = HAsks()
    /// The strip has been put on the Fire Keeper once it had its size.
    @State private var placed = false
    /// No finger on the strip and nothing animating it.
    @State private var resting = true

    var body: some View {
        NavigationStack(path: $nav.path) {
            strip
                .toolbar(.hidden, for: .navigationBar)
                .navigationTitle(page == .home ? HNames.agents : HNames.fireKeeper)
                .navigationDestination(for: Route.self) { RouteView(hubs: hubs, route: $0, wide: false, starting: starting) }
        }
        .environment(nav)
        .environment(asks)
        // The answered rows' delayed clears die with the shell.
        .onDisappear { asks.cancelClears() }
    }

    private var strip: some View {
        GeometryReader { geo in
            let w = geo.size.width
            let sw = min(w * 0.84, 360)
            ScrollView(.horizontal) {
                HStack(spacing: 0) {
                    HSidebar(hubs: hubs, updates: updates)
                        .frame(width: sw)
                        .inert(page != .sidebar)
                        .id(HPage.sidebar)
                    HFireKeeperPage(hubs: hubs, onAgents: { go(.home) })
                        .frame(width: w)
                        .inert(page != .fireKeeper)
                        // The sidebar in: a tap on what shows of the page takes it back.
                        .overlay {
                            if page == .sidebar {
                                Color.clear.contentShape(.rect)
                                    .onTapGesture { go(.fireKeeper) }
                                    .accessibilityHidden(true)
                            }
                        }
                        .id(HPage.fireKeeper)
                    HHomePage(hubs: hubs)
                        .frame(width: w)
                        .inert(page != .home)
                        .id(HPage.home)
                }
                .scrollTargetLayout()
                // Depth: the pages lie over the sidebar, their edge shadowed as it comes in.
                .background(alignment: .leading) {
                    StripShadow(motion: motion).frame(width: 2 * w).offset(x: sw)
                }
            }
            .scrollTargetBehavior(.viewAligned(limitBehavior: .always))
            .scrollPosition($position)
            .scrollIndicators(.hidden)
            .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
            .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.x } action: { _, x in
                motion.offset = x
                // Moved with no finger on it (put in place, the window resized): rests there.
                if resting { settle() }
            }
            // Shown once it is on the Fire Keeper: no flash of the sidebar.
            .opacity(placed ? 1 : 0)
            .task {
                // Laid out: put it on the Fire Keeper once (an initial scroll
                // position or anchor does not take on this strip).
                guard !placed else { return }
                try? await Task.sleep(for: .milliseconds(30))
                placed = true
                position.scrollTo(id: HPage.fireKeeper)
            }
            .onScrollPhaseChange { _, phase in
                resting = phase == .idle
                if resting { settle() }
            }
            .safeAreaBar(edge: .top) {
                HBar(motion: motion, homeDot: HHome(hubs.listed()).asking > 0,
                     onSidebar: { go(.sidebar) },
                     onPage: { go($0) },
                     onNew: { actions.newSession?(NewSessionSeed()) },
                     onDispatch: { actions.askKeeper(KeeperAsk()) })
            }
            .onAppear {
                motion.width = w
                motion.sidebarWidth = sw
            }
            .onChange(of: w) { _, new in
                motion.width = new
                motion.sidebarWidth = min(new * 0.84, 360)
                position.scrollTo(id: page)
            }
        }
        .sensoryFeedback(.selection, trigger: page)
        .onChange(of: page) { old, _ in
            if old == .fireKeeper { hideKeyboard() }
            AccessibilityNotification.ScreenChanged().post()
        }
    }

    /// Turns to a page, with the system's spring (none with Reduce Motion).
    private func go(_ p: HPage) {
        hideKeyboard()
        // Moving: not settled on the way, only where it lands.
        if !reduceMotion { resting = false }
        withAnimation(reduceMotion ? nil : .smooth(duration: 0.38)) { position.scrollTo(id: p) }
        page = p
    }

    /// The strip came to rest: the page it rests on.
    private func settle() {
        let p = motion.nearest
        if p != page { page = p }
    }
}

/// The pages' edge over the sidebar, darker as it comes in; alone in
/// reading the motion, so only it redraws.
private struct StripShadow: View {
    let motion: StripMotion

    var body: some View {
        Color(uiColor: .systemBackground)
            .shadow(color: .black.opacity(0.18 * Double(max(0, -motion.progress))), radius: 18)
            .accessibilityHidden(true)
    }
}

extension View {
    /// A page not on screen: not to be tapped, nor read (ui-guidelines 10.3).
    func inert(_ on: Bool) -> some View {
        allowsHitTesting(!on).accessibilityHidden(on)
    }
}

/// The strip's one bar over both pages (docs/layout.md 12.3): the avatar that
/// brings the sidebar in, 「Fire Keeper | Agents」 whose selection follows the
/// finger, and one button that turns from 「新建会话」 into 「派活」 as the
/// pages move. Glass, in one container, so the pieces read as one bar;
/// solid with Reduce Transparency (ui-guidelines 4.7).
struct HBar: View {
    /// Round bar buttons stay 44 pt; cap their icons so accessibility text
    /// sizes never push them past the circle (docs/ui-guidelines.md 3.5).
    static let buttonSize: CGFloat = 44
    static let sidebarIconMax: CGFloat = 26
    static let actionIconMax: CGFloat = 24
    static func cappedIconSize(_ scaled: CGFloat, max cap: CGFloat) -> CGFloat { min(scaled, cap) }

    let motion: StripMotion
    let homeDot: Bool
    let onSidebar: () -> Void
    let onPage: (HPage) -> Void
    let onNew: () -> Void
    let onDispatch: () -> Void

    @ScaledMetric(relativeTo: .title2) private var sidebarIcon: CGFloat = 22
    @ScaledMetric(relativeTo: .title3) private var actionIcon: CGFloat = 20

    var body: some View {
        let p = motion.progress
        let onHome = p >= 0.5
        GlassEffectContainer(spacing: 12) {
            HStack(spacing: 12) {
                Button(action: onSidebar) {
                    Image(systemName: "person.crop.circle.fill")
                        .symbolRenderingMode(.hierarchical)
                        .font(.system(size: Self.cappedIconSize(sidebarIcon, max: Self.sidebarIconMax)))
                        .frame(width: Self.buttonSize, height: Self.buttonSize)
                        .contentShape(.circle)
                }
                .buttonStyle(.plain)
                .hGlass(.circle)
                .accessibilityLabel("打开侧边栏：项目、电脑和管理")

                Spacer(minLength: 0)
                // What the margins (16), the round buttons (44), the four gaps
                // around the spacers (12) and the switch's own padding (4 + 4)
                // leave: at large text sizes the switch narrows and its words
                // shrink, else the bar outgrows the screen and pushes the
                // strip aside (3.5).
                HSegment(progress: max(0, min(1, p)), dot: homeDot,
                         widest: max(56, (motion.width - 2 * (16 + Self.buttonSize) - 4 * 12 - 8) / 2), onSelect: onPage)
                Spacer(minLength: 0)

                Button(action: onHome ? onDispatch : onNew) {
                    Image(systemName: onHome ? "bubble.left" : "plus")
                        .contentTransition(.symbolEffect(.replace))
                        .font(.system(size: Self.cappedIconSize(actionIcon, max: Self.actionIconMax), weight: .medium))
                        .frame(width: Self.buttonSize, height: Self.buttonSize)
                        .contentShape(.circle)
                }
                .buttonStyle(.plain)
                .hGlass(.circle)
                .animation(.smooth, value: onHome)
                .accessibilityLabel(onHome ? "派活给一个 Smith" : "新建会话")
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 2).padding(.bottom, 6)
        // What scrolls under the bar fades out behind it, in the colour of
        // the page beneath (ui-guidelines 8.8): no words sharp between the glass.
        .background { BarBackdrop(motion: motion) }
        // With the sidebar coming in, the bar goes with its page.
        .offset(x: max(0, -p) * motion.sidebarWidth)
        .opacity(1 - Double(max(0, -p)) * 0.9)
    }
}

/// Behind the bar: the page's own colour from the top of the screen,
/// fading out just under the bar; the Fire Keeper's warm, the home's grouped
/// grey, mixed as the strip slides.
private struct BarBackdrop: View {
    let motion: StripMotion
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let home = Double(max(0, min(1, motion.progress)))
        ZStack {
            fade(Color(uiColor: .systemBackground))
                .overlay { fade(Color.ember.opacity(scheme == .dark ? 0.16 : 0.10)) }
                .opacity(1 - home)
            fade(Color(uiColor: .systemGroupedBackground)).opacity(home)
        }
        .padding(.bottom, -16)
        .ignoresSafeArea(edges: .top)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }

    private func fade(_ c: Color) -> some View {
        LinearGradient(stops: [.init(color: c, location: 0), .init(color: c, location: 0.6), .init(color: c.opacity(0), location: 1)],
                       startPoint: .top, endPoint: .bottom)
    }
}

/// 「Fire Keeper | Agents」 on glass: the selection a lens that sits where the
/// strip is, between the two while it slides. Two buttons to VoiceOver,
/// the one shown selected.
struct HSegment: View {
    /// 0 the Fire Keeper, 1 the home.
    let progress: CGFloat
    let dot: Bool
    /// The widest a half may be, so the bar fits the screen.
    var widest: CGFloat = .infinity
    let onSelect: (HPage) -> Void

    @ScaledMetric(relativeTo: .subheadline) private var scaled: CGFloat = 104
    private var segment: CGFloat { min(scaled, widest) }
    @Environment(\.accessibilityReduceTransparency) private var solid

    var body: some View {
        let selected = progress < 0.5 ? HPage.fireKeeper : .home
        ZStack(alignment: .leading) {
            Capsule()
                .fill(solid ? Color(uiColor: .systemBackground) : Color.primary.opacity(0.1))
                .frame(width: segment, height: 36)
                .offset(x: progress * segment)
                .accessibilityHidden(true)
            HStack(spacing: 0) {
                item(HNames.fireKeeper, page: .fireKeeper, on: selected == .fireKeeper, dot: false)
                item(HNames.agents, page: .home, on: selected == .home, dot: dot)
            }
        }
        .padding(4)
        .hGlass(.capsule)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("页面")
    }

    private func item(_ title: String, page: HPage, on: Bool, dot: Bool) -> some View {
        Button { onSelect(page) } label: {
            HStack(spacing: 4) {
                Text(title).lineLimit(1).minimumScaleFactor(0.4)
                if dot { HAskDot(size: 7).frame(width: 8, height: 8) }
            }
            .font(.subheadline.weight(on ? .semibold : .regular))
            .foregroundStyle(on ? Color.primary : Color.secondary)
            .frame(width: segment, height: 36)
            .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(dot ? "\(title)，\(askSpoken())" : title)
        .accessibilityAddTraits(on ? .isSelected : [])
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
