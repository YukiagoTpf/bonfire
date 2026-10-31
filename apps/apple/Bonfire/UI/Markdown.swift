import SwiftUI

/// Markdown as agents write it: headings, lists, quotes, code blocks and
/// tables as blocks; bold, italics, code and links inline (the system's
/// parser). No third-party renderer.
struct Markdown: View {
    let text: String
    var font: Font = .body

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(MarkdownBlock.parse(text).enumerated()), id: \.offset) { _, b in
                block(b)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .tint(.primary)
    }

    @ViewBuilder private func block(_ b: MarkdownBlock) -> some View {
        switch b {
        case .heading(let level, let s):
            Text(inline(s)).font(level <= 1 ? .title3.bold() : level == 2 ? .headline : .subheadline.bold())
                .padding(.top, 4)
        case .paragraph(let s):
            Text(inline(s)).font(font)
        case .list(let rows):
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(rows.enumerated()), id: \.offset) { _, r in
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(r.marker).font(font).foregroundStyle(.secondary)
                            .frame(minWidth: 14, alignment: .trailing)
                        Text(inline(r.text)).font(font)
                    }
                    .padding(.leading, CGFloat(r.indent) * 16)
                }
            }
        case .quote(let s):
            HStack(spacing: 8) {
                RoundedRectangle(cornerRadius: 1).fill(.separator).frame(width: 3)
                Text(inline(s)).font(font).foregroundStyle(.secondary)
            }
            .fixedSize(horizontal: false, vertical: true)
        case .code(let s):
            ScrollView(.horizontal, showsIndicators: false) {
                Text(s).font(.mono).fixedSize()
                    .padding(10)
            }
            .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 10))
        case .rule:
            Divider()
        }
    }

    private func inline(_ s: String) -> AttributedString {
        let opts = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        var a = (try? AttributedString(markdown: s, options: opts)) ?? AttributedString(s)
        // Inline code in the mono face, on a light well.
        for run in a.runs where run.inlinePresentationIntent?.contains(.code) == true {
            a[run.range].font = .mono
            a[run.range].backgroundColor = Color(uiColor: .tertiarySystemFill)
        }
        for run in a.runs where run.link != nil {
            a[run.range].underlineStyle = .single
        }
        return a
    }
}

enum MarkdownBlock: Equatable {
    struct Row: Equatable {
        let indent: Int
        let marker: String
        let text: String
    }

    case heading(Int, String)
    case paragraph(String)
    case list([Row])
    case quote(String)
    /// Fenced code and tables, kept as typed.
    case code(String)
    case rule

    static func parse(_ text: String) -> [MarkdownBlock] {
        var out: [MarkdownBlock] = []
        var para: [String] = []
        var rows: [Row] = []
        var quote: [String] = []
        var table: [String] = []
        var fence: [String]?

        func flush() {
            if !para.isEmpty { out.append(.paragraph(para.joined(separator: "\n"))); para = [] }
            if !rows.isEmpty { out.append(.list(rows)); rows = [] }
            if !quote.isEmpty { out.append(.quote(quote.joined(separator: "\n"))); quote = [] }
            if !table.isEmpty { out.append(.code(table.joined(separator: "\n"))); table = [] }
        }

        for line in text.components(separatedBy: "\n") {
            let t = line.trimmingCharacters(in: .whitespaces)
            if var f = fence {
                if t.hasPrefix("```") {
                    out.append(.code(f.joined(separator: "\n")))
                    fence = nil
                } else {
                    f.append(line)
                    fence = f
                }
                continue
            }
            if t.hasPrefix("```") { flush(); fence = []; continue }
            if t.isEmpty { flush(); continue }
            if t.hasPrefix("|") { if table.isEmpty { flush() }; table.append(t); continue }
            if !table.isEmpty { flush() }
            if t == "---" || t == "***" || t == "___" { flush(); out.append(.rule); continue }
            if let h = heading(t) { flush(); out.append(h); continue }
            if t.hasPrefix(">") {
                if quote.isEmpty { flush() }
                quote.append(String(t.dropFirst()).trimmingCharacters(in: .whitespaces))
                continue
            }
            if let r = listRow(line) {
                if rows.isEmpty { flush() }
                rows.append(r)
                continue
            }
            if !rows.isEmpty, line.hasPrefix("  ") {
                // A wrapped list item.
                let last = rows.removeLast()
                rows.append(Row(indent: last.indent, marker: last.marker, text: last.text + "\n" + t))
                continue
            }
            if !rows.isEmpty || !quote.isEmpty { flush() }
            para.append(line)
        }
        if let f = fence { out.append(.code(f.joined(separator: "\n"))) }
        flush()
        return out
    }

    private static func heading(_ t: String) -> MarkdownBlock? {
        let hashes = t.prefix { $0 == "#" }.count
        guard (1...6).contains(hashes), t.dropFirst(hashes).first == " " else { return nil }
        return .heading(hashes, String(t.dropFirst(hashes + 1)))
    }

    private static func listRow(_ line: String) -> Row? {
        let spaces = line.prefix { $0 == " " }.count
        let t = line.dropFirst(spaces)
        for b in ["- ", "* ", "+ "] where t.hasPrefix(b) {
            var text = String(t.dropFirst(2))
            var marker = "•"
            if text.hasPrefix("[ ] ") { marker = "☐"; text.removeFirst(4) }
            else if text.hasPrefix("[x] ") || text.hasPrefix("[X] ") { marker = "☑"; text.removeFirst(4) }
            return Row(indent: spaces / 2, marker: marker, text: text)
        }
        let digits = t.prefix { $0.isNumber }
        if !digits.isEmpty, digits.count <= 3, t.dropFirst(digits.count).hasPrefix(". ") {
            return Row(indent: spaces / 2, marker: digits + ".", text: String(t.dropFirst(digits.count + 2)))
        }
        return nil
    }
}
