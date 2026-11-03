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
            Text(inline(s)).font(level <= 1 ? .title2.bold() : level == 2 ? .title3.weight(.semibold) : .headline)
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
        case .code(let s, let language):
            CodeBlock(code: s, language: language)
        case .table(let rows):
            table(rows)
        case .rule:
            Divider()
        }
    }

    /// A table, the first row its header. It fits the width there is, the
    /// text wrapping in its cells; only one too wide for that even with
    /// its wide columns narrowed scrolls sideways (docs/ui-polish.md §4, F8).
    private func table(_ rows: [[String]]) -> some View {
        ViewThatFits(in: .horizontal) {
            tableGrid(rows, narrowest: true)
            ScrollView(.horizontal, showsIndicators: false) {
                tableGrid(rows, narrowest: false)
            }
        }
    }

    private func tableGrid(_ rows: [[String]], narrowest: Bool) -> some View {
        let n = rows.map(\.count).max() ?? 0
        return TableLayout(columns: n, narrowest: narrowest) {
            ForEach(Array(rows.enumerated()), id: \.offset) { i, row in
                ForEach(0..<n, id: \.self) { c in
                    Text(inline(c < row.count ? row[c] : ""))
                        .font(i == 0 ? font.weight(.semibold) : font)
                }
            }
            Divider().layoutValue(key: TableLayout.Rule.self, value: true)
        }
        .padding(.vertical, 2)
    }

    private func inline(_ s: String) -> AttributedString {
        let opts = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        var a = (try? AttributedString(markdown: CJKEmphasis.fix(s), options: opts)) ?? AttributedString(s)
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

/// A table's cells, row by row, and a rule under the header. Columns are
/// as wide as their text; when the table must fit a width, the widest are
/// narrowed first, down to minColumn. Each row is as tall as its tallest
/// cell at those widths, so wrapped text never runs into the next row.
struct TableLayout: Layout {
    let columns: Int
    /// With no width proposed: the narrowest the table may be, so that
    /// ViewThatFits can tell whether it fits; or else each column as wide
    /// as its text up to maxColumn, for a table that scrolls.
    let narrowest: Bool

    static let minColumn: CGFloat = 80
    static let maxColumn: CGFloat = 240
    private let hSpacing: CGFloat = 14
    private let vSpacing: CGFloat = 7

    /// Marks the header's rule among the subviews.
    struct Rule: LayoutValueKey { static let defaultValue = false }

    private struct Plan {
        var widths: [CGFloat]
        var heights: [CGFloat]
        var rule: CGFloat
        var size: CGSize
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        plan(proposal.width, subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let p = plan(bounds.width, subviews)
        let cells = subviews.filter { !$0[Rule.self] }
        var y = bounds.minY
        for (r, h) in p.heights.enumerated() {
            var x = bounds.minX
            for (c, w) in p.widths.enumerated() {
                let k = r * columns + c
                if k < cells.count {
                    cells[k].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: w, height: h))
                }
                x += w + hSpacing
            }
            y += h + vSpacing
            if r == 0, let rule = subviews.first(where: { $0[Rule.self] }), p.heights.count > 1 {
                rule.place(at: CGPoint(x: bounds.minX, y: y), proposal: ProposedViewSize(width: p.size.width, height: p.rule))
                y += p.rule + vSpacing
            }
        }
    }

    private func plan(_ width: CGFloat?, _ subviews: Subviews) -> Plan {
        let cells = subviews.filter { !$0[Rule.self] }
        guard columns > 0, !cells.isEmpty else { return Plan(widths: [], heights: [], rule: 0, size: .zero) }
        var ideal = [CGFloat](repeating: 0, count: columns)
        for (k, cell) in cells.enumerated() {
            ideal[k % columns] = max(ideal[k % columns], ceil(cell.sizeThatFits(.unspecified).width))
        }
        let gaps = hSpacing * CGFloat(columns - 1)
        let widths: [CGFloat]
        if let width, width.isFinite {
            widths = Self.fit(ideal, into: width - gaps)
        } else {
            widths = ideal.map { min($0, narrowest ? Self.minColumn : Self.maxColumn) }
        }
        let rows = (cells.count + columns - 1) / columns
        var heights = [CGFloat](repeating: 0, count: rows)
        for (k, cell) in cells.enumerated() {
            let h = cell.sizeThatFits(ProposedViewSize(width: widths[k % columns], height: nil)).height
            heights[k / columns] = max(heights[k / columns], ceil(h))
        }
        let total = widths.reduce(gaps, +)
        let rule = rows > 1 ? (subviews.first { $0[Rule.self] }?.sizeThatFits(ProposedViewSize(width: total, height: nil)).height ?? 0) : 0
        let height = heights.reduce(0, +) + vSpacing * CGFloat(rows - 1) + (rows > 1 ? rule + vSpacing : 0)
        return Plan(widths: widths, heights: heights, rule: rule, size: CGSize(width: total, height: height))
    }

    /// Column widths that add up to at most `room`: narrow columns keep
    /// their width, the wide ones share what is left equally, but none
    /// goes below minColumn.
    static func fit(_ ideal: [CGFloat], into room: CGFloat) -> [CGFloat] {
        guard ideal.reduce(0, +) > room else { return ideal }
        var left = room
        var wide = ideal.count
        var cap: CGFloat = 0
        for w in ideal.sorted() {
            cap = left / CGFloat(wide)
            guard w <= cap else { break }
            left -= w
            wide -= 1
        }
        cap = max(cap, minColumn)
        return ideal.map { min($0, cap) }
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
    /// Fenced code, kept as typed, and the language its fence names.
    case code(String, language: String)
    /// Cells by row, the header first.
    case table([[String]])
    case rule

    static func parse(_ text: String) -> [MarkdownBlock] {
        var out: [MarkdownBlock] = []
        var para: [String] = []
        var rows: [Row] = []
        var quote: [String] = []
        var table: [String] = []
        var fence: [String]?
        var language = ""

        func flush() {
            if !para.isEmpty { out.append(.paragraph(para.joined(separator: "\n"))); para = [] }
            if !rows.isEmpty { out.append(.list(rows)); rows = [] }
            if !quote.isEmpty { out.append(.quote(quote.joined(separator: "\n"))); quote = [] }
            if !table.isEmpty { out.append(tableBlock(table)); table = [] }
        }

        for line in text.components(separatedBy: "\n") {
            let t = line.trimmingCharacters(in: .whitespaces)
            if var f = fence {
                if t.hasPrefix("```") {
                    out.append(.code(f.joined(separator: "\n"), language: language))
                    fence = nil
                } else {
                    f.append(line)
                    fence = f
                }
                continue
            }
            if t.hasPrefix("```") {
                flush()
                fence = []
                language = String(t.dropFirst(3)).trimmingCharacters(in: .whitespaces)
                continue
            }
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
        if let f = fence { out.append(.code(f.joined(separator: "\n"), language: language)) }
        flush()
        return out
    }

    /// Rows of `| a | b |`, without the `|---|` line under the header. Not
    /// a table without that line: kept as typed.
    private static func tableBlock(_ lines: [String]) -> MarkdownBlock {
        func cells(_ l: String) -> [String] {
            var t = l.trimmingCharacters(in: .whitespaces)
            if t.hasPrefix("|") { t.removeFirst() }
            if t.hasSuffix("|") && !t.hasSuffix("\\|") { t.removeLast() }
            // Pipes inside code or escaped stay in the cell.
            var out: [String] = [], cur = "", code = false, prev: Character = " "
            for ch in t {
                if ch == "`" { code.toggle() }
                if ch == "|" && !code && prev != "\\" { out.append(cur.trimmingCharacters(in: .whitespaces)); cur = "" } else { cur.append(ch) }
                prev = ch
            }
            out.append(cur.trimmingCharacters(in: .whitespaces))
            return out
        }
        let rows = lines.map(cells)
        guard rows.count >= 2, rows[1].allSatisfy({ $0.range(of: #"^:?-{1,}:?$"#, options: .regularExpression) != nil }) else {
            return .code(lines.joined(separator: "\n"), language: "")
        }
        return .table([rows[0]] + rows.dropFirst(2))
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

/// CommonMark doesn't end bold right after full-width punctuation when text
/// follows (`**注意：**这里`), nor start it right before punctuation that
/// follows text (`这是**「重点」**吗`), and agents writing Chinese do both
/// all the time. A hair space on the outer side of such a delimiter is
/// whitespace to the parser and all but invisible next to full-width
/// punctuation. The same idea as markdown-it's cjk-friendly plugin, without
/// touching the parser (docs/ui-polish.md §4, F1). Android does the same.
enum CJKEmphasis {
    static let hairSpace: Unicode.Scalar = "\u{200A}"

    /// [text] is one block, a paragraph or a list item: bold may run over
    /// its line breaks.
    static func fix(_ text: String) -> String {
        guard text.contains("*") else { return text }
        let s = Array(text.unicodeScalars)
        let code = codeSpans(s)
        // Runs of `*` outside code.
        var runs: [Range<Int>] = []
        var i = 0
        while i < s.count {
            if s[i] == "*", !code[i] {
                var j = i
                while j < s.count, s[j] == "*" { j += 1 }
                if j - i <= 3 { runs.append(i..<j) }
                i = j
            } else {
                i += 1
            }
        }
        // Pair them as they nest: a run closes the latest open run of its length.
        var open: [Range<Int>] = []
        var before = Set<Int>(), after = Set<Int>()
        for r in runs {
            guard let k = open.lastIndex(where: { $0.count == r.count }) else { open.append(r); continue }
            let o = open[k]
            open.removeSubrange(k...)
            let (oa, ob) = (o.lowerBound > 0 ? s[o.lowerBound - 1] : nil, o.upperBound < s.count ? s[o.upperBound] : nil)
            let (ca, cb) = (r.lowerBound > 0 ? s[r.lowerBound - 1] : nil, r.upperBound < s.count ? s[r.upperBound] : nil)
            // CommonMark's flanking rules, then the CJK cases they reject:
            // punctuation inside the delimiter, text right outside it.
            let opens = !isSpace(ob) && (!isPunct(ob) || isSpace(oa) || isPunct(oa))
            let closes = !isSpace(ca) && (!isPunct(ca) || isSpace(cb) || isPunct(cb))
            let fixOpen = !opens && isPunct(ob) && (isCJK(oa) || isCJK(ob))
            let fixClose = !closes && isPunct(ca) && (isCJK(ca) || isCJK(cb))
            guard opens || fixOpen, closes || fixClose else { continue }
            if fixOpen { before.insert(o.lowerBound) }
            if fixClose { after.insert(r.upperBound) }
        }
        if before.isEmpty && after.isEmpty { return text }
        var out = String.UnicodeScalarView()
        for (i, c) in s.enumerated() {
            if before.contains(i) || after.contains(i) { out.append(hairSpace) }
            out.append(c)
        }
        return String(out)
    }

    /// Which scalars are inside inline code: a run of backticks up to the
    /// next run of the same length.
    private static func codeSpans(_ s: [Unicode.Scalar]) -> [Bool] {
        var code = [Bool](repeating: false, count: s.count)
        var i = 0
        while i < s.count {
            guard s[i] == "`" else { i += 1; continue }
            var j = i
            while j < s.count, s[j] == "`" { j += 1 }
            let n = j - i
            var k = j
            var end: Int?
            while k < s.count {
                guard s[k] == "`" else { k += 1; continue }
                var m = k
                while m < s.count, s[m] == "`" { m += 1 }
                if m - k == n { end = m; break }
                k = m
            }
            guard let e = end else { i = j; continue }
            for x in i..<e { code[x] = true }
            i = e
        }
        return code
    }

    /// The start and end of a line count as whitespace.
    private static func isSpace(_ c: Unicode.Scalar?) -> Bool {
        guard let c else { return true }
        return c.properties.isWhitespace
    }

    private static func isPunct(_ c: Unicode.Scalar?) -> Bool {
        guard let c else { return false }
        switch c.properties.generalCategory {
        case .connectorPunctuation, .dashPunctuation, .openPunctuation, .closePunctuation,
             .initialPunctuation, .finalPunctuation, .otherPunctuation,
             .mathSymbol, .currencySymbol, .modifierSymbol, .otherSymbol:
            return true
        default:
            return false
        }
    }

    /// Han, kana, hangul and the full-width punctuation that goes with them.
    private static func isCJK(_ c: Unicode.Scalar?) -> Bool {
        guard let v = c?.value else { return false }
        switch v {
        case 0x1100...0x11FF, 0x2E80...0x2FFF, 0x3000...0x33FF, 0x3400...0x4DBF, 0x4E00...0x9FFF,
             0xA960...0xA97F, 0xAC00...0xD7FF, 0xF900...0xFAFF, 0xFE30...0xFE4F, 0xFF00...0xFFEF,
             0x20000...0x3FFFF:
            return true
        default:
            return false
        }
    }
}
