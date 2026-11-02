import Foundation

/// What is typed in a session's box and not sent yet, by hub and session,
/// with when it was last edited. Kept on the phone, so leaving the page,
/// losing the hub or the app being killed does not lose it; sending clears
/// it (docs/ui-polish.md §4, F9). The hub keeps a copy for the other
/// devices; the latest edit wins (docs/architecture.md §8.6).
enum Drafts {
    private static let textsKey = "drafts"
    private static let timesKey = "draftTimes"

    private static var texts: [String: String] {
        get { UserDefaults.standard.dictionary(forKey: textsKey) as? [String: String] ?? [:] }
        set { UserDefaults.standard.set(newValue, forKey: textsKey) }
    }

    /// Unix milliseconds; missing for drafts kept before the hub had them.
    private static var times: [String: Int64] {
        get { UserDefaults.standard.dictionary(forKey: timesKey) as? [String: Int64] ?? [:] }
        set { UserDefaults.standard.set(newValue, forKey: timesKey) }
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
        var t = texts
        t[k] = text.isEmpty ? nil : text
        texts = t
        var a = times
        a[k] = at
        times = a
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
    }
}
