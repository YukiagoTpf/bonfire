import Foundation

/// What is typed in a session's box and not sent yet, by hub and session,
/// with when it was last edited. Kept on the phone, so leaving the page,
/// losing the hub or the app being killed does not lose it (all but the
/// last second of typing); sending clears it (docs/ui-polish.md §4, F9). The hub keeps a copy for the other
/// devices; the latest edit wins (docs/architecture.md §8.6).
enum Drafts {
    private static let textsKey = "drafts"
    private static let timesKey = "draftTimes"

    // Read once and written back a second after the last change: a write
    // to UserDefaults on every key would wake every @AppStorage view.
    private static var texts = UserDefaults.standard.dictionary(forKey: textsKey) as? [String: String] ?? [:]
    /// Unix milliseconds; missing for drafts kept before the hub had them.
    private static var times = UserDefaults.standard.dictionary(forKey: timesKey) as? [String: Int64] ?? [:]
    private static var writing: Task<Void, Never>?

    private static func changed() {
        writing?.cancel()
        writing = Task {
            try? await Task.sleep(for: .seconds(1))
            if !Task.isCancelled { flush() }
        }
    }

    /// Writes what changed now (the app goes to the background).
    static func flush() {
        writing?.cancel()
        writing = nil
        UserDefaults.standard.set(texts, forKey: textsKey)
        UserDefaults.standard.set(times, forKey: timesKey)
    }

    static func text(hub: String, session: String) -> String {
        texts["\(hub)|\(session)"] ?? ""
    }

    /// When the draft was last edited, here or on another device; 0 if never.
    static func editedAt(hub: String, session: String) -> Int64 {
        times["\(hub)|\(session)"] ?? 0
    }

    static func save(_ text: String, at: Int64, hub: String, session: String) {
        let k = "\(hub)|\(session)"
        texts[k] = text.isEmpty ? nil : text
        times[k] = at
        changed()
    }

    /// The sessions of a hub that have a draft or a time.
    static func sessions(hub: String) -> [String] {
        let p = "\(hub)|"
        return Set(texts.keys).union(times.keys).filter { $0.hasPrefix(p) }.map { String($0.dropFirst(p.count)) }
    }

    /// Drops a hub's drafts (the hub was removed).
    static func forget(hub: String) {
        texts = texts.filter { !$0.key.hasPrefix("\(hub)|") }
        times = times.filter { !$0.key.hasPrefix("\(hub)|") }
        flush()
    }
}
