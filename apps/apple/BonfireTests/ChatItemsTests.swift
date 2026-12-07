import Foundation
import Testing
@testable import Bonfire

struct ChatItemsTests {
    private let min: Int64 = 60_000
    private var utc: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC")!
        return c
    }
    /// 2026-11-27 12:00 UTC.
    private let noon: Int64 = 1_795_780_800_000

    private func turn(_ id: String, _ prompt: String, _ words: [String], at: Int64, running: Bool = false,
                      tools: [(ToolKind, UInt32)] = [], notices: [(String, String)] = []) -> Turn {
        .with {
            $0.turnID = id
            $0.prompt = prompt
            $0.startedAtMs = at
            $0.state = running ? .running : .done
            $0.steps = (tools.isEmpty ? [] : [Step.with { s in
                s.kind = .tools
                s.tools = tools.map { t in .with { $0.kind = t.0; $0.count = t.1 } }
            }]) + words.map { w in .with { $0.kind = .text; $0.text = w } }
                + notices.map { n in .with { $0.kind = .notice; $0.label = n.0; $0.text = n.1 } }
                + [.with { $0.kind = .thinking; $0.text = "hidden" }]
        }
    }

    @Test func bubblesRunTogetherAndThinkingIsHidden() {
        let items = ChatItems.build([turn("t1", "记一下", ["记下了。", "要交给谁？"], at: noon, tools: [(.edit, 1)])],
                                    now: noon, calendar: utc)
        #expect(items.map(\.id) == ["sep-t1", "t1-me", "t1-k1", "t1-k2", "t1-process"])
        guard case .bubble(let a) = items[2], case .bubble(let b) = items[3] else { Issue.record("not bubbles"); return }
        #expect(a.first && !a.last && !b.first && b.last)
        guard case .separator(_, let day) = items[0], case .process(_, let fold, _) = items[4] else {
            Issue.record("no day or process")
            return
        }
        #expect(day == "今天")
        #expect(fold.summary.line == "已处理 · 修改 1 个文件")
        #expect(!fold.opensByDefault)
    }

    @Test func dayAndTimeLines() {
        let items = ChatItems.build([
            turn("a", "昨天的话", [], at: noon - 24 * 60 * min),
            turn("b", "今天", [], at: noon),
            turn("c", "过了 10 分钟", [], at: noon + 10 * min),
            turn("d", "过了 20 分钟", [], at: noon + 30 * min),
        ], now: noon, calendar: utc)
        let lines = items.compactMap { if case .separator(_, let t) = $0 { t } else { nil } }
        #expect(lines == ["昨天", "今天", "12:30"])
        #expect(ChatItems.dayLabel(Date(timeIntervalSince1970: Double(noon - 3 * 24 * 60 * min) / 1000),
                                   now: Date(timeIntervalSince1970: Double(noon) / 1000), calendar: utc) == "11/24 周二")
    }

    @Test func processFoldUsesTurnProcessAndKeepsErrorNoticeOutside() {
        let items = ChatItems.build([
            turn("t", "看看", ["好"], at: noon, tools: [(.read, 3), (.search, 2), (.edit, 1)], notices: [("tool_error", "读账本超时")])
        ], now: noon, calendar: utc)
        guard let processItem = items.first(where: { if case .process = $0 { true } else { false } }),
              case .process(_, let fold, _) = processItem else {
            Issue.record("missing process fold")
            return
        }
        #expect(fold.summary.line == "已处理 · 查看 3 个文件 · 搜索 2 次 · 修改 1 个文件")
        guard case .notice(_, let label, let text, let tone)? = items.last else {
            Issue.record("missing pinned error notice")
            return
        }
        #expect(label == "tool_error")
        #expect(text == "读账本超时")
        #expect(tone == .error)
    }

    @Test func aHandoffIsACardAndSentOnesSaySo() {
        let h = ChatHandoff(id: "", project: "acme-api", machine: "my-mac", text: "把红点放大")
        let t = turn("t", "交给 acme-api Keeper", ["写好了："], at: noon, notices: [(ChatHandoff.label, h.encoded())])
        let draft = ChatItems.build([t], now: noon, calendar: utc)
        guard case .handoff(let d)? = draft.last else { Issue.record("no card"); return }
        #expect(d.sentAt == 0 && d.project == "acme-api" && d.id == "t-h1")
        let sent = ChatItems.build([t], sent: [d.id: noon + min], now: noon, calendar: utc)
        guard case .handoff(let s)? = sent.last else { Issue.record("no card"); return }
        #expect(s.sentAt == noon + min)
        // Put away: gone.
        #expect(!ChatItems.build([t], sent: [d.id: -1], now: noon, calendar: utc).contains { if case .handoff = $0 { true } else { false } })
    }

    @Test func aHandoffDraftedForASmithGoesToThatSmithsMachine() {
        func smith(_ id: String, machine: String) -> SessionSummary {
            .with {
                $0.ref = .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = id }
                $0.role = .keeper
                $0.hostStatus = .idle
                $0.workspaceName = "acme-api"
            }
        }
        var fleet = Fleet()
        // Two computers of one Firelink both called "my-mac", each with an acme-api Smith.
        fleet.machines = ["m1": .with { $0.machineID = "m1"; $0.name = "my-mac" }, "m2": .with { $0.machineID = "m2"; $0.name = "my-mac" }]
        for s in [smith("k1", machine: "m1"), smith("k2", machine: "m2")] { fleet.sessions[s.ref.key] = s }
        var h = ChatHandoff(id: "draft-1", project: "acme-api", machine: "my-mac", text: "加索引")
        h.machineId = "m2"
        #expect(h.smithKey(in: fleet) == "m2/native/k2")
        // One the Fire Keeper wrote has only the name: the first by key there.
        h.machineId = nil
        #expect(h.smithKey(in: fleet) == "m1/native/k1")
        // Drafted for a Smith on a computer that has none now: one is to start there, never the other computer's.
        h.machineId = "m3"
        #expect(h.smithKey(in: fleet) == nil)
        // A hub's record without the new fields still decodes.
        let old = #"{"id":"x","project":"acme-api","machine":"my-mac","text":"t","sentAt":0}"#
        let decoded = try? JSONDecoder().decode(ChatHandoff.self, from: Data(old.utf8))
        #expect(decoded?.hubId == nil && decoded?.machineId == nil && decoded?.project == "acme-api")
    }

    @Test func aHandoffForAFirelinkThatIsGoneIsNotSentElsewhere() {
        var h = ChatHandoff(id: "draft-2", project: "acme-api", machine: "my-mac", text: "加索引")
        // The Fire Keeper's own: its Firelink.
        #expect(h.hubId(among: ["home"], fireKeeper: "home") == "home")
        h.hubId = "work"
        #expect(h.hubId(among: ["home", "work"], fireKeeper: "home") == "work")
        // Removed from this device: nowhere, not the Fire Keeper's.
        #expect(h.hubId(among: ["home"], fireKeeper: "home") == nil)
    }

    @Test func aRunningTurnIsOneStreamingBubble() {
        var t = turn("t", "问", ["已经写了"], at: noon, running: true, tools: [(.read, 1)])
        t.activity = ""
        let items = ChatItems.build([t], live: "还在写", now: noon, calendar: utc)
        #expect(items.count == 3)
        guard case .streaming(_, let doing, let text)? = items.last else { Issue.record("not streaming"); return }
        #expect(doing == "正在写")
        #expect(text == "已经写了\n\n还在写")
        // Nothing yet: what it does.
        let quiet = ChatItems.build([turn("q", "问", [], at: noon, running: true)], now: noon, calendar: utc)
        guard case .streaming(_, let d, _)? = quiet.last else { Issue.record("not streaming"); return }
        #expect(d == "在想")
        // Waiting on the user: no spinner, keep words already written (ui-guidelines 9.7).
        let waitingWithText = ChatItems.build([t], live: "还在写", waiting: true, now: noon, calendar: utc)
        #expect(!waitingWithText.contains { if case .streaming = $0 { true } else { false } })
        guard case .bubble(let partial)? = waitingWithText.last else { Issue.record("missing partial bubble"); return }
        #expect(partial.text == "已经写了\n\n还在写")
        let waitingEmpty = ChatItems.build([turn("q", "问", [], at: noon, running: true)], waiting: true, now: noon, calendar: utc)
        #expect(!waitingEmpty.contains { if case .streaming = $0 { true } else { false } })
    }

    @Test func anInterruptedTurnEmitsInterruptedLine() {
        var t = turn("i", "问", ["写了一半"], at: noon)
        t.state = .interrupted
        t.endedAtMs = noon + 5 * min
        let items = ChatItems.build([t], now: noon, calendar: utc)
        guard case .interrupted(_, let at)? = items.last else { Issue.record("missing interrupted item"); return }
        #expect(at == noon + 5 * min)
        #expect(interruptedLine(at: at, calendar: utc) == "已中断 · 12:05")
    }

    @Test func aDestructivePermissionNeverAllowsAlways() {
        let p = Bonfire_V1_PermissionRequest.with {
            $0.toolName = "Bash"; $0.summary = "rm -rf old"
            $0.grants = [.with { $0.scope = .session }, .with { $0.scope = .always }]
            $0.options = [.with { $0.destructive = true }]
        }
        let ix = Interaction.with { $0.id = "i"; $0.permission = p }
        #expect(!quickAnswers(ix).contains { $0.resolution.permission.scope == .always })
    }

    /// The daemon's own verdict counts as much as an option's: no allow in one tap.
    @Test func aRequestMarkedDestructiveHasNoQuickAllow() {
        let p = Bonfire_V1_PermissionRequest.with {
            $0.toolName = "Bash"; $0.summary = "rm -rf build"
            $0.destructive = true; $0.destructiveReason = "会递归或强制删除文件"
        }
        #expect(isDestructive(p))
        #expect(destructiveLine(p) == "这一步改不回来：会递归或强制删除文件")
        #expect(destructiveConfirm(p) == "会递归或强制删除文件，做了就改不回来")
        #expect(destructiveConfirm(.with { $0.summary = "rm x" }) == "「rm x」做了就改不回来")
        let ix = Interaction.with { $0.id = "i"; $0.permission = p }
        #expect(!quickAnswers(ix).contains { $0.resolution.permission.allow })
        #expect(!isDestructive(.with { $0.toolName = "Bash"; $0.summary = "ls" }))
    }

    @Test func permissionScopeButtonLabelsMatchUiGuidelines() {
        #expect(grantLabel(.once) == "允许这一次")
        #expect(grantLabel(.session) == "这个会话里都允许")
        #expect(grantLabel(.always) == "以后都允许")
    }
}
