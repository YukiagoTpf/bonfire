import Foundation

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
    case code(String, language: String)
    case table([[String]])
    case rule

    static func parse(_ text: String) -> [Self] {
        splitMarkdownBlocks(text, isFinal: true).map(\.block)
    }
}

/// The exact source slice and native parse of one top-level block.
struct MarkdownSourceBlock: Equatable, Identifiable {
    /// UTF-8 offset in this message; scope this ID to the owning message in a view.
    let id: Int
    let source: String
    let block: MarkdownBlock
    let isComplete: Bool
    let isOpenFence: Bool
}

/// A complete block has a boundary proven by a terminated line, or a final message.
/// A partial last line can temporarily resemble a rule, list item or closing fence.
func splitMarkdownBlocks(_ source: String, isFinal: Bool = false) -> [MarkdownSourceBlock] {
    var parser = MarkdownBlockParser(source: source, isFinal: isFinal)
    return parser.parse()
}

private struct MarkdownBlockParser {
    private enum Run { case paragraph, list, quote, table }

    let source: String
    let isFinal: Bool
    private var blocks: [MarkdownSourceBlock] = []
    private var start: String.Index?
    private var startOffset = 0
    private var end: String.Index
    private var run: Run?
    private var lines: [String] = []
    private var rows: [MarkdownBlock.Row] = []
    private var continuation: [String] = []
    private var fence: Fence?

    init(source: String, isFinal: Bool) {
        self.source = source
        self.isFinal = isFinal
        end = source.startIndex
    }

    mutating func parse() -> [MarkdownSourceBlock] {
        var offset = 0
        for line in source.split(omittingEmptySubsequences: false, whereSeparator: { $0 == "\n" || $0 == "\r\n" || $0 == "\r" }) {
            let terminated = line.endIndex < source.endIndex
            consume(line, offset: offset, stable: terminated || isFinal)
            offset += line.utf8.count
            if terminated { offset += source[line.endIndex] == "\r\n" ? 2 : 1 }
        }
        if let fence {
            emit(.code(lines.joined(separator: "\n"), language: fence.language), complete: isFinal, openFence: true)
        } else {
            flush(complete: isFinal)
        }
        return blocks
    }

    private mutating func consume(_ line: Substring, offset: Int, stable: Bool) {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        if let fence {
            end = line.endIndex
            if fence.closes(trimmed) {
                emit(.code(lines.joined(separator: "\n"), language: fence.language), complete: stable)
                self.fence = nil
                lines = []
            } else {
                lines.append(String(line))
            }
            return
        }
        if let opener = Fence(trimmed) {
            flush(complete: stable)
            include(line, offset: offset)
            fence = opener
        } else if trimmed.isEmpty {
            // Spaces on an unfinished line can still become a list continuation.
            if stable || !line.isEmpty { flush(complete: stable) }
        } else if trimmed == "---" || trimmed == "***" || trimmed == "___" {
            flush(complete: stable)
            include(line, offset: offset)
            emit(.rule, complete: stable)
        } else if let heading = Self.heading(trimmed) {
            flush(complete: stable)
            include(line, offset: offset)
            emit(heading, complete: stable)
        } else if trimmed.hasPrefix("|") {
            include(line, offset: offset, in: .table, stable: stable)
            lines.append(trimmed)
        } else if trimmed.hasPrefix(">") {
            include(line, offset: offset, in: .quote, stable: stable)
            lines.append(trimmed.dropFirst().trimmingCharacters(in: .whitespaces))
        } else if let row = Self.listRow(line) {
            include(line, offset: offset, in: .list, stable: stable)
            finishListRow()
            rows.append(row)
        } else if run == .list && line.hasPrefix("  ") {
            include(line, offset: offset)
            continuation.append(trimmed)
        } else {
            include(line, offset: offset, in: .paragraph, stable: stable)
            lines.append(String(line))
        }
    }

    private mutating func include(_ line: Substring, offset: Int, in kind: Run, stable: Bool) {
        if run != kind { flush(complete: stable); run = kind }
        include(line, offset: offset)
    }

    private mutating func include(_ line: Substring, offset: Int) {
        if start == nil { start = line.startIndex; startOffset = offset }
        end = line.endIndex
    }

    private mutating func emit(_ block: MarkdownBlock, complete: Bool, openFence: Bool = false) {
        guard let start else { return }
        blocks.append(MarkdownSourceBlock(id: startOffset, source: String(source[start..<end]), block: block,
                                          isComplete: complete, isOpenFence: openFence))
        self.start = nil
    }

    private mutating func flush(complete: Bool) {
        switch run {
        case .paragraph: emit(.paragraph(lines.joined(separator: "\n")), complete: complete)
        case .quote: emit(.quote(lines.joined(separator: "\n")), complete: complete)
        case .table: emit(Self.tableBlock(lines), complete: complete)
        case .list:
            finishListRow()
            emit(.list(rows), complete: complete)
        case nil: return
        }
        lines = []
        rows = []
        run = nil
    }

    private mutating func finishListRow() {
        guard !continuation.isEmpty, let row = rows.popLast() else { return }
        let text = row.text + "\n" + continuation.joined(separator: "\n")
        rows.append(MarkdownBlock.Row(indent: row.indent, marker: row.marker, text: text))
        continuation = []
    }

    private struct Fence {
        let marker: Character
        let length: Int
        let language: String

        init?(_ line: String) {
            guard let marker = line.first, marker == "`" || marker == "~" else { return nil }
            let length = line.prefix { $0 == marker }.count
            guard length >= 3 else { return nil }
            let language = line.dropFirst(length).trimmingCharacters(in: .whitespaces)
            if marker == "`" && language.contains("`") { return nil }
            self.marker = marker
            self.length = length
            self.language = language
        }

        func closes(_ line: String) -> Bool {
            line.count >= length && line.allSatisfy { $0 == marker }
        }
    }

    /// Rows of `| a | b |`, without the separator below the header.
    private static func tableBlock(_ lines: [String]) -> MarkdownBlock {
        func cells(_ line: String) -> [String] {
            var text = line[...]
            if text.hasPrefix("|") { text.removeFirst() }
            if text.hasSuffix("|") && !text.hasSuffix("\\|") { text.removeLast() }
            var out: [String] = []
            var cell = ""
            var code = false
            var previous: Character = " "
            for char in text {
                if char == "`" { code.toggle() }
                if char == "|" && !code && previous != "\\" {
                    out.append(cell.trimmingCharacters(in: .whitespaces))
                    cell = ""
                } else {
                    cell.append(char)
                }
                previous = char
            }
            out.append(cell.trimmingCharacters(in: .whitespaces))
            return out
        }
        let rows = lines.map(cells)
        guard rows.count >= 2, rows[1].allSatisfy({ $0.range(of: #"^:?-{1,}:?$"#, options: .regularExpression) != nil }) else {
            return .code(lines.joined(separator: "\n"), language: "")
        }
        return .table([rows[0]] + rows.dropFirst(2))
    }

    private static func heading(_ text: String) -> MarkdownBlock? {
        let hashes = text.prefix { $0 == "#" }.count
        guard (1...6).contains(hashes), text.dropFirst(hashes).first == " " else { return nil }
        return .heading(hashes, String(text.dropFirst(hashes + 1)))
    }

    private static func listRow(_ line: Substring) -> MarkdownBlock.Row? {
        let spaces = line.prefix { $0 == " " }.count
        let text = line.dropFirst(spaces)
        for bullet in ["- ", "* ", "+ "] where text.hasPrefix(bullet) {
            var body = text.dropFirst(2)
            var marker = "•"
            if body.hasPrefix("[ ] ") { marker = "☐"; body = body.dropFirst(4) }
            else if body.hasPrefix("[x] ") || body.hasPrefix("[X] ") { marker = "☑"; body = body.dropFirst(4) }
            return MarkdownBlock.Row(indent: spaces / 2, marker: marker, text: String(body))
        }
        let digits = text.prefix { $0.isNumber }
        guard !digits.isEmpty, digits.count <= 3, text.dropFirst(digits.count).hasPrefix(". ") else { return nil }
        return MarkdownBlock.Row(indent: spaces / 2, marker: digits + ".", text: String(text.dropFirst(digits.count + 2)))
    }
}
