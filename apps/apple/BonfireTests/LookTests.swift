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
}
