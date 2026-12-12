import Foundation

struct ProcessEditDiff: Equatable, Identifiable {
    let id: String
    let text: String
}

struct ProcessFileEdit: Equatable, Identifiable {
    let id: String
    let path: String
    var added = 0
    var removed = 0
    var diffs: [ProcessEditDiff] = []

    var diff: String? {
        guard !diffs.isEmpty else { return nil }
        return diffs.map { diff in
            diff.text.utf8.last == 10 ? String(decoding: diff.text.utf8.dropLast(), as: UTF8.self) : diff.text
        }.joined(separator: "\n")
    }
}

struct ProcessChanges: Equatable {
    let files: [ProcessFileEdit]
    let added: Int
    let removed: Int

    var header: String { "改了 \(files.count) 个文件 +\(added) −\(removed)" }
    var preview: [ProcessFileEdit] { Array(files.prefix(3)) }
    var remainingCount: Int { max(0, files.count - 3) }
    var moreLabel: String? { remainingCount > 0 ? "还有 \(remainingCount) 个" : nil }

    init(blocks: [ProcessBlock], cwd: String) {
        var files: [ProcessFileEdit] = []
        var indexByID: [String: Int] = [:]
        for block in blocks {
            let calls: [ProcessCall]
            switch block.content {
            case .tools(let tools): calls = tools
            case .subagent(let row): calls = row.children
            default: continue
            }
            for call in calls where call.kind == .edit && !call.failed {
                let path = call.editPath
                if path.isEmpty && call.diff.isEmpty && call.added == 0 && call.removed == 0 { continue }
                let id = path.isEmpty ? "call:\(call.id)" : "path:\(path)"
                let index = indexByID[id] ?? files.count
                if index == files.count {
                    indexByID[id] = index
                    files.append(ProcessFileEdit(id: id, path: path.isEmpty ? "未命名文件" : relPath(path, cwd)))
                }
                files[index].added += call.added
                files[index].removed += call.removed
                if !call.diff.isEmpty { files[index].diffs.append(ProcessEditDiff(id: call.id, text: call.diff)) }
            }
        }
        self.init(files: files)
    }

    /// The hub records first-touch order and totals even when the items are unavailable.
    init(edits: [Bonfire_V1_FileEdit], cwd: String) {
        self.init(files: edits.map { edit in
            ProcessFileEdit(id: "path:\(edit.path)", path: relPath(edit.path, cwd),
                            added: Int(edit.linesAdded), removed: Int(edit.linesRemoved))
        })
    }

    private init(files: [ProcessFileEdit]) {
        self.files = files
        added = files.reduce(0) { $0 + $1.added }
        removed = files.reduce(0) { $0 + $1.removed }
    }
}

struct ProcessActivity: Equatable {
    let label: String
    let sinceMs: Int64
    let turnStartedAtMs: Int64

    func line(at nowMs: Int64) -> String {
        let time = sinceMs > 0 ? processTime(processDuration(from: sinceMs, to: nowMs)) : ""
        return time.isEmpty ? label : "\(label) · \(time)"
    }

    func totalLabel(at nowMs: Int64) -> String? {
        let total = turnStartedAtMs > 0 ? processDuration(from: turnStartedAtMs, to: nowMs) : 0
        return total >= 60_000 ? "共 \(duration(total))" : nil
    }
}

/// Lexical paths from the agent's filesystem. An outside path retains its original spelling.
func relPath(_ path: String, _ cwd: String) -> String {
    let dir = cwd.trimmed.replacingOccurrences(of: "\\", with: "/")
    guard !dir.isEmpty, !path.isEmpty else { return path }
    let target = path.replacingOccurrences(of: "\\", with: "/")
    func withoutTrailingSlashes(_ value: String) -> String {
        if value == "/" { return value }
        if value.range(of: #"^[A-Za-z]:/+$"#, options: .regularExpression) != nil { return String(value.prefix(3)) }
        guard let end = value.lastIndex(where: { $0 != "/" }) else { return "/" }
        return String(value[...end])
    }
    let base = withoutTrailingSlashes(dir)
    let ignoreCase = dir.hasPrefix("//") || dir.range(of: #"^[A-Za-z]:/"#, options: .regularExpression) != nil
    func comparable(_ value: String) -> String { ignoreCase ? value.lowercased() : value }
    if comparable(withoutTrailingSlashes(target)) == comparable(base) { return "." }
    let prefix = base.hasSuffix("/") ? base : base + "/"
    guard comparable(target).hasPrefix(comparable(prefix)) else { return path }
    let relative = target.dropFirst(prefix.count)
    return relative.isEmpty ? "." : String(relative)
}
