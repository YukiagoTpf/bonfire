import Foundation
import Testing
@testable import Bonfire

/// A plugin's board (docs/protocol.md §11.11) and a machine's checklist (§5.8).
struct BoardTests {
    private func card(_ id: String, column: String, group: String = "", waits: Bool = false, at: Int64 = 1) -> HubSession {
        let s = SessionSummary.with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "plugin:plaza"; $0.sessionID = id }
            $0.state = waits ? .needsYou : .idle
            $0.hostStatus = .idle
            $0.attention = waits ? .waitingOnYou : .quiet
            $0.boardColumn = column
            $0.group = group
            $0.updatedAtMs = at
            $0.workspaceName = "plaza"
        }
        return HubSession(hubId: "home", session: s, machine: "my-mac", onBoard: true)
    }

    private let columns: [BoardColumn] = [
        .with { $0.id = "todo"; $0.name = "待处理"; $0.droppable = true },
        .with { $0.id = "doing"; $0.name = "进行中" },
        .with { $0.id = "done"; $0.name = "完成"; $0.droppable = true; $0.confirm = true },
    ]

    @Test func cardsGoByColumnTheWaitingFirst() {
        let cards = BoardCards(columns: columns, sessions: [
            card("a", column: "doing", at: 5),
            card("b", column: "doing", waits: true, at: 1),
            card("c", column: "gone", at: 3),
            card("d", column: "done", at: 2),
        ])
        #expect(cards.cards("doing").map(\.session.ref.sessionID) == ["b", "a"])
        // A column the plugin no longer reports: the first.
        #expect(cards.cards("todo").map(\.session.ref.sessionID) == ["c"])
        #expect(cards.waiting("doing") == 1)
        #expect(cards.total == 4)
    }

    @Test func aGroupFilters() {
        let all = [card("a", column: "todo", group: "支付"), card("b", column: "todo", group: "搜索"), card("c", column: "doing", group: "支付")]
        let cards = BoardCards(columns: columns, sessions: all, group: "支付")
        #expect(cards.groups == ["搜索", "支付"] || cards.groups == ["支付", "搜索"])
        #expect(cards.total == 2)
        #expect(cards.cards("todo").map(\.session.ref.sessionID) == ["a"])
    }

    @Test func boardCardsStayOffAgents() {
        let home = HHome([card("a", column: "todo", waits: true), card("b", column: "doing")])
        #expect(home.needYou.isEmpty && home.solo.isEmpty)
        #expect(home.asking == 0)
    }

    @MainActor @Test func boardEntriesUseOnlyTheRequestedSpace() {
        let env = Bonfire_V1_Env.with {
            $0.machineID = "my-mac"
            $0.envID = "plugin:plaza"
            $0.name = "plaza"
            $0.caps = ["board"]
            $0.board = .with { $0.columns = columns }
        }
        func account(_ id: String) -> HubAccount {
            HubAccount(url: "wss://hub.example.com", hubId: id, hubName: id,
                       deviceId: "demo", role: "owner", token: "")
        }
        func fleet(column: String) -> Fleet {
            var fleet = Fleet()
            fleet.envs["my-mac/plugin:plaza"] = env
            let session = card("a", column: column, waits: true).session
            fleet.sessions[session.ref.key] = session
            return fleet
        }
        let suite = "app.bonfire.tests.board.\(UUID())"
        let defaults = UserDefaults(suiteName: suite)!
        defer { defaults.removePersistentDomain(forName: suite) }
        let hubs = Hubs(testHubs: [
            (account("home"), fleet(column: "todo"), true, false, nil),
            (account("work"), fleet(column: "doing"), true, false, nil),
        ], defaults: defaults)
        let entries = hubs.boards(hubId: "work")
        #expect(entries.map(\.route) == [.board(hub: "work", env: "my-mac/plugin:plaza", column: "doing")])
        #expect(hubs.boards(hubId: "missing").isEmpty)
    }

    @Test func anEnvShowsABoardWithCapsAndColumns() {
        var e = Bonfire_V1_Env.with { $0.hostKind = "plaza"; $0.caps = ["board"] }
        #expect(!e.showsBoard)
        e.board = .with { $0.columns = columns }
        #expect(e.showsBoard)
        e.caps = ["send"]
        #expect(!e.showsBoard)
    }

    @Test func aChecklistSaysWhatToFix() {
        let s = Bonfire_V1_SetupCheck.with {
            $0.herdrVersion = "0.9.1"
            $0.herdrOk = false
            $0.agents = [
                .with { $0.name = "claude"; $0.found = true; $0.hooksOk = true },
                .with { $0.name = "codex"; $0.found = true; $0.hooksOk = false },
                .with { $0.name = "pi"; $0.found = false },
            ]
        }
        let items = s.items
        #expect(items.map(\.state) == [.failed, .ok, .failed, .missing])
        #expect(items[0].fix == "herdr update")
        #expect(items[2].fix == "herdr integration install codex")
        #expect(s.problems == 2)
        let missing = Bonfire_V1_SetupCheck.with { $0.agents = [.with { $0.name = "claude" }] }
        #expect(missing.items.first?.fix?.contains("herdr") == true)
        #expect(missing.problems == 2)
    }
}
