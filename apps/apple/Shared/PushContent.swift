import Foundation
import UserNotifications

/// How a push reads on iOS (docs/protocol.md §13.3). The hub sends the
/// session's title and the text as the alert and the rest of the data under
/// "bonfire"; the words around them are the app's, as on Android. The
/// notification extension dresses each push; the app answers its buttons.
enum PushContent {
    /// Buttons answer with "o:<option key>".
    nonisolated static let optionPrefix = "o:"
    /// Categories made for one card's options: "ix:<card id>".
    nonisolated static let cardPrefix = "ix:"
    /// The extension keeps this many cards' categories.
    nonisolated static let keepCards = 16

    nonisolated static func data(_ info: [AnyHashable: Any]) -> [String: String] {
        info["bonfire"] as? [String: String] ?? [:]
    }

    /// Hub / space identifier carried in a notification payload (`hub_id` or legacy `hub`).
    nonisolated static func hubId(_ d: [String: String]) -> String? {
        if let v = d["hub_id"], !v.isEmpty { return v }
        if let v = d["hub"], !v.isEmpty { return v }
        return nil
    }

    /// Deep link to open when the user taps a notification (docs/protocol.md §11.7, docs/spaces.md §3.3):
    /// switches space first using `hub_id`/`hub` (or `link` for `space_waiting`), then opens the
    /// session, project, or space.
    nonisolated static func routeURL(_ d: [String: String]) -> URL? {
        if d["kind"] == "space_waiting" {
            if let link = validSpaceLink(d["link"]) { return link }
            if let hub = hubId(d) {
                let encHub = hub.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? hub
                return URL(string: "bonfire://space/\(encHub)")
            }
            return nil
        }
        if d["kind"] == "pair_request", let hub = hubId(d),
           let req = d["request_id"]?.trimmingCharacters(in: .whitespacesAndNewlines), !req.isEmpty {
            var comps = URLComponents()
            comps.scheme = "bonfire"
            comps.host = "pair-request"
            comps.queryItems = [
                URLQueryItem(name: "hub", value: hub),
                URLQueryItem(name: "req", value: req),
            ]
            return comps.url
        }
        guard let hub = hubId(d) else { return validSpaceLink(d["link"]) }
        let encHub = hub.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? hub
        if d["kind"] == "plugin", let project = d["project"], !project.isEmpty {
            let encProject = project.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? project
            return URL(string: "bonfire://project/\(encHub)/\(encProject)")
        }
        if let session = d["session"], !session.isEmpty {
            let segs = [hub] + session.split(separator: "/", maxSplits: 2).map(String.init)
            let path = segs.map { $0.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? $0 }.joined(separator: "/")
            return URL(string: "bonfire://warp/" + path)
        }
        if let link = validSpaceLink(d["link"]) { return link }
        // Content-free relayed space notification (e.g. "公司有 2 件事要你回答"): switch to that space.
        return URL(string: "bonfire://space/\(encHub)")
    }

    /// Validates an explicit `bonfire://space/<hub_id>` link carried in a push payload (fail closed).
    private nonisolated static func validSpaceLink(_ raw: String?) -> URL? {
        guard let raw, !raw.isEmpty, let url = URL(string: raw),
              url.scheme == "bonfire", url.host == "space"
        else { return nil }
        let parts = url.pathComponents.dropFirst().filter { !$0.isEmpty }
        guard parts.count == 1 else { return nil }
        return url
    }

    /// Words a pushed notification: what it is about goes in the subtitle,
    /// with the machine; prefixes the title with the space name when present
    /// (docs/spaces.md §3.3). For `space_waiting` pushes (docs/protocol.md §11.7),
    /// keeps title strictly as the space name with no session content.
    nonisolated static func dress(_ c: UNMutableNotificationContent, _ d: [String: String]) {
        if d["kind"] == "space_waiting" {
            let space = (d["space"] ?? d["hub_name"] ?? d["title"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !space.isEmpty { c.title = space }
            c.subtitle = ""
            if c.body.isEmpty {
                if let text = d["text"], !text.isEmpty {
                    c.body = text
                } else if let n = Int(d["waiting"] ?? ""), n > 0 {
                    c.body = "有 \(n) 件事要你回答"
                }
            }
            return
        }
        if d["kind"] == "pair_request" {
            // Keep the hub's alert text (docs/protocol.md §9.8); only fill empty
            // fallbacks and prepend the space name when not already prefixed.
            let space = (d["space"] ?? d["hub_name"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if c.title.isEmpty {
                c.title = space.isEmpty ? "登录请求" : "\(space) · 登录请求"
            } else if !space.isEmpty {
                let prefix = "\(space) · "
                if !c.title.hasPrefix(prefix) && c.title != space {
                    c.title = prefix + c.title
                }
            }
            if c.body.isEmpty {
                let name = (d["name"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let code = (d["match_code"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let who = name.isEmpty ? "新设备" : name
                c.body = code.isEmpty ? "\(who) 请求登录" : "\(who) 请求登录 · 验证码 \(code)"
            }
            return
        }
        let space = (d["space"] ?? d["hub_name"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !space.isEmpty {
            let prefix = "\(space) · "
            if c.title.isEmpty {
                c.title = space
            } else if !c.title.hasPrefix(prefix) && c.title != space {
                c.title = prefix + c.title
            }
        }
        let machine = d["machine"] ?? ""
        switch d["kind"] {
        case "needs_you":
            c.subtitle = joined(cardHeadline(d["ix_kind"] ?? "", agent: d["agent"] ?? ""), machine)
        case "turn_done":
            let took = Int64(d["duration_ms"] ?? "").map { "，用了 " + duration($0) } ?? ""
            c.subtitle = joined("做完了" + took, machine)
        case "trouble":
            let lead = switch d["trouble_kind"] {
            case "stalled": "卡住了"
            case "interrupted": "中断了"
            default: ""
            }
            c.subtitle = joined(lead, machine)
            if c.body.isEmpty, let text = d["text"], !text.isEmpty {
                c.body = text
            }
        default:
            break
        }
    }

    private nonisolated static func joined(_ parts: String...) -> String {
        parts.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// The buttons a card's push can carry: permissions have their two, a
    /// dialog or a single question its options; plans need reading first.
    /// What cannot be undone is never allowed from a notification: only
    /// 「拒绝」 (docs/protocol.md §13.3).
    nonisolated static func options(_ d: [String: String]) -> [(key: String, label: String)] {
        if d["kind"] == "trouble" { return [] }
        switch d["ix_kind"] {
        case "permission":
            return [("allow", "允许"), ("deny", "拒绝")]
        case "permission_destructive":
            return [("deny", "拒绝")]
        case "permission_open":
            return [] // cannot be allowed just once: answered in the app
        case "question", "dialog":
            guard let b = d["options"]?.data(using: .utf8),
                  let arr = try? JSONSerialization.jsonObject(with: b) as? [[String: String]]
            else { return [] }
            return arr.compactMap { o in o["key"].map { ($0, displayLabel(o["label"] ?? $0)) } }
        default:
            return []
        }
    }

    nonisolated static func label(_ d: [String: String], action: String) -> String {
        let key = String(action.dropFirst(optionPrefix.count))
        return options(d).first { $0.key == key }?.label ?? key
    }

    /// Permissions answer from the lock screen only once it is unlocked.
    private nonisolated static func actions(_ opts: [(key: String, label: String)]) -> [UNNotificationAction] {
        opts.map { o in
            UNNotificationAction(identifier: optionPrefix + o.key, title: o.label,
                                 options: o.key == "deny" ? [.authenticationRequired, .destructive] : [.authenticationRequired])
        }
    }

    /// The categories the app always has: a permission's two buttons, and a
    /// destructive one's 「拒绝」 alone.
    nonisolated static var fixedCategories: Set<UNNotificationCategory> {
        Set(["permission", "permission_destructive"].map { kind in
            UNNotificationCategory(identifier: kind, actions: actions(options(["ix_kind": kind])), intentIdentifiers: [])
        })
    }

    /// Returns true when a delivered notification should be removed by a `dismiss`
    /// push with `ix` (`<interaction_id>` for `needs_you`, or `p:<request_id>` for
    /// `pair_request`, docs/protocol.md §9.8, §13.2).
    nonisolated static func matchesDismiss(_ delivered: [String: String], ix: String, dismissHub: String? = nil) -> Bool {
        guard !ix.isEmpty else { return false }
        if let dismissHub, !dismissHub.isEmpty, let deliveredHub = hubId(delivered), dismissHub != deliveredHub {
            return false
        }
        switch delivered["kind"] {
        case "needs_you":
            return delivered["ix"] == ix
        case "pair_request":
            if delivered["ix"] == ix { return true }
            guard let reqId = delivered["request_id"], !reqId.isEmpty else { return false }
            return ix == "p:\(reqId)" || ix == reqId
        default:
            return false
        }
    }

    /// Returns true when a delivered `pair_request` notification for `hubId` is no
    /// longer in the hub's pending set and can be tidied on reconnect.
    nonisolated static func shouldTidyPairRequest(_ delivered: [String: String], hubId: String, pendingRequestIDs: Set<String>) -> Bool {
        guard delivered["kind"] == "pair_request",
              PushContent.hubId(delivered) == hubId,
              let reqId = delivered["request_id"], !reqId.isEmpty
        else { return false }
        return !pendingRequestIDs.contains(reqId)
    }

    /// Returns true when a delivered `trouble` notification has been resolved.
    nonisolated static func shouldTidyTrouble(
        _ delivered: [String: String],
        knownSessions: Set<String>,
        troubleSessions: Set<String>,
        activeBatches: Set<String>
    ) -> Bool {
        guard delivered["kind"] == "trouble" else { return false }
        if let batchId = delivered["batch_id"], !batchId.isEmpty {
            return !activeBatches.contains(batchId)
        }
        guard let key = delivered["session"], !key.isEmpty else { return false }
        if !knownSessions.contains(key) { return true }
        return !troubleSessions.contains(key)
    }

    /// A category with this card's own options, or nil when it has none or
    /// a fixed category covers it.
    nonisolated static func cardCategory(_ d: [String: String]) -> UNNotificationCategory? {
        if d["kind"] == "trouble" { return nil }
        guard let ix = d["ix"], d["ix_kind"] == "question" || d["ix_kind"] == "dialog" else { return nil }
        let opts = options(d)
        guard !opts.isEmpty else { return nil }
        return UNNotificationCategory(identifier: cardPrefix + ix, actions: actions(opts), intentIdentifiers: [])
    }
}
