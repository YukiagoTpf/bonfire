import Foundation
import UserNotifications

/// Dresses each push before it shows (docs/protocol.md §13.3): the app's
/// words, and buttons for a card's options. Buttons need a category, which
/// must be in place before the notification shows; categories are set for
/// the whole app, so the ones for earlier cards are kept, up to a few.
final class NotificationService: UNNotificationServiceExtension {
    private let reply = Reply()

    override func didReceive(_ request: UNNotificationRequest, withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void) {
        guard let content = request.content.mutableCopy() as? UNMutableNotificationContent else {
            contentHandler(request.content)
            return
        }
        let d = PushContent.data(content.userInfo)
        PushContent.dress(content, d)
        reply.set(content, contentHandler)
        // Content-free relayed attention push (docs/protocol.md §11.7) and sign-in requests
        // (§9.8: approval opens the app to verify the 4 digits): deliver dressed content as-is.
        if d["kind"] == "space_waiting" || d["kind"] == "pair_request" {
            reply.send()
            return
        }
        if d["kind"] == "needs_you" { replaceTurnDone(d) }
        guard let id = PushContent.cardCategory(d)?.identifier else {
            reply.send()
            return
        }
        let keep = recentCards(adding: id)
        let reply = reply
        UNUserNotificationCenter.current().getNotificationCategories { existing in
            var all = existing.filter { !$0.identifier.hasPrefix(PushContent.cardPrefix) || keep.contains($0.identifier) }
            if let c = PushContent.cardCategory(d) { all.update(with: c) }
            UNUserNotificationCenter.current().setNotificationCategories(all)
            // Reading them back waits until they are in.
            UNUserNotificationCenter.current().getNotificationCategories { _ in
                reply.send(category: id)
            }
        }
    }

    override func serviceExtensionTimeWillExpire() {
        reply.send()
    }

    /// One notification per session (docs/protocol.md §13.2): a card takes
    /// the place of the session's "done".
    private func replaceTurnDone(_ d: [String: String]) {
        UNUserNotificationCenter.current().getDeliveredNotifications { shown in
            let ids = shown.filter {
                let o = PushContent.data($0.request.content.userInfo)
                return o["kind"] == "turn_done" && o["hub"] == d["hub"] && o["session"] == d["session"]
            }.map(\.request.identifier)
            if !ids.isEmpty { UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: ids) }
        }
    }

    /// The categories of the last few cards, newest last.
    private func recentCards(adding id: String) -> Set<String> {
        let key = "cards"
        var ids = (UserDefaults.standard.stringArray(forKey: key) ?? []).filter { $0 != id } + [id]
        ids = Array(ids.suffix(PushContent.keepCards))
        UserDefaults.standard.set(ids, forKey: key)
        return Set(ids)
    }
}

/// Hands the dressed content over once, whichever comes first: done, or
/// out of time.
private final class Reply: @unchecked Sendable {
    private let lock = NSLock()
    private var content: UNMutableNotificationContent?
    private var handler: ((UNNotificationContent) -> Void)?

    func set(_ c: UNMutableNotificationContent, _ h: @escaping (UNNotificationContent) -> Void) {
        lock.withLock {
            content = c
            handler = h
        }
    }

    func send(category: String? = nil) {
        let (c, h) = lock.withLock {
            defer { handler = nil }
            return (content, handler)
        }
        guard let c, let h else { return }
        if let category { c.categoryIdentifier = category }
        h(c)
    }
}
