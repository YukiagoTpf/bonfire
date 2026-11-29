import Foundation

/// The calls and results in a turn, including updates in other work groups.
struct TurnTools {
    var calls: [UInt64: Item] = [:]
    var results: [String: Item] = [:]

    init(_ items: [Item]) {
        var first: [String: UInt64] = [:]
        for item in items {
            let id = item.toolUseID
            switch item.kind {
            case .toolUse:
                if !id.isEmpty, let seq = first[id], let call = calls[seq] {
                    calls[seq] = Self.merge(call, item)
                } else {
                    calls[item.seq] = item
                    if !id.isEmpty { first[id] = item.seq }
                }
            case .toolResult where !id.isEmpty:
                results[id] = item
            default:
                break
            }
        }
        for (id, result) in results {
            if let seq = first[id], let call = calls[seq] {
                calls[seq] = Self.merge(call, result)
            } else {
                results.removeValue(forKey: id)
            }
        }
    }

    private static func merge(_ call: Item, _ update: Item) -> Item {
        var out = call
        if update.kind == .toolUse {
            if !update.toolName.isEmpty { out.toolName = update.toolName }
            if !update.toolInput.isEmpty { out.toolInput = update.toolInput }
            if update.toolKind != .unspecified { out.toolKind = update.toolKind }
            if !update.toolSummary.isEmpty { out.toolSummary = update.toolSummary }
        }
        if !update.filePath.isEmpty { out.filePath = update.filePath }
        if !update.diff.isEmpty || update.linesAdded != 0 || update.linesRemoved != 0 {
            out.diff = update.diff
            out.linesAdded = update.linesAdded
            out.linesRemoved = update.linesRemoved
        }
        return out
    }
}
