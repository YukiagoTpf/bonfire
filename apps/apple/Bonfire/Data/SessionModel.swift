import Foundation
import Observation

typealias Turn = Bonfire_V1_Turn
typealias Item = Bonfire_V1_Item

/// How a message went (docs/protocol.md §8.1).
enum SendOutcome {
    case sent
    case refused(Bonfire_V1_SendRefusal, String)
    case failed(String, maybeSent: Bool)
}

extension Bonfire_V1_SessionRef {
    /// From "machine/env/session".
    init(key: String) {
        let p = key.split(separator: "/", maxSplits: 2, omittingEmptySubsequences: false).map(String.init)
        self.init()
        machineID = p[0]
        envID = p.count > 1 ? p[1] : ""
        sessionID = p.count > 2 ? p[2] : ""
    }
}

/// One open session page: follows `session/<key>` and pages turns and items
/// (docs/protocol.md §6). Lives while `run()` runs.
@Observable
final class SessionModel {
    /// Oldest first.
    private(set) var turns: [Turn] = []
    private(set) var hasEarlier = true
    /// Items of the turns that were opened, by seq.
    private(set) var items: [UInt64: Item] = [:]
    /// What the agent is writing right now (docs/protocol.md §6.4).
    private(set) var liveTail = ""
    private(set) var loaded = false
    private(set) var error: String?

    let ref: SessionRef
    @ObservationIgnored private let link: HubLink
    @ObservationIgnored private var topic: String { "session/\(ref.key)" }

    init(link: HubLink, key: String) {
        self.link = link
        ref = SessionRef(key: key)
    }

    /// Follows the session until cancelled, subscribing again whenever the
    /// link comes back.
    func run() async {
        async let events: Void = pump(link.events())
        async let statuses: Void = follow(link.statuses())
        _ = await (events, statuses)
        link.send(.with { $0.unsubscribe = .with { $0.topic = topic } })
    }

    private func pump(_ events: AsyncStream<Envelope>) async {
        for await ev in events { handle(ev) }
    }

    private func follow(_ statuses: AsyncStream<LinkStatus>) async {
        for await st in statuses where st.isOnline { await subscribe() }
    }

    private func subscribe() async {
        // A session that was just started may not have reached the hub yet.
        for attempt in 0..<20 {
            do {
                _ = try await link.call(.with { $0.subscribe = .with { $0.topic = topic; $0.lazyImages = true } })
                await markSeen()
                return
            } catch let e as HubError where e.code == "not_found" && attempt < 19 {
                try? await Task.sleep(for: .seconds(1))
            } catch {
                self.error = error.localizedDescription
                loaded = true
                return
            }
        }
    }

    private func mine(_ r: SessionRef) -> Bool { r.key == ref.key }

    private func handle(_ ev: Envelope) {
        switch ev.body {
        case .sessionSnapshot(let s) where mine(s.session):
            turns = merge(s.rewritten || !loaded ? [] : turns, s.turns)
            if s.rewritten { items = [:] }
            loaded = true
            error = nil
        case .sessionItems(let s) where mine(s.session):
            for i in s.items { items[i.seq] = i }
        case .turnUpdate(let u) where mine(u.session):
            turns = merge(turns, u.turns)
        case .liveTail(let t) where mine(t.session):
            liveTail = t.text
        default:
            break
        }
    }

    /// Upserts turns by id and keeps them in order.
    private func merge(_ old: [Turn], _ new: [Turn]) -> [Turn] {
        if new.isEmpty { return old }
        var byID: [String: Turn] = [:]
        for t in old { byID[t.turnID] = t }
        for t in new { byID[t.turnID] = t }
        return byID.values.sorted { $0.seqFrom < $1.seqFrom }
    }

    /// Loads the page of turns before the oldest one shown.
    func loadEarlier() async {
        guard let first = turns.first,
              let r = try? await link.call(.with {
                  $0.turnsPageRequest = .with { $0.session = ref; $0.beforeTurnID = first.turnID; $0.limit = 20 }
              }),
              case .turnsPage(let page) = r.body
        else { return }
        turns = merge(turns, page.turns)
        hasEarlier = page.hasMore_p
    }

    /// Loads a turn's items (when its steps are opened).
    func loadItems(_ t: Turn) async {
        if (t.seqFrom...max(t.seqFrom, t.seqTo)).allSatisfy({ items[$0] != nil }) { return }
        var from = t.seqFrom
        while from <= t.seqTo {
            guard let r = try? await link.call(.with {
                $0.itemsRequest = .with { $0.session = ref; $0.seqFrom = from; $0.seqTo = t.seqTo; $0.lazyImages = true }
            }), case .itemsPage(let page) = r.body, let last = page.items.last else { return }
            for i in page.items { items[i.seq] = i }
            from = last.seq + 1
            if !page.moreAfter { return }
        }
    }

    func send(_ text: String, msgID: String, clearDraft: String = "") async -> SendOutcome {
        let unsure = "不确定有没有发出去，看看电脑上的终端"
        do {
            let r = try await link.call(.with {
                $0.sendMessage = .with { $0.session = ref; $0.text = text; $0.clientMsgID = msgID; $0.clearDraft_p = clearDraft }
            })
            if case .sendResult(let res) = r.body, res.delivery == .unknown { return .failed(unsure, maybeSent: true) }
            return .sent
        } catch let e as HubError {
            if let d = e.detail, case .refusal(let refusal)? = d.detail {
                if refusal.delivery == .unknown { return .failed(unsure, maybeSent: true) }
                return .refused(refusal, refusalText(refusal))
            }
            return .failed(e.message.isEmpty ? e.code : e.message, maybeSent: e.detail?.inFlight == true)
        } catch {
            return .failed(error.localizedDescription, maybeSent: false)
        }
    }

    /// Nil on success, else why not.
    func interrupt() async -> String? {
        do {
            _ = try await link.call(.with { $0.interrupt = .with { $0.session = ref } })
            return nil
        } catch {
            return error.localizedDescription
        }
    }

    func markSeen() async {
        _ = try? await link.call(.with { $0.markSeen = .with { $0.session = ref } })
    }
}

func refusalText(_ r: Bonfire_V1_SendRefusal) -> String {
    switch r.refusal {
    case .dialogOpen: "终端里有对话框挡着，先处理它"
    case .inputDraft: "电脑上的输入框里有没发出去的字"
    case .paneChanged: "那个窗格里已经换成别的程序或会话了"
    case .sessionOffline: "agent 没在运行"
    case .envOffline: "那台机器离线了"
    default: "没发出去"
    }
}
