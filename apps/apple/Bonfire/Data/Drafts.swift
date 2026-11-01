import Foundation

/// What is typed in a session's box and not sent yet, by hub and session.
/// Kept on the phone, so leaving the page, losing the hub or the app being
/// killed does not lose it; sending clears it (docs/ui-polish.md §4, F9).
enum Drafts {
    private static let defaultsKey = "drafts"

    private static var all: [String: String] {
        get { UserDefaults.standard.dictionary(forKey: defaultsKey) as? [String: String] ?? [:] }
        set { UserDefaults.standard.set(newValue, forKey: defaultsKey) }
    }

    static func text(hub: String, session: String) -> String {
        all["\(hub)|\(session)"] ?? ""
    }

    static func save(_ text: String, hub: String, session: String) {
        let k = "\(hub)|\(session)"
        var a = all
        guard a[k] ?? "" != text else { return }
        a[k] = text.isEmpty ? nil : text
        all = a
    }

    /// Drops a hub's drafts (the hub was removed).
    static func forget(hub: String) {
        all = all.filter { !$0.key.hasPrefix("\(hub)|") }
    }
}
