import Foundation
import SwiftUI

nonisolated enum SyntaxRole: Hashable, Sendable {
    case plain
    case keyword
    case string
    case number
    case comment
    case function
    case type
    case variable
    case meta

    var color: Color? {
        switch self {
        case .plain: nil
        case .keyword: .syntaxKeyword
        case .string: .syntaxString
        case .number: .syntaxNumber
        case .comment: .syntaxComment
        case .function: .syntaxFunction
        case .type: .syntaxType
        case .variable: .syntaxVariable
        case .meta: .syntaxMeta
        }
    }
}

nonisolated struct HighlightRun: Equatable, Sendable {
    let text: String
    let role: SyntaxRole
}

/// First-party single-pass code highlighter for curated languages
/// (docs/ui-guidelines.md 3.8). Unknown languages or large blocks fall
/// back to plain lines.
enum SyntaxHighlight {
    static let maxLines = 2000
    static let maxBytes = 100 * 1024

    private final class CacheEntry {
        let lines: [[HighlightRun]]
        init(_ lines: [[HighlightRun]]) { self.lines = lines }
    }

    private static let cache: NSCache<NSString, CacheEntry> = {
        let c = NSCache<NSString, CacheEntry>()
        c.countLimit = 256
        c.totalCostLimit = 2 * 1024 * 1024
        return c
    }()

    static func isDiffLanguage(_ raw: String) -> Bool {
        let key = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return key == "diff" || key == "patch"
    }

    static func canonicalLanguage(_ raw: String) -> String? {
        let key = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch key {
        case "swift": return "swift"
        case "go", "golang": return "go"
        case "ts", "typescript", "tsx": return "ts"
        case "js", "javascript", "jsx", "mjs", "cjs": return "js"
        case "python", "py": return "python"
        case "bash", "sh", "zsh", "shell": return "bash"
        case "json", "jsonc", "jsonl": return "json"
        case "yaml", "yml": return "yaml"
        default: return nil
        }
    }

    static func tokenize(_ code: String, language: String) -> [[HighlightRun]] {
        let lines = code.components(separatedBy: "\n")
        guard let canonical = canonicalLanguage(language),
              lines.count <= maxLines,
              code.utf8.count <= maxBytes else {
            return lines.map { [HighlightRun(text: $0, role: .plain)] }
        }
        let key = "\(canonical)\0\(code)" as NSString
        if let hit = cache.object(forKey: key) {
            return hit.lines
        }
        let result = scan(lines, language: canonical)
        cache.setObject(CacheEntry(result), forKey: key, cost: code.utf8.count)
        return result
    }

    static func attributedLine(_ runs: [HighlightRun]) -> AttributedString {
        var result = AttributedString()
        for run in runs where !run.text.isEmpty {
            var part = AttributedString(run.text)
            if let color = run.role.color {
                part.foregroundColor = color
            }
            result += part
        }
        return result
    }

    private static func scan(_ lines: [String], language: String) -> [[HighlightRun]] {
        let spec = LanguageSpec.of(language)
        var state = ScannerState()
        var out: [[HighlightRun]] = []
        out.reserveCapacity(lines.count)
        for line in lines {
            out.append(scanLine(line, spec: spec, state: &state))
        }
        return out
    }

    private struct ScannerState {
        var blockCommentDepth = 0
        var multiQuote: String? = nil
    }

    private enum CommentKind { case slashAndBlock, hash, none }

    private struct LanguageSpec {
        let name: String
        let comment: CommentKind
        let nestedBlockComments: Bool
        let tripleQuotes: Bool
        let backtickStrings: Bool
        let singleQuotes: Bool
        let atDirectives: Bool
        let hashDirectives: Bool
        let dollarVariables: Bool
        let jsonKeys: Bool
        let yamlKeys: Bool
        let keywords: Set<String>
        let builtins: Set<String>

        static func of(_ name: String) -> LanguageSpec {
            switch name {
            case "swift":
                return LanguageSpec(
                    name: name, comment: .slashAndBlock, nestedBlockComments: true,
                    tripleQuotes: true, backtickStrings: false, singleQuotes: false,
                    atDirectives: true, hashDirectives: true, dollarVariables: true,
                    jsonKeys: false, yamlKeys: false,
                    keywords: [
                        "actor", "as", "async", "await", "break", "case", "catch", "class",
                        "continue", "default", "defer", "do", "else", "enum", "extension",
                        "fallthrough", "false", "fileprivate", "for", "func", "guard", "if",
                        "import", "in", "init", "inout", "internal", "is", "let", "mutating",
                        "nil", "nonisolated", "open", "operator", "override", "private",
                        "protocol", "public", "repeat", "rethrows", "return", "self", "Self",
                        "some", "static", "struct", "subscript", "super", "switch", "throw",
                        "throws", "true", "try", "typealias", "var", "where", "while",
                    ],
                    builtins: [
                        "Any", "Bool", "CGFloat", "Character", "Data", "Date", "Dictionary",
                        "Double", "Error", "Float", "Int", "Int64", "Never", "Optional",
                        "Result", "Set", "String", "Task", "UInt", "UInt32", "UInt64", "URL",
                        "UUID", "View", "Void",
                    ]
                )
            case "go":
                return LanguageSpec(
                    name: name, comment: .slashAndBlock, nestedBlockComments: false,
                    tripleQuotes: false, backtickStrings: true, singleQuotes: true,
                    atDirectives: false, hashDirectives: false, dollarVariables: false,
                    jsonKeys: false, yamlKeys: false,
                    keywords: [
                        "break", "case", "chan", "const", "continue", "default", "defer",
                        "else", "fallthrough", "false", "for", "func", "go", "goto", "if",
                        "import", "interface", "iota", "map", "nil", "package", "range",
                        "return", "select", "struct", "switch", "true", "type", "var",
                    ],
                    builtins: [
                        "any", "append", "bool", "byte", "cap", "close", "complex", "copy",
                        "delete", "error", "float32", "float64", "int", "int32", "int64",
                        "len", "make", "new", "panic", "recover", "rune", "string", "uint",
                        "uint32", "uint64", "uintptr",
                    ]
                )
            case "ts", "js":
                return LanguageSpec(
                    name: name, comment: .slashAndBlock, nestedBlockComments: false,
                    tripleQuotes: false, backtickStrings: true, singleQuotes: true,
                    atDirectives: true, hashDirectives: false, dollarVariables: false,
                    jsonKeys: false, yamlKeys: false,
                    keywords: [
                        "as", "async", "await", "break", "case", "catch", "class", "const",
                        "continue", "debugger", "default", "delete", "do", "else", "enum",
                        "export", "extends", "false", "finally", "for", "from", "function",
                        "if", "implements", "import", "in", "instanceof", "interface", "let",
                        "new", "null", "of", "private", "protected", "public", "readonly",
                        "return", "satisfies", "static", "super", "switch", "this", "throw",
                        "true", "try", "type", "typeof", "undefined", "var", "void", "while",
                        "yield",
                    ],
                    builtins: [
                        "Array", "Boolean", "Date", "Error", "Map", "Math", "Number", "Object",
                        "Promise", "Record", "RegExp", "Set", "String", "Symbol", "boolean",
                        "never", "number", "string", "unknown",
                    ]
                )
            case "python":
                return LanguageSpec(
                    name: name, comment: .hash, nestedBlockComments: false,
                    tripleQuotes: true, backtickStrings: false, singleQuotes: true,
                    atDirectives: true, hashDirectives: false, dollarVariables: false,
                    jsonKeys: false, yamlKeys: false,
                    keywords: [
                        "False", "None", "True", "and", "as", "assert", "async", "await",
                        "break", "class", "continue", "def", "del", "elif", "else", "except",
                        "finally", "for", "from", "global", "if", "import", "in", "is",
                        "lambda", "match", "nonlocal", "not", "or", "pass", "raise", "return",
                        "self", "try", "while", "with", "yield",
                    ],
                    builtins: [
                        "bool", "bytes", "dict", "enumerate", "float", "int", "len", "list",
                        "object", "print", "range", "set", "str", "tuple", "type",
                    ]
                )
            case "bash":
                return LanguageSpec(
                    name: name, comment: .hash, nestedBlockComments: false,
                    tripleQuotes: false, backtickStrings: true, singleQuotes: true,
                    atDirectives: false, hashDirectives: false, dollarVariables: true,
                    jsonKeys: false, yamlKeys: false,
                    keywords: [
                        "case", "do", "done", "elif", "else", "esac", "export", "false", "fi",
                        "for", "function", "if", "in", "local", "readonly", "return", "select",
                        "set", "then", "true", "unset", "until", "while",
                    ],
                    builtins: [
                        "cd", "cp", "echo", "env", "eval", "exec", "exit", "git", "grep",
                        "ls", "mkdir", "mv", "printf", "pwd", "rg", "rm", "sed", "test",
                    ]
                )
            case "json":
                return LanguageSpec(
                    name: name, comment: .slashAndBlock, nestedBlockComments: false,
                    tripleQuotes: false, backtickStrings: false, singleQuotes: false,
                    atDirectives: false, hashDirectives: false, dollarVariables: false,
                    jsonKeys: true, yamlKeys: false,
                    keywords: ["true", "false", "null"],
                    builtins: []
                )
            case "yaml":
                return LanguageSpec(
                    name: name, comment: .hash, nestedBlockComments: false,
                    tripleQuotes: false, backtickStrings: false, singleQuotes: true,
                    atDirectives: false, hashDirectives: false, dollarVariables: false,
                    jsonKeys: false, yamlKeys: true,
                    keywords: ["true", "false", "null", "yes", "no", "on", "off"],
                    builtins: []
                )
            default:
                return LanguageSpec(
                    name: name, comment: .none, nestedBlockComments: false,
                    tripleQuotes: false, backtickStrings: false, singleQuotes: false,
                    atDirectives: false, hashDirectives: false, dollarVariables: false,
                    jsonKeys: false, yamlKeys: false,
                    keywords: [], builtins: []
                )
            }
        }
    }

    private static func scanLine(_ line: String, spec: LanguageSpec, state: inout ScannerState) -> [HighlightRun] {
        var runs: [HighlightRun] = []
        func emit(_ slice: Substring, _ role: SyntaxRole) {
            guard !slice.isEmpty else { return }
            let text = String(slice)
            if let last = runs.last, last.role == role {
                runs[runs.count - 1] = HighlightRun(text: last.text + text, role: role)
            } else {
                runs.append(HighlightRun(text: text, role: role))
            }
        }

        var i = line.startIndex
        var atLineHead = true

        while i < line.endIndex {
            // Continuing multi-line comment.
            if state.blockCommentDepth > 0 {
                let start = i
                while i < line.endIndex {
                    if spec.nestedBlockComments && line[i...].hasPrefix("/*") {
                        state.blockCommentDepth += 1
                        i = line.index(i, offsetBy: 2)
                    } else if line[i...].hasPrefix("*/") {
                        state.blockCommentDepth -= 1
                        i = line.index(i, offsetBy: 2)
                        if state.blockCommentDepth == 0 { break }
                    } else {
                        i = line.index(after: i)
                    }
                }
                emit(line[start..<i], .comment)
                atLineHead = false
                continue
            }

            // Continuing multi-line string or raw backtick string.
            if let q = state.multiQuote {
                let start = i
                let escaped = q != "`"
                while i < line.endIndex {
                    if escaped && line[i] == "\\" {
                        let next = line.index(after: i)
                        i = next < line.endIndex ? line.index(after: next) : next
                    } else if line[i...].hasPrefix(q) {
                        i = line.index(i, offsetBy: q.count)
                        state.multiQuote = nil
                        break
                    } else {
                        i = line.index(after: i)
                    }
                }
                emit(line[start..<i], .string)
                atLineHead = false
                continue
            }

            let ch = line[i]

            // Whitespace.
            if ch == " " || ch == "\t" {
                let start = i
                while i < line.endIndex && (line[i] == " " || line[i] == "\t") {
                    i = line.index(after: i)
                }
                emit(line[start..<i], .plain)
                continue
            }

            // Comments.
            if spec.comment == .slashAndBlock && line[i...].hasPrefix("//") {
                emit(line[i..<line.endIndex], .comment)
                break
            }
            if spec.comment == .slashAndBlock && line[i...].hasPrefix("/*") {
                state.blockCommentDepth = 1
                let start = i
                i = line.index(i, offsetBy: 2)
                while i < line.endIndex {
                    if spec.nestedBlockComments && line[i...].hasPrefix("/*") {
                        state.blockCommentDepth += 1
                        i = line.index(i, offsetBy: 2)
                    } else if line[i...].hasPrefix("*/") {
                        state.blockCommentDepth -= 1
                        i = line.index(i, offsetBy: 2)
                        if state.blockCommentDepth == 0 { break }
                    } else {
                        i = line.index(after: i)
                    }
                }
                emit(line[start..<i], .comment)
                atLineHead = false
                continue
            }
            if spec.comment == .hash && ch == "#" {
                emit(line[i..<line.endIndex], .comment)
                break
            }

            // YAML structural lead (`- `, `---`, `...`, `&anchor`, `*alias`, `!tag`).
            if spec.yamlKeys && atLineHead {
                if line[i...].hasPrefix("---") || line[i...].hasPrefix("...") {
                    let end = line.index(i, offsetBy: 3)
                    if end == line.endIndex || line[end] == " " || line[end] == "\t" {
                        emit(line[i..<end], .meta)
                        i = end
                        atLineHead = false
                        continue
                    }
                }
                if ch == "-" {
                    let next = line.index(after: i)
                    if next == line.endIndex || line[next] == " " || line[next] == "\t" {
                        emit(line[i..<next], .plain)
                        i = next
                        continue
                    }
                }
                if let keyEnd = yamlUnquotedKeyEnd(in: line, from: i) {
                    emit(line[i..<keyEnd], .variable)
                    i = keyEnd
                    atLineHead = false
                    continue
                }
            }
            if spec.yamlKeys && (ch == "&" || ch == "*" || ch == "!") {
                let start = i
                i = line.index(after: i)
                while i < line.endIndex && !line[i].isWhitespace { i = line.index(after: i) }
                emit(line[start..<i], .meta)
                atLineHead = false
                continue
            }

            // Directives (@attr / #if).
            if spec.atDirectives && ch == "@" {
                let start = i
                i = line.index(after: i)
                while i < line.endIndex && isIdentPart(line[i]) { i = line.index(after: i) }
                emit(line[start..<i], .meta)
                atLineHead = false
                continue
            }
            if spec.hashDirectives && ch == "#" {
                let start = i
                i = line.index(after: i)
                while i < line.endIndex && isIdentPart(line[i]) { i = line.index(after: i) }
                emit(line[start..<i], .meta)
                atLineHead = false
                continue
            }

            // Variables ($VAR, ${VAR}) for bash / Swift regex or shell arg.
            if spec.dollarVariables && ch == "$" {
                let start = i
                i = line.index(after: i)
                if i < line.endIndex && line[i] == "{" {
                    i = line.index(after: i)
                    while i < line.endIndex && line[i] != "}" { i = line.index(after: i) }
                    if i < line.endIndex { i = line.index(after: i) }
                } else {
                    while i < line.endIndex && (isIdentPart(line[i]) || line[i].isNumber || line[i] == "?" || line[i] == "@" || line[i] == "#") {
                        i = line.index(after: i)
                    }
                }
                emit(line[start..<i], .variable)
                atLineHead = false
                continue
            }

            // Triple quotes (Swift/Python).
            if spec.tripleQuotes && (line[i...].hasPrefix("\"\"\"") || (spec.singleQuotes && line[i...].hasPrefix("'''"))) {
                let quote = String(line[i...].prefix(3))
                let start = i
                i = line.index(i, offsetBy: 3)
                state.multiQuote = quote
                while i < line.endIndex {
                    if line[i] == "\\" {
                        let next = line.index(after: i)
                        i = next < line.endIndex ? line.index(after: next) : next
                    } else if line[i...].hasPrefix(quote) {
                        i = line.index(i, offsetBy: 3)
                        state.multiQuote = nil
                        break
                    } else {
                        i = line.index(after: i)
                    }
                }
                emit(line[start..<i], .string)
                atLineHead = false
                continue
            }

            // Backtick strings (Go/JS/TS/Bash).
            if spec.backtickStrings && ch == "`" {
                let start = i
                i = line.index(after: i)
                state.multiQuote = "`"
                while i < line.endIndex {
                    if line[i] == "`" {
                        i = line.index(after: i)
                        state.multiQuote = nil
                        break
                    }
                    i = line.index(after: i)
                }
                emit(line[start..<i], .string)
                atLineHead = false
                continue
            }

            // Double or single quoted string.
            if ch == "\"" || (spec.singleQuotes && ch == "'") {
                let quote = ch
                let allowEscape = !(spec.name == "bash" && quote == "'")
                let start = i
                i = line.index(after: i)
                while i < line.endIndex {
                    if allowEscape && line[i] == "\\" {
                        let next = line.index(after: i)
                        i = next < line.endIndex ? line.index(after: next) : next
                    } else if line[i] == quote {
                        i = line.index(after: i)
                        break
                    } else {
                        i = line.index(after: i)
                    }
                }
                let isKey = (spec.jsonKeys && isFollowedByColon(in: line, from: i))
                    || (spec.yamlKeys && atLineHead && isFollowedByColon(in: line, from: i))
                emit(line[start..<i], isKey ? .variable : .string)
                atLineHead = false
                continue
            }

            // Bash flags (` -x` or ` --flag`).
            if spec.name == "bash" && ch == "-", isPrecededBySpaceOrStart(in: line, at: i) {
                let next = line.index(after: i)
                if next < line.endIndex && (isIdentPart(line[next]) || line[next] == "-") {
                    let start = i
                    i = next
                    while i < line.endIndex && !line[i].isWhitespace && line[i] != "=" {
                        i = line.index(after: i)
                    }
                    emit(line[start..<i], .meta)
                    atLineHead = false
                    continue
                }
            }

            // Numbers.
            if isAsciiDigit(ch) {
                let start = i
                i = scanNumber(in: line, from: i)
                emit(line[start..<i], .number)
                atLineHead = false
                continue
            }

            // Identifiers & keywords/types/functions.
            if isIdentStart(ch) {
                let start = i
                while i < line.endIndex && isIdentPart(line[i]) {
                    i = line.index(after: i)
                }
                let word = String(line[start..<i])
                let role: SyntaxRole
                if spec.keywords.contains(word) {
                    role = .keyword
                } else if isFollowedByOpenParen(in: line, from: i) {
                    role = .function
                } else if spec.builtins.contains(word) || word.first?.isUppercase == true {
                    role = .type
                } else {
                    role = .plain
                }
                emit(line[start..<i], role)
                atLineHead = false
                continue
            }

            // Punctuation/other character.
            let next = line.index(after: i)
            emit(line[i..<next], .plain)
            i = next
            atLineHead = false
        }

        if runs.isEmpty {
            runs.append(HighlightRun(text: "", role: .plain))
        }
        return runs
    }

    private static func isIdentStart(_ c: Character) -> Bool {
        c == "_" || (c.isASCII && (c.isLetter))
    }

    private static func isIdentPart(_ c: Character) -> Bool {
        c == "_" || (c.isASCII && (c.isLetter || c.isNumber))
    }

    private static func isAsciiDigit(_ c: Character) -> Bool {
        guard let scalar = c.unicodeScalars.first, c.unicodeScalars.count == 1 else { return false }
        return scalar.value >= 48 && scalar.value <= 57
    }

    private static func isHexDigit(_ c: Character) -> Bool {
        guard let scalar = c.unicodeScalars.first, c.unicodeScalars.count == 1 else { return false }
        return (scalar.value >= 48 && scalar.value <= 57)
            || (scalar.value >= 65 && scalar.value <= 70)
            || (scalar.value >= 97 && scalar.value <= 102)
    }

    private static func scanNumber(in s: String, from start: String.Index) -> String.Index {
        var i = start
        if s[i...].hasPrefix("0x") || s[i...].hasPrefix("0X") {
            i = s.index(i, offsetBy: 2)
            while i < s.endIndex && (isHexDigit(s[i]) || s[i] == "_") { i = s.index(after: i) }
            return i
        }
        if s[i...].hasPrefix("0b") || s[i...].hasPrefix("0B") || s[i...].hasPrefix("0o") || s[i...].hasPrefix("0O") {
            i = s.index(i, offsetBy: 2)
            while i < s.endIndex && (isAsciiDigit(s[i]) || s[i] == "_") { i = s.index(after: i) }
            return i
        }
        while i < s.endIndex && (isAsciiDigit(s[i]) || s[i] == "_") { i = s.index(after: i) }
        if i < s.endIndex && s[i] == "." {
            let afterDot = s.index(after: i)
            if afterDot < s.endIndex && isAsciiDigit(s[afterDot]) {
                i = afterDot
                while i < s.endIndex && (isAsciiDigit(s[i]) || s[i] == "_") { i = s.index(after: i) }
            }
        }
        if i < s.endIndex && (s[i] == "e" || s[i] == "E") {
            var exp = s.index(after: i)
            if exp < s.endIndex && (s[exp] == "+" || s[exp] == "-") { exp = s.index(after: exp) }
            if exp < s.endIndex && isAsciiDigit(s[exp]) {
                i = exp
                while i < s.endIndex && (isAsciiDigit(s[i]) || s[i] == "_") { i = s.index(after: i) }
            }
        }
        return i
    }

    private static func isFollowedByOpenParen(in s: String, from index: String.Index) -> Bool {
        index < s.endIndex && s[index] == "("
    }

    private static func isFollowedByColon(in s: String, from index: String.Index) -> Bool {
        var i = index
        while i < s.endIndex && (s[i] == " " || s[i] == "\t") { i = s.index(after: i) }
        return i < s.endIndex && s[i] == ":"
    }

    private static func isPrecededBySpaceOrStart(in s: String, at index: String.Index) -> Bool {
        if index == s.startIndex { return true }
        let prev = s[s.index(before: index)]
        return prev == " " || prev == "\t"
    }

    private static func yamlUnquotedKeyEnd(in s: String, from start: String.Index) -> String.Index? {
        var i = start
        while i < s.endIndex {
            let c = s[i]
            if c == ":" {
                let after = s.index(after: i)
                if i > start && (after == s.endIndex || s[after] == " " || s[after] == "\t") {
                    return i
                }
                return nil
            }
            if c == "#" || c == "\"" || c == "'" || c == "{" || c == "[" { return nil }
            i = s.index(after: i)
        }
        return nil
    }
}
