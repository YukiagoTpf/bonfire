#if DEBUG
import Foundation

// Layout H's made-up fleet (BONFIRE_LAYOUT=h with BONFIRE_DEMO=1): the
// demo's, with a third Smith, six Leaders at work with what they are on
// (to-dos, lines changed, Workers), the Fire Keeper's conversation, and
// three things to answer on rows: a permission, a question with one
// answer to pick, and a permission that cannot be undone. Placeholder
// names only (CLAUDE.md).

extension DemoFleet {
    static func h(now: Int64 = nowMs()) -> Fleet {
        let min: Int64 = 60_000
        var f = make(now: now)
        func ref(_ id: String, _ machine: String = "my-mac") -> SessionRef {
            .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = "claude:\(id)" }
        }
        func todos(_ done: Int, of total: Int) -> [Bonfire_V1_TodoItem] {
            (0..<total).map { i in
                .with {
                    $0.text = "第 \(i + 1) 步"
                    $0.status = i < done ? .done : i == done ? .inProgress : .pending
                }
            }
        }
        func status(_ id: String, _ machine: String = "my-mac", todo: (Int, Int)?, added: UInt32, removed: UInt32,
                    activity: String = "", recent: [String] = []) {
            let key = ref(id, machine).key
            guard var s = f.sessions[key] else { return }
            if let todo { s.todos = todos(todo.0, of: todo.1) }
            s.linesAdded = added
            s.linesRemoved = removed
            s.editedFiles = added + removed > 0 ? max(1, (added + removed) / 60) : 0
            s.activity = activity
            s.recent = recent
            f.sessions[key] = s
        }

        // The six Leaders at work, with their status lines.
        status("l22", todo: (2, 4), added: 312, removed: 40, recent: ["Edit parser/jp.go"])
        status("l23", todo: (1, 3), added: 58, removed: 12, activity: "在比对两种去重办法", recent: ["Read bank/dedupe.go"])
        status("lt", todo: (3, 6), added: 420, removed: 95, activity: "跑 go test ./internal/hub/...")
        status("lh", todo: (4, 5), added: 130, removed: 22, activity: "写右边两列的 split")

        // gateway gets a Smith of its own, on my-pc; its two Leaders under it.
        let gk = ref("kg", "my-pc")
        f.sessions[gk.key] = .with {
            $0.ref = gk
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "gateway keeper"
            $0.cwd = "/home/me/gateway"
            $0.workspaceName = "gateway"
            $0.state = .idle
            $0.attention = .quiet
            $0.role = .keeper
            $0.hostStatus = .idle
            $0.updatedAtMs = now - 9 * min
            $0.lastTurnEndedAtMs = now - 9 * min
            $0.brief = .with { $0.now = "换证书和清旧证书都在等你"; $0.source = .digest }
            $0.team = .with { $0.leaders = 2 }
            $0.permissionMode = "bypassPermissions"
        }
        let lg = ref("lg", "my-pc")
        f.sessions[lg.key]?.parent = gk
        status("lg", "my-pc", todo: (2, 3), added: 18, removed: 6, recent: ["Bash openssl x509 -noout -dates"])
        let ld = ref("ld", "my-pc")
        f.sessions[ld.key] = .with {
            $0.ref = ld
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Remove the old certificates"
            $0.cwd = "/home/me/gateway"
            $0.workspaceName = "gateway"
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.role = .leader
            $0.parent = gk
            $0.hostStatus = .idle
            $0.emoji = "🧹"
            $0.updatedAtMs = now - 2 * min
            $0.seenAtMs = now - 30 * min
            $0.pendingInteractions = 1
            $0.brief = .with { $0.goal = "清理旧证书"; $0.now = "要删掉 certs.old 整个目录"; $0.source = .digest }
            $0.team = .with { $0.workers = 1; $0.idle = 1 }
            $0.todos = todos(1, of: 2)
        }
        // A command that cannot be undone: never allowed from a row.
        f.interactions["i-rm"] = .with {
            $0.id = "i-rm"
            $0.state = .pending
            $0.createdAtMs = now - 2 * min
            $0.session = ld
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = "rm -rf /var/lib/gateway/certs.old"
                $0.reason = "旧证书目录占了 2 GB，新证书已经换上"
                $0.scopes = [.session]
                $0.options = [
                    .with { $0.id = "allow"; $0.label = "Yes"; $0.kind = "allow_once"; $0.destructive = true },
                    .with { $0.id = "deny"; $0.label = "No"; $0.kind = "deny_once" },
                ]
            }
        }
        // The question passed up to #22's Leader: its recommended answer first.
        if var q = f.interactions["i-esc"]?.question.questions.first, !q.options.isEmpty {
            q.options[0].label += " (Recommended)"
            f.interactions["i-esc"]?.question.questions = [q]
        }
        // The certificate's restart: a plain permission, allowed from its row.
        f.interactions["i-cert"]?.permission.reason = "新证书放好了，重启后生效"

        // The Fire Keeper: the user's own agent, in no project.
        let fk = ref(String(fireKeeperSessionID.dropFirst("claude:".count)))
        f.sessions[fk.key] = .with {
            $0.ref = fk
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Fire Keeper"
            $0.cwd = "/home/me"
            $0.state = .idle
            $0.attention = .quiet
            $0.hostStatus = .idle
            $0.updatedAtMs = now - 12 * min
            $0.lastTurnEndedAtMs = now - 12 * min
            $0.seenAtMs = now - 12 * min
            $0.contextTokens = 41_000
            $0.contextWindow = 200_000
        }
        return f
    }

    /// The Fire Keeper's conversation as a chat shows it (docs/layout.md 12.4):
    /// a note kept yesterday; today a long answer with code and a table, a
    /// handoff to send, one sent, and a look round with a tool that failed.
    static func fireKeeperTurns(now: Int64 = nowMs()) -> [Turn] {
        let min: Int64 = 60_000
        func turn(_ n: Int, _ prompt: String, _ words: [String], at: Int64, tools: [(ToolKind, UInt32)] = [],
                  notices: [(String, String)] = []) -> Turn {
            let from = UInt64(n * 100)
            var steps: [Step] = []
            if !tools.isEmpty {
                steps.append(.with {
                    $0.kind = .tools; $0.seqFrom = from + 1; $0.seqTo = from + 9
                    $0.count = tools.reduce(0) { $0 + $1.1 }
                    $0.tools = tools.map { t in .with { $0.kind = t.0; $0.count = t.1 } }
                })
            }
            for (i, w) in words.enumerated() {
                let seq = from + 10 + UInt64(i)
                steps.append(.with { $0.kind = .text; $0.text = w; $0.seqFrom = seq; $0.seqTo = seq; $0.startedAtMs = now - at * min + 20_000 })
            }
            for (i, n) in notices.enumerated() {
                let seq = from + 50 + UInt64(i)
                steps.append(.with { $0.kind = .notice; $0.label = n.0; $0.text = n.1; $0.seqFrom = seq; $0.seqTo = seq })
            }
            return .with {
                $0.turnID = "fk\(n)"
                $0.seqFrom = from
                $0.seqTo = from + 99
                $0.prompt = prompt
                $0.answer = words.last ?? ""
                $0.steps = steps
                $0.state = .done
                $0.startedAtMs = now - at * min
                $0.endedAtMs = now - at * min + min
            }
        }
        let draft = ChatHandoff(id: "", project: "bonfire", machine: "my-mac",
                                text: "首页的红点太小，手机上看不清。把 Smith、Leader 行上的红点从 9 点放大到 11 点，深色模式下也要看得清；改完截一张浅色、一张深色的图给我。")
        let sent = ChatHandoff(id: "", project: "quiz-plugin", machine: "my-mac",
                               text: "港股题型排进 backlog，等 #22 日股题型合并以后再开。", sentAt: now - 49 * min)
        let go = """
        Go 1.27 里，迭代器就是一个函数：它接一个 `yield`，每给出一个值就调用一次，`yield` 返回 `false` 时停下。

        ### 一个最小的例子

        ```go
        func Countdown(n int) iter.Seq[int] {
            return func(yield func(int) bool) {
                for i := n; i > 0; i-- {
                    if !yield(i) { return } // the loop broke early: stop here
                }
            }
        }

        for i := range Countdown(3) { fmt.Println(i) }
        ```

        ### 三种写法比一比

        | 写法 | 什么时候用 | 能提前停 |
        | --- | --- | --- |
        | `iter.Seq[V]` | 只给值 | 能 |
        | `iter.Seq2[K, V]` | 给键和值，像 map | 能 |
        | 返回切片 | 数据本来就小 | 不用停 |

        要我把这段记进 blog 的「Go 1.27 迭代器」那篇草稿吗？
        """
        return [
            turn(1, "记一下：首页红点太小，手机上看不清", ["记下了，放在 bonfire 的想法里。", "要不要顺便交给 bonfire Smith？"],
                 at: 26 * 60, tools: [(.edit, 1)]),
            turn(2, "Go 1.27 的迭代器怎么写？给个例子", [go], at: 3 * 60, tools: [(.web, 2), (.read, 3)]),
            turn(3, "交给 bonfire Smith 吧", ["好，写好了，你看一眼再发："], at: 80,
                 notices: [(ChatHandoff.label, draft.encoded())]),
            turn(4, "quiz-plugin 那边把港股题也排进 backlog", ["交给 quiz-plugin Smith 了，等 #22 合并以后它再开。"], at: 50,
                 tools: [(.read, 1)], notices: [(ChatHandoff.label, sent.encoded())]),
            turn(5, "今天各处怎么样？",
                 ["三个 Smith 都在：\n\n- **quiz-plugin**：#22 日股题型在问港股，#23 题库去重在比对办法\n- **bonfire**：团队页和页签布局都在写\n- **gateway**：换证书要你允许 `systemctl restart`；清旧证书那一步改不回来，我没替你批\n\nAgents 页上有红点的就是要你回答的。"],
                 at: 12, tools: [(.read, 4), (.search, 2), (.edit, 1)],
                 notices: [("tool_error", "读 gateway 的账本超时，用的是 20 分钟前的缓存")]),
        ]
    }

    /// What the Fire Keeper suggests saying next (two at most).
    static let fireKeeperSuggestions = ["交给 gateway Smith", "今天还有什么要我定的？"]

    /// The Fire Keeper's demo reply to a line: what it does first, its
    /// words, and what comes after them (its tools, a handoff to send).
    static func fireKeeperReply(_ text: String) -> (doing: String, kind: ToolKind, words: String, after: [Step]) {
        let projects = ["bonfire", "gateway", "quiz-plugin"]
        if text.contains("交给"), let p = projects.first(where: { text.contains($0) }) ?? projects.first {
            let h = ChatHandoff(id: "", project: p, machine: p == "gateway" ? "my-pc" : "my-mac",
                                text: "用户说：「\(text)」。之前在对话里提过的相关想法一起带上了，按你那边的安排来。")
            return ("看 \(p) 的账本", .read, "好，写好了，你看一眼再发：",
                    [.with { $0.kind = .tools; $0.tools = [.with { $0.kind = .read; $0.count = 2 }] },
                     .with { $0.kind = .notice; $0.label = ChatHandoff.label; $0.text = h.encoded() }])
        }
        return ("翻之前的笔记", .search, "记下了：「\(text)」。\n\n要交给哪个 Smith，跟我说一声，我把前后的想法一起写给它。",
                [.with { $0.kind = .tools; $0.tools = [.with { $0.kind = .search; $0.count = 1 }, .with { $0.kind = .edit; $0.count = 1 }] }])
    }
}

extension Fleet {
    /// The demo hub's answer to a card: the card resolved, and whoever
    /// asked for it back at work.
    mutating func resolveDemo(_ id: String, _ r: Bonfire_V1_Resolution) {
        guard var ix = interactions[id], ix.state == .pending else { return }
        ix.state = .resolved
        ix.resolution = r
        interactions[id] = ix
        let now = nowMs()
        for (key, var s) in sessions {
            let asked = s.ref.key == ix.session.key || s.escalation.interactionID == id
            guard asked else { continue }
            if s.escalation.interactionID == id { s.clearEscalation() }
            s.pendingInteractions = s.pendingInteractions > 0 ? s.pendingInteractions - 1 : 0
            s.brief.ask = ""
            if s.pendingInteractions == 0 && !s.hasEscalation {
                s.state = .working
                s.hostStatus = .working
                s.attention = s.role == .worker && !s.takenOver ? .team : .running
                s.turnStartedAtMs = now
            }
            s.updatedAtMs = now
            sessions[key] = s
        }
        rev += 1
    }
}
#endif
