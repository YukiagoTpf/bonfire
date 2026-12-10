import Foundation
import SwiftUI
import Testing
@testable import Bonfire

/// The rules of the look that are logic (docs/ui-guidelines.md).
struct LookTests {
    /// Meters: quiet below 80%, a warning from 80%, danger from 95% (4.1).
    @Test func metersWarnFromEightyAndTurnRedFromNinetyFive() {
        #expect(MeterLevel(fraction: 0) == .normal)
        #expect(MeterLevel(fraction: 0.79) == .normal)
        #expect(MeterLevel(fraction: 0.8) == .warning)
        #expect(MeterLevel(fraction: 0.949) == .warning)
        #expect(MeterLevel(fraction: 0.95) == .danger)
        #expect(MeterLevel(fraction: 1) == .danger)
        #expect(MeterLevel(percent: 62) == .normal)
        #expect(MeterLevel(percent: 80) == .warning)
        #expect(MeterLevel(percent: 97) == .danger)
    }

    /// List rows move their time and dot under the title only at the
    /// accessibility sizes, where the title gets two lines (3.5).
    @Test func rowsStackAtAccessibilitySizes() {
        #expect(RowShape(.large) == .inline)
        #expect(RowShape(.xxxLarge) == .inline)
        #expect(RowShape(.accessibility1) == .stacked)
        #expect(RowShape(.accessibility5) == .stacked)
        #expect(RowShape(.large).titleLines == 1)
        #expect(RowShape(.accessibility3).titleLines == 2)
    }

    /// Layout-H bar icons stay well within their 44 pt glass circles and the
    /// F28 capsule avatar fits inside its 36 pt pill even at accessibility text
    /// sizes (docs/ui-guidelines.md 3.5, docs/layout.md 12.3).
    @Test func layoutHBarIconsStayWithin44PtCircles() {
        #expect(HBar.buttonSize == 44)
        #expect(HBar.cappedIconSize(20, max: HBar.actionIconMax) == 20)
        #expect(HBar.cappedIconSize(51, max: HBar.actionIconMax) == HBar.actionIconMax)
        #expect(HBar.actionIconMax < HBar.buttonSize)
        #expect(HSegment.avatarSize < HSegment.capsuleHeight)
    }

    /// Layout-H F28 capsule: tapping the Fire Keeper avatar while already on the
    /// Fire Keeper page opens the sidebar; tapping it from Agents goes back to
    /// Fire Keeper; tapping Agents goes to Agents (docs/layout.md 12.3).
    @Test func layoutHCapsuleTapAndThumbFollowsFinger() {
        #expect(HBar.capsuleTapAction(current: .fireKeeper, tapped: .fireKeeper) == .openSidebar)
        #expect(HBar.capsuleTapAction(current: .home, tapped: .fireKeeper) == .selectPage(.fireKeeper))
        #expect(HBar.capsuleTapAction(current: .sidebar, tapped: .fireKeeper) == .selectPage(.fireKeeper))
        #expect(HBar.capsuleTapAction(current: .fireKeeper, tapped: .home) == .selectPage(.home))
        #expect(HBar.capsuleTapAction(current: .home, tapped: .home) == .selectPage(.home))

        let start = HSegment.thumbFrame(progress: 0, avatarWidth: 36, agentsWidth: 84)
        #expect(start.offset == 0 && start.width == 36)
        let mid = HSegment.thumbFrame(progress: 0.5, avatarWidth: 36, agentsWidth: 84)
        #expect(mid.offset == 18 && mid.width == 60)
        let end = HSegment.thumbFrame(progress: 1, avatarWidth: 36, agentsWidth: 84)
        #expect(end.offset == 36 && end.width == 84)
        // Clamped when dragging sidebar in (< 0) or rubber-banding past Agents (> 1).
        let clampedLow = HSegment.thumbFrame(progress: -0.5, avatarWidth: 36, agentsWidth: 84)
        #expect(clampedLow.offset == 0 && clampedLow.width == 36)
        let clampedHigh = HSegment.thumbFrame(progress: 1.4, avatarWidth: 36, agentsWidth: 84)
        #expect(clampedHigh.offset == 36 && clampedHigh.width == 84)
    }

    /// The system's words stay out; the app's and the hub's go through (5.4).
    @Test func errorsInPlainWords() {
        #expect(plainReason(HubError(code: "env_offline", message: "那台电脑离线了")) == "那台电脑离线了")
        #expect(plainReason(HubError(code: "internal", message: "no welcome")) == nil)
        #expect(plainReason(URLError(.notConnectedToInternet)) == "网络不通")
        #expect(plainReason(URLError(.badServerResponse)) == nil)
        #expect(failure("没传上 GLM 的人设图", URLError(.timedOut)) == "没传上 GLM 的人设图：等了太久没有回应")
        #expect(failure("没传上 GLM 的人设图", URLError(.unknown)) == "没传上 GLM 的人设图，再试一次")
    }

    /// Design-system 4.1 palette tokens resolve to the exact light and dark hex
    /// values, working uses ember, and project colours match web `tokens.css`.
    @Test func paletteTokensMatchDesignSystem41AndWebProjectColors() {
        func hex(_ color: Color, dark: Bool) -> UInt32 {
            let traits = UITraitCollection(userInterfaceStyle: dark ? .dark : .light)
            let resolved = UIColor(color).resolvedColor(with: traits)
            var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
            resolved.getRed(&r, green: &g, blue: &b, alpha: &a)
            let ri = UInt32((r * 255).rounded())
            let gi = UInt32((g * 255).rounded())
            let bi = UInt32((b * 255).rounded())
            return (ri << 16) | (gi << 8) | bi
        }

        // Surfaces (4.1)
        #expect(hex(.tray, dark: false) == 0xF1F0EC)
        #expect(hex(.tray, dark: true) == 0x0D0D0C)
        #expect(hex(.bg, dark: false) == 0xF6F5F2)
        #expect(hex(.bg, dark: true) == 0x121211)
        #expect(hex(.surface, dark: false) == 0xFFFFFF)
        #expect(hex(.surface, dark: true) == 0x1A1918)
        #expect(hex(.raised, dark: false) == 0xFFFFFF)
        #expect(hex(.raised, dark: true) == 0x22211F)
        #expect(hex(.sunken, dark: false) == 0xEFECE6)
        #expect(hex(.sunken, dark: true) == 0x100F0E)

        // Five text tiers (3.3, 4.1)
        #expect(hex(.textPrimary, dark: false) == 0x171615)
        #expect(hex(.textPrimary, dark: true) == 0xF3F2EE)
        #expect(hex(.textSecondary, dark: false) == 0x5C5A55)
        #expect(hex(.textSecondary, dark: true) == 0xA6A39B)
        #expect(hex(.textTertiary, dark: false) == 0x78756E)
        #expect(hex(.textTertiary, dark: true) == 0x7A7770)
        #expect(hex(.textPlaceholder, dark: false) != hex(.textTertiary, dark: false))
        #expect(hex(.textDisabled, dark: false) != hex(.textPlaceholder, dark: false))

        // Semantic & states (4.1, 4.2)
        #expect(hex(.ink, dark: false) == 0x171615)
        #expect(hex(.ink, dark: true) == 0xF3F2EE)
        #expect(hex(.onInk, dark: false) == 0xFFFFFF)
        #expect(hex(.onInk, dark: true) == 0x171615)
        #expect(hex(.ember, dark: false) == 0xD97028)
        #expect(hex(.ember, dark: true) == 0xF0924B)
        #expect(hex(.needs, dark: false) == 0xE5484D)
        #expect(hex(.needsBadge, dark: false) == 0xC4282E)
        #expect(hex(.danger, dark: false) == 0xD1242F)
        #expect(hex(.danger, dark: true) == 0xFF6B63)
        #expect(hex(StateTone.working.dot, dark: false) == hex(.ember, dark: false))
        #expect(hex(StateTone.working.dot, dark: true) == hex(.ember, dark: true))

        // Project colours identical to apps/web/src/styles/tokens.css
        #expect(projectPalette == [
            0x4B6B94, 0x3B7A80, 0x4B6480, 0x5B5994, 0x70598F,
            0x875679, 0x965664, 0x80615A, 0x4B7561, 0x5F6678,
        ])
        #expect(projectPaletteDark == [
            0x3D587A, 0x30656A, 0x3D526A, 0x4B497B, 0x5D4977,
            0x724766, 0x804754, 0x6D514B, 0x3E6251, 0x505666,
        ])

        // 4-based spacing scale & tray radius (3.6)
        #expect([Space.xxs, Space.xs, Space.sm, Space.md, Space.lg, Space.xl, Space.xxl, Space.xxxl, Space.huge]
                == [2, 4, 6, 8, 12, 16, 20, 24, 32])
        #expect(Radius.tray == Radius.card + Space.trayPadding)
    }

    /// Design-system 5.1/5.2 motion durations and Reduce Motion resolution.
    @Test func motionTokensAndReduceMotionFallback() {
        #expect(Motion.instant == 0.08)
        #expect(Motion.fast == 0.14)
        #expect(Motion.base == 0.22)
        #expect(Motion.slow == 0.34)
        #expect(Motion.expressive == 0.42)
        #expect(Motion.reducedFade == 0.12)

        // Exits are 0.65-0.75x of enter (5.2).
        #expect(Motion.exitFast / Motion.fast >= 0.65 && Motion.exitFast / Motion.fast <= 0.75)
        #expect(Motion.exitBase / Motion.base >= 0.65 && Motion.exitBase / Motion.base <= 0.75)

        // Reduce Motion collapses springs to the 120 ms opacity fade, and optional() returns nil.
        #expect(Motion.resolve(Motion.bouncy, reduced: true) == Motion.reduced)
        #expect(Motion.resolve(Motion.sheet, reduced: false) == Motion.sheet)
        #expect(Motion.optional(Motion.sheet, reduced: true) == nil)
        #expect(Motion.optional(Motion.snappy, reduced: false) == Motion.snappy)
    }

    /// Design-system 3.5/4.2 row anatomy geometry and 16x16 status mark slot.
    @Test func rowAnatomySlotWidthsAndChildIndents() {
        #expect(HStateMark.slotSize == 16)
        #expect(RowLeadingSlot.mark.width == 16)
        #expect(RowLeadingSlot.avatarCompact.width == 28)
        #expect(RowLeadingSlot.avatar.width == 32)
        #expect(RowDensity.phone.spacing == 12)
        #expect(RowDensity.compact.spacing == 10)
        #expect(RowDensity.phone.childIndent(for: .mark) == 28)
        #expect(RowDensity.phone.childIndent(for: .avatar) == 44)
        #expect(RowDensity.compact.childIndent(for: .avatarCompact) == 38)
        #expect(HStateMarkKind.offline.label == "离线")
        #expect(HStateMarkKind.mostPressing([.offline, .idle]) == .idle)
        #expect(HStateMarkKind.mostPressing([.offline, .working]) == .working)
    }
}
