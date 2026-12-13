import SwiftUI
import UIKit

// Design-system motion tokens and centralised Reduce Motion handling
// (docs/design-system.md 5.1, 5.2; docs/ui-guidelines.md 9.1, 9.2).
// Pages and components never hard-code durations, springs, or default
// `.smooth`/`.snappy` presets directly; every animation comes from `Motion`.

nonisolated enum Motion {
    // MARK: - Durations (seconds, design-system 5.1)

    /// 80 ms: press, popover/toast exit, menu highlight.
    static let instant: Double = 0.08
    /// 140 ms: hover, popover enter, chevron turn, icon swap.
    static let fast: Double = 0.14
    /// 220 ms: dialog enter, tab slider, row/tool expand, toast enter.
    static let base: Double = 0.22
    /// 340 ms: sheet/panel, page turn, approval card collapse.
    static let slow: Double = 0.34
    /// 420 ms: needs-you ring appear, done check, count change.
    static let expressive: Double = 0.42

    /// Exit durations are 0.65-0.75x of enter (design-system 5.2).
    static let exitFast: Double = 0.10
    static let exitBase: Double = 0.15

    /// Reduce Motion replaces displacement/scale/blur with a 120 ms opacity fade (design-system 5.2).
    static let reducedFade: Double = 0.12

    // MARK: - Curves & Springs (design-system 5.1)

    /// Default enter curve.
    static func easeOut(_ duration: Double = base) -> Animation {
        .easeOut(duration: duration)
    }

    /// Default exit curve.
    static func easeIn(_ duration: Double = exitBase) -> Animation {
        .easeIn(duration: duration)
    }

    /// Sheets, panels, page turns, card collapse — decisive, no bounce.
    static let sheet: Animation = .spring(response: 0.38, dampingFraction: 0.92)

    /// Sliders, switches, toggles, chevrons, controls — crisp settle.
    static let snappy: Animation = .spring(response: 0.28, dampingFraction: 0.86)

    /// Expressive bounce — ONLY for needs-you arrival, done check, and count change (design-system 5.1).
    static let bouncy: Animation = .spring(response: 0.35, dampingFraction: 0.62)

    /// Reduced-motion fallback: 120 ms opacity-only fade (design-system 5.2).
    static let reduced: Animation = .easeOut(duration: reducedFade)

    /// Hearth filament breathing loop: 3.2 s full cycle (1.6 s each way, design-system 5.3).
    static let hearthBreath: Animation = .easeInOut(duration: 1.6).repeatForever(autoreverses: true)

    /// Task list active-step spinner: 0.8 s continuous linear rotation (design-system 6, TaskList.tsx).
    static let spinner: Animation = .linear(duration: 0.8).repeatForever(autoreverses: false)

    // MARK: - Reduce Motion Resolution (design-system 5.2)

    /// Resolves `animation` to the 120 ms fade when Reduce Motion is enabled.
    static func resolve(_ animation: Animation, reduced: Bool) -> Animation {
        reduced ? Self.reduced : animation
    }

    /// Returns `nil` when Reduce Motion is enabled (for scroll or layout jumps
    /// that must snap cleanly instead of fading).
    static func optional(_ animation: Animation, reduced: Bool) -> Animation? {
        reduced ? nil : animation
    }

    /// Replaces displacement, scale, or blur transitions with opacity under Reduce Motion.
    static func transition(_ normal: AnyTransition, reduced: Bool) -> AnyTransition {
        reduced ? .opacity : normal
    }

    /// Runs `body` inside SwiftUI `withAnimation`, respecting Reduce Motion in one place.
    @MainActor
    @discardableResult
    static func animate<Result>(
        _ animation: Animation,
        reduced: Bool? = nil,
        _ body: () throws -> Result
    ) rethrows -> Result {
        let isReduced = reduced ?? UIAccessibility.isReduceMotionEnabled
        return try withAnimation(resolve(animation, reduced: isReduced), body)
    }

    /// Runs `body` with `animation`, or without animation when Reduce Motion is enabled.
    @MainActor
    @discardableResult
    static func animateOrSkip<Result>(
        _ animation: Animation,
        reduced: Bool? = nil,
        _ body: () throws -> Result
    ) rethrows -> Result {
        let isReduced = reduced ?? UIAccessibility.isReduceMotionEnabled
        return try withAnimation(optional(animation, reduced: isReduced), body)
    }
}

private struct MotionAnimationModifier<V: Equatable>: ViewModifier {
    let animation: Animation
    let value: V
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content.animation(Motion.resolve(animation, reduced: reduceMotion), value: value)
    }
}

private struct MotionTransitionModifier<T: Transition>: ViewModifier {
    let normal: T
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        if reduceMotion {
            content.transition(.opacity)
        } else {
            content.transition(normal)
        }
    }
}

extension View {
    /// Applies a `Motion` token while honouring `accessibilityReduceMotion` (design-system 5.1, 5.2).
    func motion<V: Equatable>(_ animation: Animation, value: V) -> some View {
        modifier(MotionAnimationModifier(animation: animation, value: value))
    }

    /// Applies a transition that degrades to opacity-only under Reduce Motion (design-system 5.2).
    func motionTransition<T: Transition>(_ transition: T) -> some View {
        modifier(MotionTransitionModifier(normal: transition))
    }

    /// Applies an `AnyTransition` that degrades to opacity-only under Reduce Motion (design-system 5.2).
    func motionTransition(_ transition: AnyTransition) -> some View {
        modifier(MotionAnyTransitionModifier(normal: transition))
    }
}

private struct MotionAnyTransitionModifier: ViewModifier {
    let normal: AnyTransition
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content.transition(Motion.transition(normal, reduced: reduceMotion))
    }
}

extension Binding {
    /// Attaches a `Motion` token to a binding, respecting Reduce Motion (design-system 5.1, 5.2).
    @MainActor
    func motion(_ animation: Animation) -> Binding<Value> {
        self.animation(Motion.resolve(animation, reduced: UIAccessibility.isReduceMotionEnabled))
    }
}
