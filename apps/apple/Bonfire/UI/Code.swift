import SwiftUI
import UIKit

/*
 * Code as agents show it (docs/ui-polish.md U11): blocks in answers with
 * their language, a copy button and line numbers; changes to files as
 * red and green lines. Both scroll sideways instead of wrapping.
 */

/// Layout and fold helpers shared between CodeBlock and unit tests.
enum CodeBlockLayout {
    static let previewLines = 24

    static func title(for language: String) -> String {
        let trimmed = language.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "代码" : trimmed
    }

    static func isFolded(totalLines: Int, expanded: Bool, streaming: Bool) -> Bool {
        !streaming && !expanded && totalLines > previewLines
    }

    static func visibleLineCount(totalLines: Int, expanded: Bool, streaming: Bool) -> Int {
        isFolded(totalLines: totalLines, expanded: expanded, streaming: streaming) ? previewLines : totalLines
    }

    static func toggleLabel(totalLines: Int, expanded: Bool) -> String {
        expanded ? "收起" : "显示全部 \(totalLines) 行"
    }

    static func wrapLabel(wrapped: Bool) -> String {
        wrapped ? "不换行" : "自动换行"
    }

    static func showsWrapToggle(language: String) -> Bool {
        !SyntaxHighlight.isDiffLanguage(language)
    }
}

/// A fenced block from an answer.
struct CodeBlock: View {
    let code: String
    let language: String
    var streaming = false
    @State private var expanded = false
    @State private var wrapped: Bool
    @State private var copied = 0

    init(code: String, language: String, streaming: Bool = false, defaultWrap: Bool = false) {
        self.code = code
        self.language = language
        self.streaming = streaming
        self._wrapped = State(initialValue: defaultWrap)
    }

    var body: some View {
        let headerTitle = CodeBlockLayout.title(for: language)
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 0) {
                Text(headerTitle).font(.caption.monospaced())
                Spacer()
                if CodeBlockLayout.showsWrapToggle(language: language) {
                    Button {
                        Motion.animate(Motion.easeOut(Motion.fast)) { wrapped.toggle() }
                    } label: {
                        Image(systemName: BonfireIcon.wrap.systemName)
                            .font(.caption)
                            .foregroundStyle(wrapped ? Color.textPrimary : Color.textSecondary)
                            .frame(width: 28, height: 28)
                            .background(wrapped ? Color.surfaceHover : Color.clear, in: Circle())
                            .frame(width: 44, height: 44)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(CodeBlockLayout.wrapLabel(wrapped: wrapped))
                    .accessibilityAddTraits(wrapped ? .isSelected : [])
                    .accessibilityIdentifier("codeBlock.wrap")
                }
                // A small icon, a 44-point tap (docs/ui-guidelines.md 2.2).
                Button("复制代码", systemImage: copied > 0 ? BonfireIcon.done.systemName : BonfireIcon.copy.systemName) {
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
                .frame(width: 44, height: 44).contentShape(.rect)
                .sensoryFeedback(.success, trigger: copied) { _, new in new > 0 }
            }
            .foregroundStyle(.secondary)
            .padding(.leading, 12).padding(.vertical, -6)

            if SyntaxHighlight.isDiffLanguage(language) {
                DiffView(diff: code, showsCard: false)
            } else {
                let highlighted = SyntaxHighlight.tokenize(code, language: language)
                let total = highlighted.count
                let folded = CodeBlockLayout.isFolded(totalLines: total, expanded: expanded, streaming: streaming)
                let count = CodeBlockLayout.visibleLineCount(totalLines: total, expanded: expanded, streaming: streaming)
                let hasToggle = !streaming && total > CodeBlockLayout.previewLines
                let codeLines = VStack(alignment: .leading, spacing: 2) {
                    ForEach(Array(highlighted.prefix(count).enumerated()), id: \.offset) { _, runs in
                        lineView(runs, wrapped: wrapped)
                    }
                }
                .font(.mono)
                .textSelection(.enabled)
                .padding(.horizontal, 12)
                .padding(.bottom, hasToggle ? 8 : 10)

                Group {
                    if wrapped {
                        codeLines.frame(maxWidth: .infinity, alignment: .leading)
                    } else {
                        ScrollView(.horizontal, showsIndicators: false) {
                            codeLines
                        }
                    }
                }
                .mask {
                    if folded {
                        VStack(spacing: 0) {
                            Color.black
                            LinearGradient(colors: [.black, .black.opacity(0.15)], startPoint: .top, endPoint: .bottom)
                                .frame(height: 28)
                        }
                    } else {
                        Rectangle()
                    }
                }

                if hasToggle {
                    Rectangle().fill(Color(uiColor: .separator).opacity(0.35)).frame(height: 0.5)
                    Button {
                        Motion.animate(Motion.snappy) { expanded.toggle() }
                    } label: {
                        Text(CodeBlockLayout.toggleLabel(totalLines: total, expanded: expanded))
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityHint(expanded ? "收起代码块" : "展开全部 \(total) 行代码")
                }
            }
        }
        .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 12))
        .clipShape(.rect(cornerRadius: 12))
        .motion(Motion.snappy, value: copied)
    }

    @ViewBuilder private func lineView(_ runs: [HighlightRun], wrapped: Bool) -> some View {
        let line: Text = if runs.isEmpty || (runs.count == 1 && runs[0].role == .plain) {
            Text((runs.first?.text).flatMap { $0.isEmpty ? nil : $0 } ?? " ")
        } else {
            Text(SyntaxHighlight.attributedLine(runs))
        }
        if wrapped {
            line
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        } else {
            line.fixedSize(horizontal: true, vertical: false)
        }
    }
}

/// A change to a file (Item.diff): added lines on green, removed on red,
/// "⋯" where unchanged lines are left out. A long one shows its start
/// until asked for the rest.
struct DiffView: View {
    let diff: String
    var showsCard = true
    @State private var all = false
    @State private var width: CGFloat = 0

    private static let shown = 60

    var body: some View {
        let lines = diff.components(separatedBy: "\n")
        let visible = all ? lines[...] : lines.prefix(Self.shown)
        let content = VStack(alignment: .leading, spacing: 0) {
            ScrollView(.horizontal, showsIndicators: false) {
                Rows(minWidth: width) {
                    ForEach(Array(visible.enumerated()), id: \.offset) { _, l in row(l) }
                }
                .padding(.vertical, 6)
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
            if lines.count > Self.shown && !all {
                Button("显示全部 \(lines.count) 行") { Motion.animate(Motion.snappy) { all = true } }
                    .font(.caption.weight(.medium)).buttonStyle(.borderless)
                    .frame(minHeight: 44)
                    .padding(.horizontal, 12)
            }
        }
        .font(.mono)
        .textSelection(.enabled)

        if showsCard {
            content
                .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 10))
                .clipShape(.rect(cornerRadius: 10))
        } else {
            content
        }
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
                    .foregroundStyle(sign == "+" ? Color.diffAdded : sign == "-" ? Color.diffRemoved : Color.secondary)
                Text(l.count > 1 ? String(l.dropFirst()) : " ").fixedSize()
                    .foregroundStyle(sign == " " ? Color.secondary : Color.primary)
            }
            .padding(.leading, Space.lg).padding(.trailing, 12)
            .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
            .background(sign == "+" ? Color.diffAdded.opacity(0.14) : sign == "-" ? Color.diffRemoved.opacity(0.14) : .clear)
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

typealias ChangedFile = Bonfire_V1_ChangedFile

/// What the session's directory changed, as git sees it: the files, each
/// opening its diff (docs/features.md §3.6). A section of a list: the
/// session page's Edits tab, or its right-hand column on a wide page.
struct ChangesSections: View {
    let model: SessionModel
    /// A title of its own over the files (the right-hand column).
    var header = false
    let onPick: (ChangedFile) -> Void

    @State private var list: Bonfire_V1_ChangeList?
    @State private var error: String?
    @State private var loading = false

    var body: some View {
        Section {
            if let error {
                NoticeLine(kind: .error, text: "没取到改动：" + error,
                           action: NoticeAction(label: "重新取改动") { Task { await load() } })
                    .font(.subheadline)
            } else if let list, !list.note.isEmpty {
                NoticeLine(kind: .info, text: list.note).font(.subheadline)
            } else if let list, list.files.isEmpty {
                Text("没有改动").font(.subheadline).foregroundStyle(.secondary)
            } else if let list {
                ForEach(list.files, id: \.path) { f in
                    Button { onPick(f) } label: {
                        HStack {
                            ChangeRow(file: f)
                            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                                .accessibilityHidden(true)
                        }
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                }
            } else {
                ProgressView().frame(maxWidth: .infinity)
            }
        } header: {
            HStack {
                if header {
                    Text("改动").font(.subheadline.weight(.semibold)).foregroundStyle(Color.primary)
                } else if let list, !list.files.isEmpty {
                    Text("\(list.files.count) 个文件").font(.subheadline).foregroundStyle(.secondary)
                }
                Spacer()
                // A failure has its own retry (ui-guidelines 5.10).
                if error == nil {
                    Button("刷新改动", systemImage: "arrow.clockwise") { Task { await load() } }
                        .labelStyle(.iconOnly)
                        .frame(width: 44, height: 44).contentShape(.rect)
                        .disabled(loading)
                }
            }
            .textCase(nil)
        } footer: {
            if let list, list.more { Text("改动的文件太多，只列出前 \(list.files.count) 个") }
        }
        .task { await load() }
    }

    private func load() async {
        loading = true
        let (l, e) = await model.listChanges()
        list = l
        error = l == nil ? (e ?? "电脑没有回应") : nil
        loading = false
    }
}

private struct ChangeRow: View {
    let file: ChangedFile

    var body: some View {
        let name = (file.path as NSString).lastPathComponent
        let dir = (file.path as NSString).deletingLastPathComponent
        HStack(spacing: 10) {
            Image(systemName: symbol).foregroundStyle(tint).frame(width: 20)
            VStack(alignment: .leading, spacing: 2) {
                Text(name).font(.body.monospaced()).lineLimit(1).truncationMode(.middle)
                if !dir.isEmpty { Text(dir).font(.caption).foregroundStyle(.secondary).lineLimit(1).truncationMode(.head) }
            }
            Spacer(minLength: 6)
            if file.linesAdded + file.linesRemoved > 0 {
                HStack(spacing: 4) {
                    Text("+\(file.linesAdded)").foregroundStyle(Color.diffAdded)
                    Text("−\(file.linesRemoved)").foregroundStyle(Color.diffRemoved)
                }
                .font(.caption.monospacedDigit())
            }
        }
    }

    private var symbol: String {
        switch file.status {
        case "added", "untracked": "plus.circle"
        case "deleted": "minus.circle"
        case "renamed": "arrow.right.circle"
        default: "plusminus.circle"
        }
    }

    private var tint: Color {
        switch file.status {
        case "added", "untracked": .diffAdded
        case "deleted": .diffRemoved
        default: .secondary
        }
    }
}

/// One file's diff, full page.
struct FileDiffPage: View {
    let file: ChangedFile

    var body: some View {
        ScrollView {
            Group {
                if !file.diff.isEmpty {
                    DiffView(diff: file.diff)
                } else {
                    Text(file.binary ? "二进制文件" : file.status == "deleted" ? "已删除" : "太大，没显示")
                        .font(.subheadline).foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity).padding(.top, 40)
                }
            }
            .padding(12)
        }
        .navigationTitle((file.path as NSString).lastPathComponent)
        .navigationSubtitle(file.path)
        .navigationBarTitleDisplayMode(.inline)
    }
}
