import Foundation
import SwiftUI
import Testing
import UIKit
@testable import Bonfire

struct LayoutHTests {
    private func session(_ id: String, _ state: SessionState = .idle, project: String = "acme-api",
                         role: SessionRole = .unspecified, attention: Attention = .quiet,
                         parent: String? = nil) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = id }
            $0.state = state
            $0.hostStatus = state == .working ? .working : .idle
            $0.workspaceName = project
            $0.role = role
            $0.attention = attention
            $0.updatedAtMs = 1
            if let parent { $0.parent = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = parent } }
        }
    }

    private func item(_ s: SessionSummary) -> HubSession { HubSession(hubId: "home", session: s, machine: "my-mac") }

    private func permission(_ summary: String, destructive: Bool = false) -> Interaction {
        .with {
            $0.id = "i"
            $0.state = .pending
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = summary
                if destructive { $0.options = [.with { $0.id = "y"; $0.kind = "allow_once"; $0.destructive = true }] }
            }
        }
    }

    @Test func namesOnScreen() {
        #expect(HNames.projectKeeper("acme-api") == "acme-api Keeper")
        #expect(HNames.of(item(session("k", role: .keeper))) == "acme-api Keeper")
        #expect(HNames.of(item(session(fireKeeperSessionID))) == "Fire Keeper")
        #expect(HNames.agents == "Agents")
    }

    @Test func aPermissionIsAllowedOnceFromItsRow() {
        let ask = HAsk(item: item(session("l", .needsYou, role: .leader, attention: .waitingOnYou)), card: permission("npm test"))
        guard case .allow(let r) = ask.answer else { Issue.record("not allow"); return }
        #expect(r.permission.allow && r.permission.scope == .once)
        #expect(ask.line == "要运行 npm test")
        #expect(ask.answered() == "已允许这一次：npm test")
        #expect(!ask.destructive)
    }

    @Test func aDestructivePermissionOnlyOpensTheSession() {
        let ask = HAsk(item: item(session("l", .needsYou, role: .leader, attention: .waitingOnYou)),
                       card: permission("rm -rf build", destructive: true))
        #expect(ask.destructive)
        guard case .open = ask.answer else { Issue.record("a destructive permission was answerable from a row"); return }
    }

    @Test func aSingleChoiceOffersItsOptionsRecommendedFirst() {
        let card = Interaction.with {
            $0.id = "q"
            $0.state = .pending
            $0.question = .with {
                $0.questions = [.with {
                    $0.question = "要不要连港股一起支持？"
                    $0.options = ["只做日股", "一起做 (Recommended)"].map { l in .with { $0.label = l } }
                }]
            }
        }
        var s = session("l", .needsYou, role: .leader, attention: .waitingOnYou)
        s.escalation = .with { $0.text = "要不要连港股一起支持？"; $0.interactionID = "q" }
        let ask = HAsk(item: item(s), card: card)
        guard case .choose(let options) = ask.answer else { Issue.record("not choose"); return }
        #expect(options.first?.primary == true)
        #expect(options.first.map(optionLabel) == "一起做")
        #expect(options.count == 2)
        // Its own question, without 「Leader 求助：」 on its own row (0.4).
        #expect(ask.line == "要不要连港股一起支持？")
    }

    @Test func redDotsAreOnSmithsLeadersAndSoloNotWorkersOrTheFireKeeper() {
        #expect(asksUser(item(session("l", .needsYou, role: .leader, attention: .waitingOnYou))))
        #expect(asksUser(item(session("k", .needsYou, role: .keeper, attention: .waitingOnYou))))
        #expect(!asksUser(item(session("w", .needsYou, role: .worker, attention: .waitingOnYou))))
        #expect(!asksUser(item(session(fireKeeperSessionID, .needsYou, attention: .waitingOnYou))))
        #expect(!asksUser(item(session("l2", .working, role: .leader, attention: .running))))
    }

    @Test func theHomeLeavesOutTheFireKeeperAndCountsAsks() {
        let home = HHome([
            item(session(fireKeeperSessionID)),
            item(session("k", role: .keeper)),
            item(session("l1", .working, role: .leader, attention: .running, parent: "k")),
            item(session("l2", .needsYou, role: .leader, attention: .waitingOnYou, parent: "k")),
            item(session("s1", .needsYou, project: "blog", attention: .waitingOnYou)),
            item(session("s2", .working, project: "blog", attention: .running)),
        ])
        #expect(home.sections.keepers.map(\.session.ref.sessionID) == ["k"])
        #expect(home.asking == 2)
        #expect(home.needYou.map(\.session.session.ref.sessionID).sorted() == ["l2", "s1"])
        #expect(home.solo.map(\.session.ref.sessionID) == ["s1", "s2"])
        #expect(home.soloCount == 2)
        #expect(!home.isEmpty)
    }

    @Test func aTakenOverWorkerThatAsksHasARowToAnswerOn() {
        var taken = session("w", .needsYou, role: .worker, attention: .waitingOnYou, parent: "l")
        taken.takenOver = true
        let home = HHome([
            item(session("k", role: .keeper)),
            item(session("l", .working, role: .leader, attention: .running, parent: "k")),
            item(taken),
        ])
        #expect(home.asking == 1)
        #expect(home.solo.map(\.session.ref.sessionID) == ["w"])
        // Not on its Leader's row: it is the user's now.
        let leader = home.sections.leaders.flatMap(\.leaders)[0]
        #expect(askingWorker(leader, children: home.sections.children[leader.id] ?? []) == nil)
    }

    @Test func aWorkerThatAsksUnderARunningLeaderPutsItsQuestionOnTheLeadersRow() {
        var w = session("w2", .needsYou, role: .worker, attention: .waitingOnYou, parent: "l")
        w.brief.goal = "查慢查询"
        w.escalation = .with { $0.text = "要不要加索引？" }
        let home = HHome([
            item(session("k", role: .keeper)),
            item(session("l", .working, role: .leader, attention: .running, parent: "k")),
            item(w),
        ])
        let leader = home.sections.leaders.flatMap(\.leaders)[0]
        let children = home.sections.children[leader.id] ?? []
        // The dot on the Leader's row, as web layout H; the Worker has no row of its own.
        #expect(asksUser(leader, children: children))
        #expect(home.asking == 1)
        #expect(home.solo.isEmpty)
        let worker = askingWorker(leader, children: children)
        #expect(worker?.session.ref.sessionID == "w2")
        let ask = HAsk(item: leader, card: nil, worker: worker)
        #expect(ask.line == "查慢查询（Worker）：要不要加索引？")
        // A folded group keeps that Leader shown.
        let others = (0..<4).map { item(session("o\($0)", .working, role: .leader, attention: .running)) }
        let g = LeaderGroup(project: "acme-api", leaders: others + [leader])
        #expect(HHome.shown(g, unfolded: false, children: home.sections.children).contains(leader))
        // Every row that lights the 「Agents」 dot is on the page.
        let rows = home.sections.keepers + home.sections.leaders.flatMap(\.leaders) + home.solo
        #expect(rows.filter { asksUser($0, children: home.sections.children[$0.id] ?? []) }.count == home.asking)
    }

    @Test func leadersStayWhereTheyFirstCame() {
        let a = item(session("a", .working, role: .leader, attention: .running))
        let b = item(session("b", .needsYou, project: "zeta", role: .leader, attention: .waitingOnYou))
        let c = item(session("c", .needsYou, role: .leader, attention: .waitingOnYou))
        // HomeSections puts the waiting first, and their group first.
        let groups = [LeaderGroup(project: "zeta", leaders: [b]), LeaderGroup(project: "acme-api", leaders: [c, a])]
        // a came before c: answered or not, it stays first; groups A–Z.
        let seen = [a.id: 0, b.id: 1, c.id: 2]
        let stable = HHome.stable(groups, seen: seen)
        #expect(stable.map(\.project) == ["acme-api", "zeta"])
        #expect(stable[0].leaders.map(\.session.ref.sessionID) == ["a", "c"])
    }

    @Test func aFoldedGroupKeepsItsAskingLeader() {
        let leaders = (0..<5).map { i in
            item(session("l\(i)", i == 4 ? .needsYou : .working, role: .leader, attention: i == 4 ? .waitingOnYou : .running))
        }
        let g = LeaderGroup(project: "acme-api", leaders: leaders)
        #expect(HHome.shown(g, unfolded: false).map(\.session.ref.sessionID) == ["l0", "l1", "l2", "l4"])
        #expect(HHome.shown(g, unfolded: true).count == 5)
    }

    @Test func aLeadersStatusLine() {
        var s = session("l", .working, role: .leader, attention: .running)
        s.activity = "跑 npm test"
        s.brief.now = "在写测试"
        s.todos = [.with { $0.status = .done }, .with { $0.status = .inProgress }, .with { $0.status = .pending }]
        s.linesAdded = 58
        s.linesRemoved = 12
        var team = TeamLine()
        team.workers = 2
        team.failed = 1
        let st = LeaderStatus(item(s), team: team)
        #expect(st.doing == "跑 npm test")
        #expect(st.todoDone == 1 && st.todoTotal == 3)
        #expect(st.spoken == "跑 npm test，待办做完 1 项，共 3 项，加了 58 行，删了 12 行，2 个 Worker，1 个出错")
        // Not working: the brief's now.
        s.state = .idle
        #expect(LeaderStatus(item(s), team: TeamLine()).doing == "在写测试")
    }

    @Test func theDemoHubResolvesACard() {
        var f = DemoFleet.h(now: 1_000_000)
        let lg = "my-pc/native/claude:lg"
        #expect(f.sessions[lg]?.attention == .waitingOnYou)
        f.resolveDemo("i-cert", .with { $0.permission = .with { $0.allow = true; $0.scope = .once } })
        #expect(f.interactions["i-cert"]?.state == .resolved)
        #expect(f.sessions[lg]?.attention == .running)
        // The escalated question clears the leader that passed it up.
        f.resolveDemo("i-esc", .with { $0.answers = .with { $0.answers = [.with { $0.selected = ["日股、港股一起做"] }] } })
        #expect(f.sessions["my-mac/native/claude:l22"]?.hasEscalation == false)
    }

    @Test func theDemoFleetHasWhatLayoutHShows() {
        let f = DemoFleet.h(now: 1_000_000)
        let listed = f.sessions.values.map { HubSession(hubId: "demo", session: $0, machine: $0.ref.machineID) }
        let home = HHome(listed)
        #expect(Set(home.sections.keepers.map(\.project)).count >= 3)
        #expect(home.sections.leaders.reduce(0) { $0 + $1.leaders.count } >= 6)
        let asks = home.sections.leaders.flatMap(\.leaders).filter { asksUser($0) }.map { HAsk(item: $0, card: f.userCard($0.session)) }
        let allows = asks.filter { if case .allow = $0.answer { true } else { false } }.count
        let chooses = asks.filter { if case .choose = $0.answer { true } else { false } }.count
        let destructive = asks.filter(\.destructive).count
        #expect(allows >= 1 && chooses >= 1 && destructive >= 1)
    }

    // A headless agent's card offering only wider grants (a Codex network
    // request): the daemon refuses 「允许这一次」 there (protocol 7.2), so the
    // row offers the session, and no card anywhere allows once in one tap.
    @Test func aPermissionOfferingOnlyWiderGrantsOpensTheSession() {
        var card = permission("curl example.com")
        card.permission.scopes = [.always]
        card.permission.options = [
            .with { $0.id = "a"; $0.kind = "allow_always" },
            .with { $0.id = "d"; $0.kind = "deny_once" },
        ]
        card.permission.grants = [.with { $0.scope = .always; $0.optionID = "a" }]
        #expect(!offersOnce(card.permission))
        let ask = HAsk(item: item(session("s", .needsYou, attention: .waitingOnYou)), card: card)
        guard case .open = ask.answer else { Issue.record("allowed once from a row on a card without once"); return }
        #expect(!ask.destructive)
        // Nothing to tap away from the session: its grants are a second tap there.
        #expect(quickAnswers(card).isEmpty)
        guard case .open = cardReply(card) else { Issue.record("a brief answers a card without once"); return }
    }

    @Test func whetherACardOffersOnce() {
        // From the screen or a hook: by its scopes; none said is once.
        #expect(offersOnce(.with { $0.scopes = [.once, .session] }))
        #expect(offersOnce(.with { _ in }))
        #expect(!offersOnce(.with { $0.scopes = [.session] }))
        // A headless agent's: by its options.
        #expect(offersOnce(.with { $0.options = [.with { $0.kind = "allow_once" }, .with { $0.kind = "allow_always" }] }))
        #expect(!offersOnce(.with { $0.scopes = [.once]; $0.options = [.with { $0.kind = "allow_session" }] }))
        // A runtime card with no options offers nothing to allow.
        #expect(!offersOnce(.with { _ in }, via: .runtime))
        #expect(offersOnce(.with { _ in }, via: .hook))
    }

    // A real hub's plan card: its markdown starts 「# 添加 LICENSE 文件」.
    @Test func aPlanSaysItWantsApprovalByItsTitleAndOpensTheSession() {
        let card = Interaction.with {
            $0.id = "p"
            $0.state = .pending
            $0.plan = .with { $0.planMarkdown = "\n# 添加 **LICENSE** 文件\n\n## Context\n目录是空的。" }
        }
        let ask = HAsk(item: item(session("s", .needsYou, attention: .waitingOnYou)), card: card)
        #expect(ask.line == "计划待批：添加 LICENSE 文件")
        #expect(ask.isPlan && ask.openLabel == "看计划")
        guard case .open = ask.answer else { Issue.record("a plan answered on a row"); return }
        #expect(planTitle("") == "")
        #expect(cardLine(.with { $0.plan = .with { $0.planMarkdown = "  " } }) == "计划待批")
    }

    // Answered on its row, a session on its own is back at work: it would
    // leave the page at once, its 「已允许这一次」 unseen (5.11). Kept, it
    // stays till the line closes.
    @Test func anAnsweredSoloRowStaysInNeedYouWhileItSaysSo() {
        let answered = item(session("s1", .working, project: "blog", attention: .running))
        let asking = item(session("s2", .needsYou, project: "blog", attention: .waitingOnYou))
        #expect(HHome([answered, asking]).needYou.map(\.session.session.ref.sessionID) == ["s2"])
        let kept = HHome([answered, asking], keep: [answered.id])
        #expect(kept.needYou.map(\.session.session.ref.sessionID).sorted() == ["s1", "s2"])
        #expect(kept.soloCount == 2)
        #expect(kept.asking == 1)
    }

    @Test func soloRowsStayWhereTheyFirstCame() {
        let a = item(session("a", .unread, attention: .new))
        let b = item(session("b", .needsYou, attention: .waitingOnYou))
        // HomeSections puts the waiting first; a came first, so it stays first.
        #expect(HHome.stable([b, a], seen: [a.id: 0, b.id: 1]).map(\.session.ref.sessionID) == ["a", "b"])
        // One not seen yet goes last.
        let c = item(session("c", .needsYou, attention: .waitingOnYou))
        #expect(HHome.stable([c, b, a], seen: [a.id: 0, b.id: 1]).map(\.session.ref.sessionID) == ["a", "b", "c"])
    }

    @MainActor @Test func anAnsweredRowKeepsItsQuestionAndDotUntilItCloses() {
        let asks = HAsks()
        let s = item(session("s", .working, attention: .running))
        // Not asking, nothing held: no question on the row.
        #expect(asks.ask(s, asking: false) { HAsk(item: s, card: nil) }.map { $0.line } == nil)
        asks.hold(s.id, "已允许这一次：npm test", line: "要运行 npm test")
        // The card is gone, the row still says what it answered.
        #expect(asks.ask(s, asking: false) { HAsk(item: s, card: nil) }?.line == "要运行 npm test")
        #expect(asks.holding == [s.id])
        asks.cancelClears()
    }

    @Test func layoutHUsesWaitingAndCardWording() {
        #expect(HNames.waiting == "待回答")
        #expect(HNames.cardHeadline("plan", agent: "claude") == "计划待批")
        #expect(HNames.cardHeadline("permission", agent: "claude") == nil)
    }

    @Test func aSmithCountsOnlyItsLeadersAtWork() {
        let k = item(session("k", role: .keeper))
        var team = TeamLine()
        team.leaders = 1
        // Its one Leader waits on it, idle: the Smith is not busy.
        #expect(smithState(k, team: team) == "空闲")
        team.leadersWorking = 1
        #expect(smithState(k, team: team) == "1 个 Leader 工作中")
        #expect(smithState(item(session("k2", .working, role: .keeper)), team: TeamLine()) == "工作中")
    }

    // A real headless Claude's Bash card: its summary is the agent's
    // description, the command only in the input. The row shows and
    // allows the command, not the description.
    @Test func aRowShowsTheCommandNotTheAgentsDescriptionOfIt() {
        var card = permission("Check whether style.txt already exists")
        card.permission.input = #"{"command":"ls -la style.txt","description":"Check whether style.txt already exists"}"#
        let ask = HAsk(item: item(session("s", .needsYou, attention: .waitingOnYou)), card: card)
        #expect(ask.line == "要运行 ls -la style.txt")
        #expect(ask.answered() == "已允许这一次：ls -la style.txt")
        // A file's card keeps its summary (the path, shortened).
        var write = permission("note.txt")
        write.permission.toolName = "Write"
        write.permission.input = #"{"file_path":"/home/me/proj/note.txt","content":"hi"}"#
        #expect(permissionSubject(write.permission) == "note.txt")
        #expect(HAsk(item: item(session("s", .needsYou, attention: .waitingOnYou)), card: write).line == "要改 note.txt")
    }

    private func runtimeCard(_ p: Bonfire_V1_PermissionRequest) -> Interaction {
        .with { $0.id = "r"; $0.state = .pending; $0.via = .runtime; $0.permission = p }
    }

    // The tabs' briefs and home cards (the release default) follow the same
    // rule as layout H's rows: one tap allows only this once, only an
    // undoable card offering once, only with its command shown; a wider
    // grant is never one tap away from the session page (6.4).
    @Test func briefsAndHomeCardsNeverAllowWiderInOneTap() {
        let once = Bonfire_V1_PermissionOption.with { $0.id = "o"; $0.kind = "allow_once" }
        let session = Bonfire_V1_PermissionOption.with { $0.id = "s"; $0.kind = "allow_session" }
        let always = Bonfire_V1_PermissionOption.with { $0.id = "a"; $0.kind = "allow_always" }
        let deny = Bonfire_V1_PermissionOption.with { $0.id = "d"; $0.kind = "deny_once" }
        let cmd = #"{"command":"npm test"}"#
        let cards: [(Interaction, Bool)] = [
            // Offers once: 「允许」 this once.
            (runtimeCard(.with { $0.toolName = "Bash"; $0.input = cmd; $0.scopes = [.once, .session]; $0.options = [once, session, deny] }), true),
            // A hook's card: once by its scopes.
            (permission("npm test"), true),
            // Only wider grants.
            (runtimeCard(.with { $0.toolName = "Bash"; $0.input = cmd; $0.scopes = [.always]; $0.options = [always, deny] }), false),
            (runtimeCard(.with { $0.toolName = "Bash"; $0.input = cmd; $0.scopes = [.session]; $0.options = [session, deny] }), false),
            // Cannot be undone.
            (permission("rm -rf build", destructive: true), false),
            // A runtime card with no options at all.
            (runtimeCard(.with { $0.toolName = "Bash"; $0.input = cmd }), false),
        ]
        for (card, allows) in cards {
            let quick = quickAnswers(card)
            #expect(!quick.contains { $0.resolution.permission.scope == .session || $0.resolution.permission.scope == .always })
            switch cardReply(card) {
            case .allow(let q):
                #expect(allows)
                #expect(q.resolution.permission.allow && q.resolution.permission.scope == .once)
            case .menu:
                Issue.record("a permission got the menu of answers")
            case .open:
                #expect(!allows)
            }
        }
    }

    @Test func aBriefSaysTheCommandNotTheAgentsWords() {
        var card = permission("Check whether style.txt already exists")
        card.permission.input = #"{"command":"ls -la style.txt","description":"Check whether style.txt already exists"}"#
        #expect(cardLine(card) == "要运行 ls -la style.txt")
        #expect(permissionNote(card.permission) == "Check whether style.txt already exists")
        // The same words: no note.
        #expect(permissionNote(permission("npm test").permission) == nil)
    }

    // Whatever the tool is called, the command comes from the input; a
    // command tool whose input names none is not allowed from afar.
    @Test func theCommandFromAnyAgentsInput() {
        func p(_ tool: String, _ input: String, _ summary: String = "Run the tests") -> Bonfire_V1_PermissionRequest {
            .with { $0.toolName = tool; $0.input = input; $0.summary = summary }
        }
        #expect(permissionSubject(p("run_command", #"{"CommandLine":"go test ./...","Cwd":"/home/me/proj"}"#)) == "go test ./...")
        #expect(permissionSubject(p("exec", #"{"cmd":"make build"}"#)) == "make build")
        #expect(permissionSubject(p("Run the tests", #"{"argv":["npm","test"]}"#)) == "npm test")
        #expect(permissionSubject(p("shell", #"{"command":["bash","-lc","ls"]}"#)) == "bash -lc ls")
        // An ACP card titled in words, its input naming no command.
        var titled = p("run_command", #"{"Blocking":true,"WaitMsBeforeAsync":500}"#)
        #expect(!showsWhole(titled))
        titled.options = [.with { $0.kind = "allow_once" }]
        let ask = HAsk(item: item(session("s", .needsYou, attention: .waitingOnYou)), card: runtimeCard(titled))
        guard case .open = ask.answer else { Issue.record("allowed a command it cannot show"); return }
        // Codex's input is the command itself; a file's card is no command.
        #expect(showsWhole(p("commandExecution", "npm test", "npm test")))
        #expect(showsWhole(p("Write", #"{"file_path":"/home/me/proj/a.txt"}"#, "a.txt")))
    }

    @Test func rowsKeepTheirPlaceAndForgetThoseThatLeave() {
        var order = RowOrder()
        order.update(["a", "b"])
        #expect(order.places == ["a": 0, "b": 1])
        // b leaves: forgotten. c comes: after all that came before.
        order.update(["a", "c"])
        #expect(order.places == ["a": 0, "c": 2])
        // b back: a new place, last; never the same number twice.
        order.update(["b", "a", "c"])
        #expect(order.places == ["a": 0, "c": 2, "b": 3])
        #expect(Set(order.places.values).count == order.places.count)
    }

    @MainActor @Test func leavingThePageForgetsWhatWasHeld() {
        let asks = HAsks()
        asks.hold("x", "已回答：空格", line: "缩进用 Tab 还是空格？")
        asks.didSend("k", "已发给 acme Keeper")
        asks.cancelClears()
        #expect(asks.held.isEmpty && asks.sent.isEmpty && asks.holding.isEmpty)
    }

    @Test func keeperTitleUsesTheProjectUnlessTheUserNamedIt() {
        var k = session("k", role: .keeper)
        k.title = "Keeper"
        #expect(sessionTitle(k, project: "acme") == "acme Keeper")
        k.titleByUser = true
        #expect(sessionTitle(k, project: "acme") == "Keeper")
    }

    // All live solo sessions appear in the solo section (up to 5 before folding past 6).
    @Test func allLiveSoloSessionsCountedInSoloSection() {
        let home = HHome([
            item(session("ask", .needsYou, project: "blog", attention: .waitingOnYou)),
            item(session("news", .unread, project: "blog", attention: .new)),
            item(session("busy", .working, project: "blog", attention: .running)),
        ])
        #expect(home.solo.map(\.session.ref.sessionID) == ["ask", "news", "busy"])
        #expect(home.soloCount == 3)
        // Answered and back at work, or done with news: kept in needYou while it says so.
        let kept = HHome([item(session("news", .unread, project: "blog", attention: .new))], keep: [item(session("news")).id])
        #expect(kept.needYou.map(\.session.session.ref.sessionID) == ["news"])
    }

    // The user's call of 2026-11-29: a question asked in words (no card) is
    // answered on its row by one typed line, sent to the session that asked.
    @Test func aQuestionInWordsIsAnsweredOnItsRow() {
        var k = session("k", .unread, role: .keeper, attention: .waitingOnYou)
        k.escalation = .with { $0.text = "greeting.txt 写 hello 还是 hi？" }
        let smith = HAsk(item: item(k), card: nil)
        guard case .reply(let to) = smith.answer else { Issue.record("no reply line for a question in words"); return }
        #expect(to.session.ref.sessionID == "k")
        #expect(smith.line == "greeting.txt 写 hello 还是 hi？")
        // A Worker's, on its Leader's row: not answered there, the session opens.
        var w = session("w", .needsYou, role: .worker, attention: .waitingOnYou, parent: "l")
        w.escalation = .with { $0.text = "要不要加索引？" }
        let leader = HAsk(item: item(session("l", .working, role: .leader, attention: .running)), card: nil, worker: item(w))
        guard case .open = leader.answer else { Issue.record("a reply line for a Worker's question on its Leader's row"); return }
        // A card pending in the session, not here yet: the session, no typing into its menu.
        var busy = k
        busy.pendingInteractions = 1
        guard case .open = HAsk(item: item(busy), card: nil).answer else { Issue.record("a reply line while a card is pending"); return }
        // A question passed up with its card, the card not here yet: the session.
        k.escalation.interactionID = "ix-1"
        guard case .open = HAsk(item: item(k), card: nil).answer else { Issue.record("replied to a card by message"); return }
        // Waiting with nothing said: the session.
        guard case .open = HAsk(item: item(session("s", .needsYou, attention: .waitingOnYou)), card: nil).answer else {
            Issue.record("a reply line with no question"); return
        }
    }

    @Test func aRetriedReplyKeepsItsMessageID() {
        var d = ReplyDraft()
        let first = d.id(for: "hello")
        // Failed, sent again unchanged: the same id, taken once by the hub.
        #expect(d.id(for: "hello") == first)
        // Changed: another message.
        let second = d.id(for: "hi")
        #expect(second != first)
        // Sent: the next words, even the same, are a new message.
        d.sent()
        #expect(d.id(for: "hi") != second)
    }

    // A reply to a question in words stays said on its row until the hub
    // takes the question back, not just two seconds: else the same
    // question and red dot come back with an empty line.
    @MainActor @Test func aReplyIsHeldUntilTheQuestionIsTakenBack() async throws {
        let asks = HAsks()
        asks.saying = .milliseconds(40)
        asks.longest = .seconds(5)
        asks.hold("k", "已回答：spaces", line: "Tabs or spaces?", until: "Tabs or spaces?", now: "Tabs or spaces?")
        try await Task.sleep(for: .milliseconds(150))
        // Said, but the hub is slow: still held.
        asks.question("k", now: "Tabs or spaces?")
        #expect(asks.held["k"] != nil)
        // Taken back: let go.
        asks.question("k", now: nil)
        #expect(asks.held["k"] == nil)

        // Taken back at once: said for its two seconds all the same.
        asks.hold("k", "已回答：tabs", line: "Q", until: "Q", now: "Q")
        asks.question("k", now: nil)
        #expect(asks.held["k"] != nil)
        try await Task.sleep(for: .milliseconds(150))
        #expect(asks.held["k"] == nil)

        // Another question in its place lets go too.
        asks.hold("k", "已回答：hi", line: "Q", until: "Q", now: "Q")
        try await Task.sleep(for: .milliseconds(150))
        asks.question("k", now: "Another question?")
        #expect(asks.held["k"] == nil)
        asks.cancelClears()
    }

    @MainActor @Test func aHeldReplyLetsGoAtTheLatest() async throws {
        let asks = HAsks()
        asks.saying = .milliseconds(20)
        asks.longest = .milliseconds(120)
        asks.hold("k", "已回答：hi", line: "Q", until: "Q", now: "Q")
        try await Task.sleep(for: .milliseconds(60))
        #expect(asks.held["k"] != nil)
        try await Task.sleep(for: .milliseconds(250))
        #expect(asks.held["k"] == nil)
        // A card's answer: just its two seconds.
        asks.hold("c", "已允许这一次：ls", line: "要运行 ls")
        try await Task.sleep(for: .milliseconds(150))
        #expect(asks.held["c"] == nil)
    }

    // A reply's words outlive its row folding away, keep their message id,
    // and start empty for another question.
    @MainActor @Test func aReplyIsKeptPerRowAndQuestion() {
        let asks = HAsks()
        var r = asks.reply("k", question: "Q")
        #expect(r.text.isEmpty)
        r.text = "spa"
        let id = r.draft.id(for: "spa")
        asks.setReply("k", r)
        // The panel folded and came back: the same words, the same id.
        var again = asks.reply("k", question: "Q")
        #expect(again.text == "spa")
        #expect(again.draft.id(for: "spa") == id)
        // Another question: empty.
        #expect(asks.reply("k", question: "Q2").text.isEmpty)
        asks.dropReply("k")
        #expect(asks.reply("k", question: "Q").text.isEmpty)
    }

    // The hub takes the question back and says so before the reply's own
    // answer comes: the row must not then hold 「已回答」 for a minute.
    @MainActor @Test func aReplyTakenBackBeforeItsAnswerCameLetsGo() async throws {
        let asks = HAsks()
        asks.saying = .milliseconds(30)
        asks.longest = .seconds(5)
        // Taken back already: what the row asks is nothing.
        asks.hold("k", "已回答：hi", line: "Q", until: "words:|Q", now: nil)
        #expect(asks.held["k"] != nil)
        try await Task.sleep(for: .milliseconds(150))
        #expect(asks.held["k"] == nil)
        // A card came in its place: let go too.
        asks.hold("k", "已回答：hi", line: "Q", until: "words:|Q", now: "card:ix-2")
        try await Task.sleep(for: .milliseconds(150))
        #expect(asks.held["k"] == nil)
        // Still asked: held on.
        asks.hold("k", "已回答：hi", line: "Q", until: "words:|Q", now: "words:|Q")
        try await Task.sleep(for: .milliseconds(150))
        #expect(asks.held["k"] != nil)
        asks.question("k", now: "card:ix-3")
        #expect(asks.held["k"] == nil)
        asks.cancelClears()
    }

    @Test func whatARowAsksChangesWithItsCard() {
        var k = session("k", .needsYou, role: .keeper, attention: .waitingOnYou)
        k.escalation = .with { $0.text = "Q" }
        let words = HAsk(item: item(k), card: nil).key
        #expect(words == "words:|Q")
        #expect(HAsk(item: item(k), card: permission("ls")).key == "card:i")
        k.escalation.text = "Q2"
        #expect(HAsk(item: item(k), card: nil).key != words)
    }

    @MainActor @Test func wordsTypedWhileAReplyWentStay() {
        let asks = HAsks()
        var r = asks.reply("k", question: "Q")
        r.text = "spaces"
        let id = r.draft.id(for: "spaces")
        asks.setReply("k", r)
        // Sent as typed: gone.
        asks.replySent("k", question: "Q", words: "spaces")
        #expect(asks.reply("k", question: "Q").text.isEmpty)
        // More typed while it went: kept, as a new message.
        r = asks.reply("k", question: "Q")
        r.text = "spaces, 4 wide"
        _ = r.draft.id(for: "spaces")
        asks.setReply("k", r)
        asks.replySent("k", question: "Q", words: "spaces")
        var left = asks.reply("k", question: "Q")
        #expect(left.text == "spaces, 4 wide")
        #expect(left.draft.id(for: "spaces") != id)
    }

    // While a line is typed in, rows keep their places (ids only); the
    // sessions are the live ones: a new red dot shows, an ended one goes.
    @Test func steadyRowsKeepPlacesWithLiveSessions() {
        let a = item(session("a", .needsYou, project: "blog", attention: .waitingOnYou))
        let b = item(session("b", .needsYou, project: "blog", attention: .waitingOnYou))
        let steady = SteadyRows(smiths: [], groups: [], solo: [a, b])
        // a stopped asking and is busy; b ended; c started asking.
        let a2 = item(session("a", .working, project: "blog", attention: .running))
        let c = item(session("c", .needsYou, project: "blog", attention: .waitingOnYou))
        let live = SteadyRows.live([a2, c])
        let rows = SteadyRows.rows([c], kept: steady.solo, live: live)
        #expect(rows.map(\.session.ref.sessionID) == ["a", "c"])
        // The live a: its state now, not as it was.
        #expect(rows.first?.session.state == .working)
        // Not typing: the live rows as they are.
        #expect(SteadyRows.rows([c], kept: nil, live: live).map(\.session.ref.sessionID) == ["c"])

        // Leaders: a kept group first, its kept leader first; a new group after.
        let l1 = item(session("l1", .working, project: "zeta", role: .leader, attention: .running))
        let l2 = item(session("l2", .needsYou, project: "zeta", role: .leader, attention: .waitingOnYou))
        let n1 = item(session("n1", .needsYou, project: "acme-api", role: .leader, attention: .waitingOnYou))
        let s2 = SteadyRows(smiths: [], groups: [LeaderGroup(project: "zeta", leaders: [l1])], solo: [])
        let now = [LeaderGroup(project: "acme-api", leaders: [n1]), LeaderGroup(project: "zeta", leaders: [l2, l1])]
        let g = s2.groups(now, live: SteadyRows.live([l1, l2, n1]))
        #expect(g.map(\.project) == ["zeta", "acme-api"])
        #expect(g[0].leaders.map(\.session.ref.sessionID) == ["l1", "l2"])
    }

    // ui-guidelines 3.5: at accessibility sizes HLeaderRow and HSoloRow move
    // HTime onto its own line below the title, and allow multi-line titles.
    @MainActor @Test func leaderAndSoloRowsStackTimeAtAccessibilitySizes() {
        func measureSize<V: View>(_ view: V, size: DynamicTypeSize) -> CGSize {
            let host = UIHostingController(rootView: view.environment(\.dynamicTypeSize, size))
            host.view.bounds = CGRect(x: 0, y: 0, width: 360, height: 1000)
            host.view.layoutIfNeeded()
            return host.sizeThatFits(in: CGSize(width: 360, height: CGFloat.greatestFiniteMagnitude))
        }
        func measure<V: View>(_ view: V, size: DynamicTypeSize) -> CGFloat { measureSize(view, size: size).height }
        let hubs = Hubs()
        let asks = HAsks()
        let now = nowMs()

        var leaderWorking = session("lw", .working, project: "bonfire", role: .leader, attention: .running)
        leaderWorking.brief = .with { $0.goal = "修登录" }
        leaderWorking.turnStartedAtMs = now - 5 * 60_000
        var leaderAsking = leaderWorking
        leaderAsking.ref.sessionID = "la"
        leaderAsking.state = .needsYou
        leaderAsking.attention = .waitingOnYou
        leaderAsking.escalation = .with { $0.text = "短" }

        let leaderWithTime = HLeaderRow(hubs: hubs, item: item(leaderWorking), team: TeamLine(), card: nil, onOpen: {})
            .environment(asks)
        let leaderWithDot = HLeaderRow(hubs: hubs, item: item(leaderAsking), team: TeamLine(), card: nil, onOpen: {})
            .environment(asks)
        // Inline (.large): time and dot sit on the title line, so heights match closely.
        #expect(abs(measure(leaderWithTime, size: .large) - measure(leaderWithDot, size: .large)) < 10)
        // Stacked (.accessibility5): HTime moves onto its own line below the title.
        #expect(measure(leaderWithTime, size: .accessibility5) > measure(leaderWithDot, size: .accessibility5) + 20)

        // Rich status metrics (todos, diff, workers) must wrap within the row width at AX5.
        var leaderRich = leaderWorking
        leaderRich.todos = [.with { $0.text = "1"; $0.status = .done }, .with { $0.text = "2"; $0.status = .inProgress }]
        leaderRich.linesAdded = 420
        leaderRich.linesRemoved = 95
        leaderRich.activity = "跑 go test ./internal/hub/..."
        var richTeam = TeamLine()
        richTeam.workers = 4
        richTeam.failed = 1
        let leaderRichView = HLeaderRow(hubs: hubs, item: item(leaderRich), team: richTeam, card: nil, onOpen: {})
            .environment(asks)
        #expect(measureSize(leaderRichView, size: .accessibility5).width <= 360)

        var soloShort = session("ss", .idle, project: "bonfire", attention: .quiet)
        soloShort.brief = .with { $0.goal = "修登录" }
        soloShort.updatedAtMs = now - 5 * 60_000
        var soloLong = soloShort
        soloLong.ref.sessionID = "sl"
        soloLong.brief = .with { $0.goal = "重构登录页面的会话同步与错误重试逻辑并补齐全部单元测试" }
        var soloAsking = soloShort
        soloAsking.ref.sessionID = "sa"
        soloAsking.state = .needsYou
        soloAsking.attention = .waitingOnYou
        soloAsking.escalation = .with { $0.text = "短" }

        let soloShortView = HSoloRow(hubs: hubs, item: item(soloShort), card: nil, onOpen: {}).environment(asks)
        let soloLongView = HSoloRow(hubs: hubs, item: item(soloLong), card: nil, onOpen: {}).environment(asks)
        let soloDotView = HSoloRow(hubs: hubs, item: item(soloAsking), card: nil, onOpen: {}).environment(asks)
        // Inline (.large): time sits on the title line; long title stays 1 line.
        #expect(abs(measure(soloShortView, size: .large) - measure(soloDotView, size: .large)) < 10)
        #expect(abs(measure(soloLongView, size: .large) - measure(soloShortView, size: .large)) < 10)
        // Stacked (.accessibility5): HTime moves below the title, and long titles wrap.
        #expect(measure(soloShortView, size: .accessibility5) > measure(soloDotView, size: .accessibility5) + 20)
        #expect(measure(soloLongView, size: .accessibility5) > measure(soloShortView, size: .accessibility5) + 30)
    }

    @Test func needYouSectionListsSmithsLeadersWithRolledUpWorkersAndSolos() {
        var smith = session("k", .needsYou, project: "acme-api", role: .keeper, attention: .waitingOnYou)
        smith.escalation = .with { $0.text = "staging 还是 prod？"; $0.atMs = 100 }
        var leader = session("l", .working, project: "acme-api", role: .leader, attention: .running, parent: "k")
        leader.brief = .with { $0.goal = "修登录超时" }
        leader.updatedAtMs = 200
        var worker = session("w", .needsYou, project: "acme-api", role: .worker, attention: .waitingOnYou, parent: "l")
        worker.brief = .with { $0.goal = "查慢查询" }
        worker.escalation = .with { $0.text = "要运行 psql 吗？"; $0.atMs = 150 }
        var solo = session("s", .needsYou, project: "blog", attention: .waitingOnYou)
        solo.brief = .with { $0.goal = "写周报" }
        solo.escalation = .with { $0.text = "加目录吗？"; $0.atMs = 300 }
        let fk = session(fireKeeperSessionID, .needsYou, project: "", attention: .waitingOnYou)

        let home = HHome([item(fk), item(smith), item(leader), item(worker), item(solo)])
        #expect(home.needYou.map(\.id) == [item(smith).id, item(leader).id, item(solo).id])
        #expect(home.needYou[0].title == "acme-api Keeper")
        #expect(home.needYou[0].whereLabel == "acme-api")
        #expect(home.needYou[0].subtitle == "acme-api · staging 还是 prod？")
        #expect(home.needYou[1].worker?.id == item(worker).id)
        #expect(home.needYou[1].subtitle == "acme-api · 查慢查询（Worker）：要运行 psql 吗？")
        #expect(home.needYou[2].whereLabel == "其他会话")
        #expect(home.needYou[2].subtitle == "其他会话 · 加目录吗？")
    }

    @Test func soloSectionShowsFirstFiveWhenMoreThanSix() {
        let six = (0..<6).map { i in
            item(session("s\(i)", i == 0 ? .needsYou : .idle, project: "blog", attention: i == 0 ? .waitingOnYou : .quiet))
        }
        let h6 = HHome(six)
        #expect(h6.soloCount == 6)
        #expect(h6.shownSolo.count == 6)
        #expect(!h6.hasMoreSolo)

        let seven = six + [item(session("s6", .working, project: "blog", attention: .running))]
        let h7 = HHome(seven)
        #expect(h7.soloCount == 7)
        #expect(h7.shownSolo.count == 5)
        #expect(h7.hasMoreSolo)
    }

    @Test func fireKeeperHeroFleetLineCountsSmithsAndRunningLeaders() {
        let listed = [
            item(session(fireKeeperSessionID)),
            item(session("k1", project: "a", role: .keeper)),
            item(session("k2", project: "b", role: .keeper)),
            item(session("k3", project: "c", role: .keeper)),
            item(session("l1", .working, project: "a", role: .leader, attention: .running, parent: "k1")),
            item(session("l2", .idle, project: "b", role: .leader, attention: .quiet, parent: "k2")),
        ]
        #expect(HHome.fleetLine(listed) == "3 个 Keeper · 2 个 Leader 工作中")
        #expect(HHome.fleetLine([item(session("k1", project: "a", role: .keeper))]) == "1 个 Keeper")
        #expect(HHome.fleetLine([item(session(fireKeeperSessionID))]) == "")
    }

    @Test func statusMarksAndProjectTreeStateFollowIA1() {
        var failedLeader = session("lf", .idle, project: "acme-api", role: .leader, attention: .quiet, parent: "k")
        failedLeader.team = .with { $0.workers = 2; $0.failed = 1 }
        let working = session("lw", .working, project: "acme-api", role: .leader, attention: .running, parent: "k")
        let unseen = session("lu", .unread, project: "acme-api", role: .leader, attention: .new, parent: "k")
        let idle = session("li", .idle, project: "acme-api", role: .leader, attention: .quiet, parent: "k")
        var ended = session("le", .idle, project: "acme-api", role: .leader, attention: .archived, parent: "k")
        ended.doneAtMs = 100

        #expect(hStateMark(for: item(failedLeader)) == .error)
        #expect(hStateMark(for: item(working)) == .working)
        #expect(hStateMark(for: item(unseen)) == .unseen)
        #expect(hStateMark(for: item(idle)) == .idle)
        #expect(hStateMark(for: item(ended)) == .ended)
        #expect(HStateMarkKind.unseen.label == "做完了，还没看")
        #expect(HStateMarkKind.error.label == "出错了")
        #expect(StateTone.unseen.dot == Color.ink)

        let project = Project(name: "acme-api", sessions: [
            item(session("k", .idle, project: "acme-api", role: .keeper)),
            item(failedLeader),
            item(working),
            item(unseen),
            item(ended),
        ])
        #expect(projectTreeState(for: project, children: [:]) == .error)
        let projectIdleWithEnded = Project(name: "done-proj", sessions: [item(ended)])
        #expect(projectTreeState(for: projectIdleWithEnded, children: [:]) == .idle)
    }

    @Test func projectPagePartsSeparateSmithsAndRunningVsFinishedLeaders() {
        var smithEnded = session("k-old", .offline, project: "acme-api", role: .keeper)
        smithEnded.hostStatus = .notRunning
        smithEnded.updatedAtMs = 50
        var lRun = session("l1", .working, project: "acme-api", role: .leader, attention: .running)
        lRun.updatedAtMs = 100
        var lDone = session("l2", .idle, project: "acme-api", role: .leader, attention: .archived)
        lDone.doneAtMs = 90
        let proj = Project(name: "acme-api", sessions: [item(smithEnded), item(lRun), item(lDone)])
        let parts = HProjectParts(project: proj, children: [:])
        #expect(parts.runningSmiths.isEmpty)
        #expect(parts.lastSmith?.id == item(smithEnded).id)
        #expect(parts.runningLeaders.map(\.id) == [item(lRun).id])
        #expect(parts.finishedLeaders.map(\.id) == [item(lDone).id])
        #expect(parts.subtitle == "1 个任务工作中")
    }

    @Test func demoFleetHasListsOverhaulRequirements() {
        let f = DemoFleet.h(now: 1_000_000)
        let listed = f.sessions.values.map { HubSession(hubId: "demo", session: $0, machine: $0.ref.machineID, projectId: $0.projectID, canonicalProjectName: f.projects[$0.projectID]?.name ?? "") }
        let home = HHome(listed)
        #expect(home.needYou.count >= 2)
        #expect(home.needYou.contains { $0.session.role == .keeper })
        #expect(home.needYou.contains { $0.session.role == .leader && $0.worker != nil })
        #expect(home.needYou.contains { $0.session.role == .unspecified })
        #expect(home.soloCount >= 7)
        let bonfireLeaders = listed.filter { $0.project == "bonfire" && $0.role == .leader }
        #expect(bonfireLeaders.filter { !$0.finished && $0.attention != .archived }.count >= 3)
        #expect(bonfireLeaders.filter { $0.finished || $0.attention == .archived }.count >= 2)
    }

    @Test func visibleProjectsPlacesPinnedFirstThenAlphabetical() {
        let canonicalEmpty = Project(
            name: "alpha",
            sessions: [],
            hubId: "h",
            projectId: "p-alpha",
            hubProject: HubProject.with { $0.id = "p-alpha"; $0.name = "alpha" }
        )
        let running = Project(
            name: "beta",
            sessions: [item(session("kb", .idle, project: "beta", role: .keeper))]
        )
        let pinned = Project(
            name: "zeta",
            sessions: [item(session("kz", .idle, project: "zeta", role: .keeper))]
        )
        var doneSolo = session("sd", .offline, project: "gamma", attention: .archived)
        doneSolo.hostStatus = .notRunning
        doneSolo.doneAtMs = 10
        let staleLegacy = Project(name: "gamma", sessions: [item(doneSolo)])

        let visible = HHome.visibleProjects(
            from: [pinned, staleLegacy, running, canonicalEmpty],
            pinned: ["zeta"]
        )
        #expect(visible.map(\.name) == ["zeta", "alpha", "beta"])
    }

    @Test func soloGroupAggregatesStateAskCountAndVoiceOverLabel() {
        let ask1 = item(session("a1", .needsYou, attention: .waitingOnYou))
        let ask2 = item(session("a2", .needsYou, attention: .waitingOnYou))
        var errRaw = session("e1", .idle, attention: .quiet)
        errRaw.team = .with { $0.workers = 1; $0.failed = 1 }
        let err = item(errRaw)
        let working = item(session("w1", .working, attention: .running))
        let unseen = item(session("u1", .unread, attention: .new))
        let idle = item(session("i1", .idle, attention: .quiet))
        var endedRaw = session("d1", .idle, attention: .archived)
        endedRaw.doneAtMs = 50
        let ended = item(endedRaw)
        let staleAsk = HubSession(hubId: "home", session: session("sa", .needsYou, attention: .waitingOnYou), machine: "my-mac", stale: true)

        // Priority: asks > error > working > unseen > idle (ended/stale -> idle).
        let withAsks = HSoloGroup(sessions: [idle, working, err, ask1, ask2])
        #expect(withAsks.count == 5)
        #expect(withAsks.askingCount == 2)
        #expect(withAsks.state == .asks)
        #expect(withAsks.accessibilityLabel == "其他会话，5 个会话，2 项待处理")
        // Collapsed with asks: 「N 等你」 replaces total count, followed by .asks mark.
        #expect(withAsks.trailingText(expanded: false) == ("2", true))
        #expect(withAsks.trailingMark(expanded: false) == .asks)
        // Expanded: total count returns, no mark.
        #expect(withAsks.trailingText(expanded: true) == ("5", false))
        #expect(withAsks.trailingMark(expanded: true) == nil)

        let withError = HSoloGroup(sessions: [idle, unseen, working, err])
        #expect(withError.count == 4)
        #expect(withError.askingCount == 0)
        #expect(withError.state == .error)
        #expect(withError.accessibilityLabel == "其他会话，4 个会话，出错了")
        #expect(withError.trailingText(expanded: false) == ("4", false))
        #expect(withError.trailingMark(expanded: false) == .error)
        #expect(withError.trailingMark(expanded: true) == nil)

        let withWorking = HSoloGroup(sessions: [idle, unseen, working])
        #expect(withWorking.state == .working)
        #expect(withWorking.accessibilityLabel == "其他会话，3 个会话，工作中")
        #expect(withWorking.trailingText(expanded: false) == ("3", false))
        #expect(withWorking.trailingMark(expanded: false) == .working)

        let withUnseen = HSoloGroup(sessions: [idle, unseen])
        #expect(withUnseen.state == .unseen)
        #expect(withUnseen.accessibilityLabel == "其他会话，2 个会话，做完了，还没看")
        #expect(withUnseen.trailingText(expanded: false) == ("2", false))
        #expect(withUnseen.trailingMark(expanded: false) == .unseen)

        let onlyQuiet = HSoloGroup(sessions: [idle, ended, staleAsk])
        #expect(onlyQuiet.count == 3)
        #expect(onlyQuiet.askingCount == 0)
        #expect(onlyQuiet.state == .idle)
        #expect(onlyQuiet.accessibilityLabel == "其他会话，3 个会话")
        #expect(onlyQuiet.trailingText(expanded: false) == ("3", false))
        #expect(onlyQuiet.trailingMark(expanded: false) == nil)
    }

    @Test func soloGroupExpansionIdSelectionMatchingAndPersistence() {
        let groupId = "hub-a|m1|native"
        let soloId = HSoloGroup.expansionId(for: groupId)
        #expect(soloId == "solo:hub-a|m1|native")

        let s1 = item(session("s1", .idle))
        let s2 = item(session("s2", .working, attention: .running))
        let solo = [s1, s2]

        #expect(HSoloGroup.containsSession(solo, hubId: s1.hubId, key: s1.session.ref.key))
        #expect(!HSoloGroup.containsSession(solo, hubId: "other-hub", key: s1.session.ref.key))
        #expect(!HSoloGroup.containsSession(solo, hubId: s1.hubId, key: "missing"))

        #expect(HPadDestination.session(hubId: s2.hubId, key: s2.session.ref.key).matchesSolo(solo))
        #expect(!HPadDestination.ask(hubId: s2.hubId, key: s2.session.ref.key).matchesSolo(solo))
        #expect(!HPadDestination.fireKeeper.matchesSolo(solo))

        let suiteName = "bonfire.solo-group.tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defaults.removePersistentDomain(forName: suiteName)
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let store = MachineGroupExpansion(defaults: defaults)
        // Collapsed by default, independent from the parent machine group's key.
        #expect(store.isExpanded(groupId, defaultExpanded: true) == true)
        #expect(store.isExpanded(soloId, defaultExpanded: false) == false)

        // iPad: when selected destination is a solo session and no override exists, expand by default.
        let selectedDefault = HPadDestination.session(hubId: s1.hubId, key: s1.session.ref.key).matchesSolo(solo)
        #expect(selectedDefault == true)
        #expect(store.isExpanded(soloId, defaultExpanded: selectedDefault) == true)

        // Manual collapse stores an override that wins even while that solo session stays selected.
        store.toggle(soloId, defaultExpanded: selectedDefault)
        #expect(store.isExpanded(soloId, defaultExpanded: selectedDefault) == false)

        let reopened = MachineGroupExpansion(defaults: defaults)
        #expect(reopened.isExpanded(soloId, defaultExpanded: selectedDefault) == false)
        // Parent machine group key was untouched.
        #expect(reopened.isExpanded(groupId, defaultExpanded: true) == true)

        // Indentation matches leading avatar slot + spacing on both platforms (design-system 3.5: 32+12, 28+10).
        #expect(HSoloGroupRow.Style.phoneList.childIndent == 44)
        #expect(HSoloGroupRow.Style.padSidebar.childIndent == 38)
    }
}
