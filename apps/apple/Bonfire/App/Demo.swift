#if DEBUG
import Foundation

/// A made-up fleet for screenshots and previews of the home page of
/// keepers, leaders and briefs (docs/layout.md §11): two keepers, leaders
/// with workers, sessions on their own in every attention. Placeholder
/// names only (CLAUDE.md): my-mac, my-pc, /home/me/….
enum DemoFleet {
    static func make(now: Int64 = nowMs()) -> Fleet {
        let min: Int64 = 60_000
        var f = Fleet()
        f.machines["my-mac"] = .with { $0.machineID = "my-mac"; $0.name = "my-mac"; $0.online = true; $0.os = "darwin" }
        f.machines["my-pc"] = .with { $0.machineID = "my-pc"; $0.name = "my-pc"; $0.online = true; $0.os = "linux" }
        f.envs["my-mac/native"] = .with { $0.machineID = "my-mac"; $0.envID = "native" }
        f.envs["my-pc/native"] = .with { $0.machineID = "my-pc"; $0.envID = "native" }

        func ref(_ id: String, _ machine: String = "my-mac", agent: String = "claude") -> SessionRef {
            .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = "\(agent):\(id)" }
        }
        @discardableResult
        func add(_ id: String, _ state: SessionState, _ attention: Attention, machine: String = "my-mac", project: String,
                 title: String, goal: String = "", now nowText: String = "", role: SessionRole = .unspecified,
                 parent: SessionRef? = nil, agent: String = "claude", model: String = "claude-opus-5-5",
                 emoji: String = "", at: Int64, _ edit: (inout SessionSummary) -> Void = { _ in }) -> SessionRef {
            var s = SessionSummary.with {
                $0.ref = ref(id, machine, agent: agent)
                $0.agent = agent
                $0.model = model
                $0.title = title
                $0.cwd = "/home/me/\(project)"
                $0.workspaceName = project
                $0.state = state
                $0.attention = attention
                $0.role = role
                if let parent { $0.parent = parent }
                $0.hostStatus = state == .offline ? .notRunning : state == .working ? .working : .idle
                $0.emoji = emoji
                $0.updatedAtMs = now - at * min
                $0.lastTurnEndedAtMs = state == .working ? 0 : now - at * min
                $0.turnStartedAtMs = state == .working ? now - at * min : 0
                $0.seenAtMs = now - 130 * min
                $0.brief = .with { $0.goal = goal; $0.now = nowText; $0.source = .digest }
            }
            edit(&s)
            f.sessions[s.ref.key] = s
            return s.ref
        }
        func team(_ workers: UInt32, working: UInt32 = 0, waiting: UInt32 = 0, idle: UInt32 = 0, failed: UInt32 = 0) -> Bonfire_V1_TeamCounts {
            .with { $0.workers = workers; $0.working = working; $0.waiting = waiting; $0.idle = idle; $0.failed = failed }
        }

        // quiz-plugin: a keeper, a leader waiting on you, one working, one done.
        let quizKeeper = add("kq", .idle, .quiet, project: "quiz-plugin", title: "quiz-plugin keeper",
                             now: "#22 有一题要你定，#23 在比对", role: .keeper, at: 4) {
            $0.team = .with { $0.leaders = 2; $0.leadersWorking = 1 }
        }
        let jp = add("l22", .idle, .waitingOnYou, project: "quiz-plugin", title: "Japanese stock question types",
                     goal: "#22 日股题型", now: "解析器写到一半，文档等 Leader 审", role: .leader, parent: quizKeeper,
                     emoji: "🧩", at: 4) {
            $0.team = team(4, working: 1, idle: 2, failed: 1)
            $0.escalation = .with {
                $0.text = "要不要连港股一起支持？"
                $0.interactionID = "i-esc"
                $0.atMs = now - 4 * min
            }
            $0.contextTokens = 76_000; $0.contextWindow = 200_000
        }
        add("l23", .working, .running, project: "quiz-plugin", title: "Dedupe the question bank", goal: "#23 题库去重",
            now: "读完 issue，在比对两种去重办法", role: .leader, parent: quizKeeper, emoji: "🧹", at: 25) {
            $0.team = team(2, working: 2)
        }
        add("l21", .idle, .archived, project: "quiz-plugin", title: "Multiple choice parsing", goal: "#21 选择题解析",
            now: "已合并，发了 0.10.2", role: .leader, parent: quizKeeper, emoji: "✅", at: 300) {
            $0.doneAtMs = now - 300 * min
            $0.brief.outcome = "选择题和填空都能解析了，已发 0.10.2"
        }
        let parser = add("w1", .working, .team, project: "quiz-plugin", title: "parser", goal: "写解析器",
                         now: "parser/jp.go 写到第 3 种题", role: .worker, parent: jp, at: 12)
        _ = parser
        add("w2", .unread, .team, project: "quiz-plugin", title: "tests", goal: "写测试", now: "22 个用例，全过",
            role: .worker, parent: jp, agent: "codex", model: "gpt-5.5-codex", at: 20)
        add("w3", .idle, .team, project: "quiz-plugin", title: "docs", goal: "改文档", now: "README 和题型说明改完",
            role: .worker, parent: jp, at: 30)
        let compat = add("w4", .needsYou, .team, project: "quiz-plugin", title: "compat", goal: "查兼容",
                         now: "CI 镜像缺 tzdata，Leader 让它重跑", role: .worker, parent: jp, agent: "codex",
                         model: "gpt-5.5-codex", at: 10) {
            $0.pendingInteractions = 1
        }

        // bonfire: a keeper with two leaders at work.
        let bfKeeper = add("kb", .working, .running, project: "bonfire", title: "bonfire keeper",
                           now: "团队页的 hub 快好了", role: .keeper, at: 2) {
            $0.team = .with { $0.leaders = 2; $0.leadersWorking = 2 }
        }
        add("lt", .working, .running, project: "bonfire", title: "Team page", goal: "bonfire 团队页",
            now: "协议加了 role 和 parent，在写 hub", role: .leader, parent: bfKeeper, emoji: "🪵", at: 60) {
            $0.team = team(3, working: 2, idle: 1)
        }
        add("lh", .working, .running, project: "bonfire", title: "herdr tab layout", goal: "herdr 页签布局",
            now: "页签顺序做完，在写右边两列的 split", role: .leader, parent: bfKeeper, emoji: "🧱", at: 20) {
            $0.team = team(2, working: 1, idle: 1)
        }

        // gateway: no keeper; a leader waiting on a permission.
        add("lg", .needsYou, .waitingOnYou, machine: "my-pc", project: "gateway", title: "Rotate the certificate",
            goal: "网关换新证书", now: "要运行 systemctl restart gateway", role: .leader, emoji: "🔐", at: 0) {
            $0.team = team(1, idle: 1)
            $0.pendingInteractions = 1
        }

        // On their own.
        add("perm", .needsYou, .waitingOnYou, machine: "my-pc", project: "payments-api", title: "退款对账迁移",
            goal: "退款对账迁移", now: "迁移脚本写好了，要在测试库上跑", agent: "codex", model: "gpt-5.5-codex",
            emoji: "🗄️", at: 6) {
            $0.pendingInteractions = 1
        }
        add("blog", .unread, .new, project: "blog", title: "写 Go 1.27 迭代器的介绍文章，三个例子加一张对比表",
            emoji: "✍️", at: 8) {
            $0.lastText = "初稿写好了：三个例子、一张对比表，放在 posts/go-iter.md，约 2400 字。"
        }
        add("docker", .working, .running, machine: "my-pc", project: "game-client",
            title: "Fix the flaky asset bundle build on CI runners", agent: "codex", model: "gpt-5.5-codex", emoji: "🚨", at: 6)
        add("tests", .working, .running, project: "payments-api", title: "跑性能测试", agent: "pi",
            model: "deepseek-v4-pro", emoji: "⏱️", at: 3)
        add("loop", .idle, .quiet, project: "bonfire", title: "每小时看一眼 CI", emoji: "🔁", at: 20) { $0.waiting = true }
        add("seen1", .idle, .quiet, project: "bonfire", title: "协议文档补 5.6 节", emoji: "📝", at: 30)
        add("seen2", .idle, .quiet, machine: "my-pc", project: "payments-api", title: "对账脚本", at: 55) { $0.muted = true }
        add("seen3", .idle, .archived, project: "blog", title: "Draft the RSS feed", at: 90) { $0.archivedAtMs = now - 60 * min }
        add("old", .offline, .archived, project: "bonfire", title: "旧的头像实验", at: 300)

        f.interactions["i-esc"] = .with {
            $0.id = "i-esc"
            $0.state = .pending
            $0.createdAtMs = now - 14 * min
            $0.session = compat
            $0.question = .with {
                $0.questions = [.with {
                    $0.question = "要不要连港股一起支持？"
                    $0.options = ["只做日股，港股另开一件", "日股、港股一起做", "交给 Leader 定"].map { l in .with { $0.label = l } }
                }]
            }
        }
        f.interactions["i-cert"] = .with {
            $0.id = "i-cert"
            $0.state = .pending
            $0.createdAtMs = now - 1 * min
            $0.session = ref("lg", "my-pc")
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = "sudo systemctl restart gateway"
                $0.scopes = [.session]
            }
        }
        f.interactions["i-perm"] = .with {
            $0.id = "i-perm"
            $0.state = .pending
            $0.createdAtMs = now - 6 * min
            $0.session = ref("perm", "my-pc", agent: "codex")
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = "make migrate DB=test"
                $0.scopes = [.session]
            }
        }
        // A worker's card its leader is to answer: off the home page.
        f.interactions["i-team"] = .with {
            $0.id = "i-team"
            $0.state = .pending
            $0.createdAtMs = now - 3 * min
            $0.session = ref("w1")
            $0.handledBy = jp
            $0.permission = .with { $0.toolName = "Bash"; $0.summary = "go test ./parser/..." }
        }
        return f
    }

    /// The fleet as a hub before briefs and teams would send it: no roles,
    /// briefs, attention, digests or handed-over cards.
    static func old(now: Int64 = nowMs()) -> Fleet {
        var f = make(now: now)
        for (k, var s) in f.sessions {
            s.role = .unspecified; s.attention = .unspecified; s.clearParent(); s.clearTeam(); s.clearBrief()
            s.clearEscalation(); s.archivedAtMs = 0; s.doneAtMs = 0; s.muted = false
            if s.lastText.isEmpty { s.lastText = s.title }
            f.sessions[k] = s
        }
        f.interactions["i-team"]?.clearHandledBy()
        return f
    }

    /// A session's turns for the session page: the leader's day, folded.
    static func turns(_ key: String, now: Int64 = nowMs()) -> [Turn] {
        let min: Int64 = 60_000
        func turn(_ n: Int, _ prompt: String, _ answer: String, digest: String, at: Int64, running: Bool = false) -> Turn {
            .with {
                $0.turnID = "t\(n)"
                $0.seqFrom = UInt64(n * 10)
                $0.seqTo = UInt64(n * 10 + 9)
                $0.prompt = prompt
                $0.answer = answer
                $0.digest = digest
                $0.state = running ? .running : .done
                $0.startedAtMs = now - at * min
                $0.endedAtMs = running ? 0 : now - at * min + 3 * min
            }
        }
        guard key.hasSuffix("claude:l22") || key.hasSuffix("codex:perm") || key.hasSuffix("claude:blog") else { return [] }
        return [
            turn(1, "做 #22，格式照港股题", "定了计划：拆成 4 件，开了 4 个 Worker。", digest: "Keeper：做 #22 → 拆成 4 件，开了 4 个 Worker", at: 180),
            turn(2, "Worker「写测试」做完", "看过测试，22 个都过。", digest: "Worker「写测试」做完 → 看过测试，22 个都过", at: 110),
            turn(3, "Worker「查兼容」问港股", "拿不准，转给你了。", digest: "Worker「查兼容」问港股 → 拿不准，转给你", at: 60),
            turn(4, "Worker「改文档」做完了，等你审",
                 "文档改了 README 和题型说明，我在对照解析器的字段核对。「查兼容」出错是 CI 镜像缺 tzdata，已经让它换镜像重跑。",
                 digest: "", at: 4),
        ]
    }
}
#endif
