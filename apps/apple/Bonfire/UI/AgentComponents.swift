import SwiftUI

// Native SwiftUI agent components aligned with docs/design-system.md §5.3 & §6:
// - OrbitSpinner: 3x3x3 rotating dot matrix with ember core (static frame under Reduce Motion)
// - ContextRingGauge: filled-track capacity gauge + tabular percentage (never reads as a spinner)

/// Signature 3×3×3 dot matrix orbit spinner with an ember centre dot (docs/design-system.md 5.3, 6).
/// Pauses cleanly under Reduce Motion or when `active == false`, drawing one crisp static frame.
struct OrbitSpinner: View {
    var size: CGFloat = 16
    var active: Bool = true

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.colorScheme) private var colorScheme

    private struct LatticePoint {
        let x: Double
        let y: Double
        let z: Double
        let isCenter: Bool
    }

    private static let points: [LatticePoint] = {
        var out: [LatticePoint] = []
        for ix in -1...1 {
            for iy in -1...1 {
                for iz in -1...1 {
                    out.append(LatticePoint(
                        x: Double(ix),
                        y: Double(iy),
                        z: Double(iz),
                        isCenter: ix == 0 && iy == 0 && iz == 0
                    ))
                }
            }
        }
        return out
    }()

    var body: some View {
        let animate = active && !reduceMotion
        let dotColor: Color = colorScheme == .dark ? Color(hex: 0xF3F2EE) : Color(hex: 0x171615)
        let emberColor: Color = colorScheme == .dark ? Color(hex: 0xF0924B) : Color(hex: 0xD97028)

        TimelineView(.animation(minimumInterval: 1.0 / 30.0, paused: !animate)) { ctx in
            let t = animate ? ctx.date.timeIntervalSinceReferenceDate : 0.65
            Canvas { context, canvasSize in
                let cx = canvasSize.width / 2
                let cy = canvasSize.height / 2
                let scale = min(canvasSize.width, canvasSize.height) * 0.27

                let ay = t * 1.15
                let ax = 0.48 + sin(t * 0.55) * 0.16
                let cosY = cos(ay), sinY = sin(ay)
                let cosX = cos(ax), sinX = sin(ax)

                struct Projected {
                    let sx: Double
                    let sy: Double
                    let depth: Double
                    let isCenter: Bool
                }

                var projected: [Projected] = []
                projected.reserveCapacity(Self.points.count)
                for p in Self.points {
                    let rx = p.x * cosY + p.z * sinY
                    let rz0 = -p.x * sinY + p.z * cosY
                    let ry = p.y * cosX - rz0 * sinX
                    let rz = p.y * sinX + rz0 * cosX
                    let perspective = 1.0 / (1.0 - rz * 0.14)
                    projected.append(Projected(
                        sx: cx + rx * scale * perspective,
                        sy: cy + ry * scale * perspective,
                        depth: rz,
                        isCenter: p.isCenter
                    ))
                }

                projected.sort { $0.depth < $1.depth }

                for p in projected {
                    let radius: Double
                    let fill: Color
                    if p.isCenter {
                        radius = max(1.4, size * 0.105)
                        fill = emberColor
                    } else {
                        let norm = (p.depth + 1.75) / 3.5
                        let clamped = min(1.0, max(0.0, norm))
                        radius = max(0.55, size * (0.042 + clamped * 0.028))
                        fill = dotColor.opacity(0.16 + clamped * 0.64)
                    }
                    let rect = CGRect(x: p.sx - radius, y: p.sy - radius, width: radius * 2, height: radius * 2)
                    context.fill(Path(ellipseIn: rect), with: .color(fill))
                }
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

/// Compact context capacity pill showing a filled-track circular gauge (`butt` stroke cap)
/// alongside its inline tabular percentage (`43%`) so it reads strictly as capacity,
/// never as a loading spinner (docs/design-system.md 2.3, 6).
struct ContextRingGauge: View {
    let used: UInt64
    let window: UInt64

    var body: some View {
        let fraction = contextFraction(used, window)
        let pct = Int((fraction * 100).rounded())
        let level = MeterLevel(fraction: fraction)
        let strokeColor: Color = level == .normal ? Color.textSecondary : level.color

        HStack(spacing: Space.xs) {
            ZStack {
                Circle()
                    .fill(Color.sunken)
                Circle()
                    .stroke(Color.lineStrong, lineWidth: 2)
                if fraction > 0 {
                    Circle()
                        .trim(from: 0, to: fraction)
                        .stroke(strokeColor, style: StrokeStyle(lineWidth: 2, lineCap: .butt))
                        .rotationEffect(.degrees(-90))
                }
            }
            .frame(width: 14, height: 14)

            Text("\(pct)%")
                .font(.rowMeta)
                .foregroundStyle(strokeColor)
                .contentTransition(.numericText(value: fraction))
        }
        .padding(.horizontal, Space.sm)
        .padding(.vertical, Space.xs)
        .frame(minHeight: 32)
        .background(Color.surface.opacity(0.85), in: Capsule())
        .overlay {
            Capsule().strokeBorder(Color.line, lineWidth: 0.5)
        }
        .motion(Motion.easeOut(Motion.base), value: fraction)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("上下文 \(pct)%")
    }
}
