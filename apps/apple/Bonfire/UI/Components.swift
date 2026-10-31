import SwiftUI

/// A session's state as a dot. "Needs you" sends out a fading ring once a
/// second; "working" wears a still halo; the rest are plain
/// (docs/architecture.md §6.3). The rings are overlays, so they do not
/// disturb the row around them.
struct StateDot: View {
    let state: SessionState
    var size: CGFloat = 10

    var body: some View {
        let color = StateTone.of(state).dot
        Circle().fill(color).frame(width: size, height: size)
            .overlay {
                switch state {
                case .needsYou:
                    TimelineView(.animation) { t in
                        let p = t.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1)
                        let ease = 1 - (1 - p) * (1 - p)
                        Circle().stroke(color.opacity(0.6 * (1 - ease)), lineWidth: 1.5)
                            .frame(width: size * (1 + 1.2 * ease), height: size * (1 + 1.2 * ease))
                    }
                case .working:
                    Circle().stroke(color.opacity(0.45), lineWidth: 1.5).frame(width: size * 1.7, height: size * 1.7)
                default:
                    EmptyView()
                }
            }
            .accessibilityLabel(stateLabel(state))
    }
}

/// A white card on the page.
struct Panel<Content: View>: View {
    var border: Color?
    @ViewBuilder var content: Content

    var body: some View {
        content
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.card, in: .rect(cornerRadius: Radius.card))
            .overlay {
                if let border { RoundedRectangle(cornerRadius: Radius.card).strokeBorder(border, lineWidth: 1) }
            }
    }
}

/// A hairline between rows, starting at the text column.
struct Hairline: View {
    var leading: CGFloat = 0

    var body: some View {
        Rectangle().fill(Palette.separator).frame(height: 0.5).padding(.leading, leading)
    }
}

/// A group's title above its card: small, bold, grey.
struct SectionHeader<Trailing: View>: View {
    let text: String
    @ViewBuilder var trailing: Trailing

    var body: some View {
        HStack(spacing: Space.m) {
            Text(text).font(.sectionHeader).foregroundStyle(Palette.textSecondary)
            trailing
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Space.xs)
        .padding(.top, Space.xl)
        .padding(.bottom, Space.m)
    }
}

extension SectionHeader where Trailing == EmptyView {
    init(_ text: String) {
        self.text = text
        trailing = EmptyView()
    }
}

/// A count that rolls when it changes.
struct CountBadge: View {
    let n: Int
    let color: Color

    var body: some View {
        Text(n > 99 ? "99+" : "\(n)")
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(.white)
            .contentTransition(.numericText(value: Double(n)))
            .padding(.horizontal, 6)
            .frame(minWidth: 20, minHeight: 20)
            .background(color, in: .capsule)
            .animation(Motion.snappy, value: n)
    }
}

/// A pill button. Emphasized ones are ink; the rest are quiet chips. Busy
/// shows a small spinner in place of the label.
struct Pill: View {
    let label: String
    var emphasized = false
    var enabled = true
    var busy = false
    var color: Color?
    let action: () -> Void

    var body: some View {
        let fg = emphasized || color != nil ? Palette.onInk : Palette.text
        Button(action: action) {
            ZStack {
                Text(label).font(.system(size: 14, weight: .medium)).lineLimit(1).opacity(busy ? 0 : 1)
                if busy { ProgressView().controlSize(.small).tint(fg) }
            }
            .foregroundStyle(fg.opacity(enabled ? 1 : 0.6))
            .padding(.horizontal, 14)
            .frame(height: 36)
            .background((color ?? (emphasized ? Palette.ink : Palette.chip)).opacity(enabled ? 1 : 0.5), in: .capsule)
            .contentShape(.capsule)
        }
        .buttonStyle(PressStyle())
        .disabled(!enabled || busy)
        .animation(Motion.snappy, value: enabled)
        .animation(Motion.snappy, value: busy)
    }
}

/// Shrinks a little while pressed.
struct PressStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(configuration.isPressed ? 0.96 : 1)
            .opacity(configuration.isPressed ? 0.85 : 1)
            .animation(Motion.snappy, value: configuration.isPressed)
    }
}

/// A round icon button on a soft fill.
struct RoundIcon: View {
    let systemName: String
    let label: String
    var size: CGFloat = 40
    var fill: Color = Palette.card
    var tint: Color = Palette.text
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: systemName)
                .font(.system(size: size * 0.4, weight: .semibold))
                .foregroundStyle(tint)
                .frame(width: size, height: size)
                .background(fill, in: .circle)
                .contentShape(.circle)
        }
        .buttonStyle(PressStyle())
        .accessibilityLabel(label)
    }
}

/// A small rounded tag.
struct Tag: View {
    let text: String
    var color: Color = Palette.textSecondary
    var fill: Color = Palette.chip

    init(_ text: String, color: Color = Palette.textSecondary, fill: Color = Palette.chip) {
        self.text = text
        self.color = color
        self.fill = fill
    }

    var body: some View {
        Text(text).font(.system(size: 11, weight: .medium)).foregroundStyle(color).lineLimit(1)
            .padding(.horizontal, 6).padding(.vertical, 1)
            .background(fill, in: .rect(cornerRadius: Radius.badge))
    }
}

/// A text field on a soft well, for answers, reasons and links.
struct WellField: View {
    let placeholder: String
    @Binding var text: String
    var secret = false
    var axis: Axis = .horizontal

    var body: some View {
        Group {
            if secret {
                // A password prompt: never shown, never kept.
                SecureField(placeholder, text: $text)
            } else {
                TextField(placeholder, text: $text, axis: axis)
            }
        }
        .font(.secondary)
        .foregroundStyle(Palette.text)
        .padding(.horizontal, Space.l)
        .padding(.vertical, 11)
        .frame(minHeight: 44)
        .background(Palette.well, in: .rect(cornerRadius: Radius.control))
    }
}

/// A page's top: back (when there is somewhere to go back to), a title with
/// an optional line under it, and actions on the right.
struct PageHeader<Subtitle: View, Actions: View>: View {
    let title: String
    var onBack: (() -> Void)?
    @ViewBuilder var subtitle: Subtitle
    @ViewBuilder var actions: Actions

    var body: some View {
        HStack(spacing: Space.l) {
            if let onBack {
                RoundIcon(systemName: "chevron.left", label: "返回", action: onBack)
            }
            VStack(alignment: .leading, spacing: 1) {
                Text(title).font(.heading).foregroundStyle(Palette.text).lineLimit(1)
                subtitle
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: Space.m) { actions }
        }
        .padding(.horizontal, Space.l)
        .padding(.vertical, Space.m)
    }
}

extension PageHeader where Subtitle == EmptyView {
    init(title: String, onBack: (() -> Void)?, @ViewBuilder actions: () -> Actions) {
        self.title = title
        self.onBack = onBack
        subtitle = EmptyView()
        self.actions = actions()
    }
}
