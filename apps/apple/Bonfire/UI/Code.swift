import SwiftUI
import UIKit

/*
 * Code as agents show it (docs/ui-polish.md U11): blocks in answers with
 * their language, a copy button and line numbers; changes to files as
 * red and green lines. Both scroll sideways instead of wrapping.
 */

/// A fenced block from an answer.
struct CodeBlock: View {
    let code: String
    let language: String
    @State private var copied = 0

    var body: some View {
        let lines = code.components(separatedBy: "\n")
        let digits = String(lines.count).count
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(language).font(.caption.monospaced())
                Spacer()
                Button("复制", systemImage: copied > 0 ? "checkmark" : "doc.on.doc") {
                    UIPasteboard.general.string = code
                    copied += 1
                    Task {
                        try? await Task.sleep(for: .seconds(1.5))
                        copied = 0
                    }
                }
                .labelStyle(.iconOnly)
                .contentTransition(.symbolEffect(.replace))
                .buttonStyle(.borderless)
                .font(.caption)
                .sensoryFeedback(.success, trigger: copied) { _, new in new > 0 }
            }
            .foregroundStyle(.secondary)
            .padding(.leading, 12).padding(.trailing, 8).padding(.top, 6)
            ScrollView(.horizontal, showsIndicators: false) {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(lines.enumerated()), id: \.offset) { i, l in
                        HStack(alignment: .firstTextBaseline, spacing: 12) {
                            if lines.count > 1 {
                                Text("\(i + 1)").foregroundStyle(.tertiary)
                                    .frame(minWidth: CGFloat(digits) * 8, alignment: .trailing)
                            }
                            Text(l.isEmpty ? " " : l).fixedSize()
                        }
                    }
                }
                .font(.mono)
                .padding(.horizontal, 12).padding(.bottom, 10)
            }
        }
        .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 12))
        .animation(.snappy, value: copied)
    }
}

/// A change to a file (Item.diff): added lines on green, removed on red,
/// "⋯" where unchanged lines are left out. A long one shows its start
/// until asked for the rest.
struct DiffView: View {
    let diff: String
    @State private var all = false
    @State private var width: CGFloat = 0

    private static let shown = 60

    var body: some View {
        let lines = diff.components(separatedBy: "\n")
        let visible = all ? lines[...] : lines.prefix(Self.shown)
        VStack(alignment: .leading, spacing: 0) {
            ScrollView(.horizontal, showsIndicators: false) {
                Rows(minWidth: width) {
                    ForEach(Array(visible.enumerated()), id: \.offset) { _, l in row(l) }
                }
                .padding(.vertical, 6)
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
            if lines.count > Self.shown && !all {
                Button("显示全部 \(lines.count) 行") { withAnimation(.snappy) { all = true } }
                    .font(.caption.weight(.medium)).buttonStyle(.borderless)
                    .padding(.horizontal, 12).padding(.bottom, 8)
            }
        }
        .font(.mono)
        .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 10))
        .clipShape(.rect(cornerRadius: 10))
    }

    @ViewBuilder private func row(_ l: String) -> some View {
        let sign = l.first ?? " "
        if l.hasPrefix("@@") {
            // A hunk header says where; otherwise only that lines are left out.
            let header = l.dropFirst(2).trimmingCharacters(in: .whitespaces).replacing(/\s*@@.*$/, with: "")
            Text(header.isEmpty ? "⋯" : "⋯ " + header)
                .foregroundStyle(.tertiary)
                .padding(.horizontal, 12).padding(.vertical, 2)
        } else {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(sign == "+" ? "+" : sign == "-" ? "−" : " ")
                    .foregroundStyle(sign == "+" ? Color.green : sign == "-" ? Color.red : Color.secondary)
                Text(l.count > 1 ? String(l.dropFirst()) : " ").fixedSize()
                    .foregroundStyle(sign == " " ? Color.secondary : Color.primary)
            }
            .padding(.leading, 10).padding(.trailing, 12)
            .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
            .background(sign == "+" ? Color.green.opacity(0.14) : sign == "-" ? Color.red.opacity(0.14) : .clear)
        }
    }
}

/// Rows one above the other, all as wide as the widest of them and at
/// least minWidth: the colors of a diff's lines reach across.
private struct Rows: Layout {
    var minWidth: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let w = max(minWidth, subviews.map { $0.sizeThatFits(.unspecified).width }.max() ?? 0)
        let h = subviews.reduce(0) { $0 + $1.sizeThatFits(ProposedViewSize(width: w, height: nil)).height }
        return CGSize(width: w, height: h)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for s in subviews {
            let h = s.sizeThatFits(ProposedViewSize(width: bounds.width, height: nil)).height
            s.place(at: CGPoint(x: bounds.minX, y: y), proposal: ProposedViewSize(width: bounds.width, height: h))
            y += h
        }
    }
}
