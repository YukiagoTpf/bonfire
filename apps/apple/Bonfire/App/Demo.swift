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
        // Spec R2: client-started sessions target the headless runtime env.
        for machine in ["my-mac", "my-pc"] {
            f.envs["\(machine)/runtime"] = .with {
                $0.machineID = machine
                $0.envID = "runtime"
                $0.name = "Runtime"
                $0.hostKind = "runtime"
                $0.status = .online
                $0.caps = ["ledger", "fire_keeper_swap", "headless_move", "start", "send", "interrupt", "end",
                           "options", "files", "folders", "commands"]
            }
        }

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
            // A team's sessions start without permission prompts (docs/architecture.md §5.8).
            $0.permissionMode = "bypassPermissions"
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
            // Queued while it works: a leader's report (the team's) and the user's.
            $0.queued = ["Leader「herdr 页签布局」：split 做完了，等你看", "做完记得把 layout.md 也改了"]
            $0.teamQueued = [0]
            $0.permissionMode = "bypassPermissions"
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
        // The session page's events and conversations (docs/layout.md §11.3).
        let csv = add("csv", .needsYou, .waitingOnYou, project: "tidepool", title: "导出页 CSV 优化",
                      goal: "导出 CSV 提速并加分页", now: "rc1 已打好，CI 通过", emoji: "🧾", at: 3) {
            $0.pendingInteractions = 1
            $0.seenAtMs = now - 100 * min
            $0.brief.ask = "推到 main 吗？"
        }
        add("docker", .working, .running, machine: "my-pc", project: "game-client",
            title: "Fix the flaky asset bundle build on CI runners", agent: "codex", model: "gpt-5.5-codex", emoji: "🚨", at: 6) {
            $0.queued = ["顺便把缓存目录也清一下", "跑完把日志发我"]
            $0.activityKind = .other
            $0.activity = "# 创建 a.txt"
            $0.activitySinceMs = now - 15_000
        }
        add("tests", .working, .running, project: "payments-api", title: "跑性能测试", agent: "pi",
            model: "deepseek-v4-pro", emoji: "⏱️", at: 3) {
            $0.queued = ["做完把耗时对比发我"]
        }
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
        f.interactions["i-csv"] = .with {
            $0.id = "i-csv"
            $0.state = .pending
            $0.createdAtMs = now - 1 * min
            $0.session = csv
            $0.question = .with {
                $0.questions = [.with {
                    $0.question = "推到 main 吗？"
                    $0.options = ["推到 main", "先不推"].map { l in .with { $0.label = l } }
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
                // As a real hook's card says it (once, or the session).
                $0.scopes = [.once, .session]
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
                // As a real hook's card says it (once, or the session).
                $0.scopes = [.once, .session]
            }
        }
        // What bonfire doctor found: my-pc's Codex lacks its hooks.
        f.envs["my-mac/native"]?.setup = setup(now: now)
        f.envs["my-pc/native"]?.setup = setup(now: now, codexHooks: false)
        board(&f, now: now)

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

    /// A checklist as bonfire doctor reports it (docs/protocol.md §5.8).
    static func setup(now: Int64, codexHooks: Bool = true, codex: Bool = true) -> Bonfire_V1_SetupCheck {
        .with {
            $0.herdrVersion = "0.9.5"
            $0.herdrOk = true
            $0.agents = [
                .with { $0.name = "claude"; $0.found = true; $0.version = "2.1.308"; $0.hooksOk = true },
                .with { $0.name = "codex"; $0.found = codex; $0.version = codex ? "0.166.0" : ""; $0.hooksOk = codex && codexHooks },
                .with { $0.name = "pi"; $0.found = false },
            ]
            if codex && !codexHooks { $0.notes = ["codex: herdr hooks outdated; fix: herdr integration install codex"] }
            $0.checkedAtMs = now - 20 * 60_000
        }
    }

    /// A plugin platform's board (docs/protocol.md §11.11): four columns,
    /// about a hundred cards in five groups, three waiting on you.
    static func board(_ f: inout Fleet, now: Int64) {
        let env = "plugin:plaza"
        f.envs["my-mac/\(env)"] = .with {
            $0.machineID = "my-mac"
            $0.envID = env
            $0.name = "plaza"
            $0.hostKind = "plaza"
            $0.status = .online
            $0.caps = ["send", "board"]
            $0.board = .with {
                $0.columns = [
                    .with { $0.id = "todo"; $0.name = "待处理"; $0.droppable = true },
                    .with { $0.id = "doing"; $0.name = "进行中" },
                    .with { $0.id = "review"; $0.name = "待审"; $0.droppable = true },
                    .with { $0.id = "done"; $0.name = "完成"; $0.terminal = true; $0.droppable = true; $0.confirm = true },
                ]
            }
        }
        let groups = ["基础设施", "支付", "搜索", "增长", "客服"]
        let verbs = ["优化", "修复", "补测试：", "重构", "评估", "上线", "排查", "整理"]
        let things = ["慢查询告警", "退款回调超时", "依赖升级", "推送限频", "优惠券叠加规则", "埋点缺失", "导出 CSV 乱码",
                      "搜索联想词", "对账任务提速", "风控阈值", "订单超时关单", "支付渠道切换", "客服话术库"]
        // 12 to do, 30 under way, 2 to review, the rest done.
        let columns = Array(repeating: "todo", count: 12) + Array(repeating: "doing", count: 30)
            + ["review", "review"] + Array(repeating: "done", count: 60)
        for (i, col) in columns.enumerated() {
            let goal = verbs[i % verbs.count] + things[(i * 5) % things.count]
            let waits = col == "review" || i == 13
            let s = SessionSummary.with {
                $0.ref = .with { $0.machineID = "my-mac"; $0.envID = env; $0.sessionID = "plaza:\(1000 + i)" }
                $0.agent = "claude"
                $0.title = "PLAZA-\(1000 + i)"
                $0.workspaceName = "plaza"
                $0.group = groups[(i * 3) % groups.count]
                $0.boardColumn = col
                $0.state = waits ? .needsYou : col == "doing" ? .working : .idle
                $0.attention = waits ? .waitingOnYou : col == "doing" ? .running : .quiet
                $0.hostStatus = col == "doing" ? .working : .idle
                $0.updatedAtMs = now - Int64((i * 37) % 600 + 3) * 60_000
                $0.turnStartedAtMs = col == "doing" ? $0.updatedAtMs : 0
                $0.brief = .with {
                    $0.goal = goal
                    if i == 12 { $0.now = "第 3/5 步：改阈值" }
                    if waits { $0.ask = col == "review" ? "要你审：合到 main？" : "要你定：先关掉旧的告警吗？" }
                }
            }
            f.sessions[s.ref.key] = s
        }
    }

    /// The second hub of BONFIRE_DEMO=twohubs: a bonfire of the same name
    /// as the first hub's, on mac-mini, without a keeper; a second
    /// quiz-plugin keeper; and a project of its own with one.
    static func work(now: Int64 = nowMs()) -> Fleet {
        let min: Int64 = 60_000
        var f = Fleet()
        f.machines["mac-mini"] = .with { $0.machineID = "mac-mini"; $0.name = "mac-mini"; $0.online = true; $0.os = "darwin" }
        f.envs["mac-mini/native"] = .with { $0.machineID = "mac-mini"; $0.envID = "native"; $0.status = .online }
        f.envs["mac-mini/runtime"] = .with {
            $0.machineID = "mac-mini"
            $0.envID = "runtime"
            $0.name = "Runtime"
            $0.hostKind = "runtime"
            $0.status = .online
            $0.caps = ["start", "send", "folders"]
        }
        func add(_ id: String, project: String, title: String, role: SessionRole = .unspecified, at: Int64) {
            let s = SessionSummary.with {
                $0.ref = .with { $0.machineID = "mac-mini"; $0.envID = "native"; $0.sessionID = "claude:\(id)" }
                $0.agent = "claude"
                $0.model = "claude-opus-5-5"
                $0.title = title
                $0.cwd = "/home/me/work/\(project)"
                $0.workspaceName = project
                $0.state = .idle
                $0.attention = .quiet
                $0.role = role
                $0.hostStatus = .idle
                $0.updatedAtMs = now - at * min
                $0.lastTurnEndedAtMs = now - at * min
                $0.seenAtMs = now - at * min
            }
            f.sessions[s.ref.key] = s
        }
        add("wb1", project: "bonfire", title: "看一下 release 脚本", at: 1)
        add("wb2", project: "bonfire", title: "补 hub 的单测", at: 40)
        add("wk", project: "ledger", title: "ledger keeper", role: .keeper, at: 15)
        add("wl1", project: "ledger", title: "月底对账", at: 12)
        // quiz-plugin has a keeper on the first hub's my-mac too: two rows.
        add("wq", project: "quiz-plugin", title: "quiz-plugin keeper", role: .keeper, at: 25)
        return f
    }

    /// A keeper the demo's hub starts for "跟 Keeper 说" (internal/hub
    /// askKeeper): where it was asked, working on the words.
    static func keeper(project: String, machineId: String, envId: String, cwd: String, text: String,
                       now: Int64 = nowMs()) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = machineId; $0.envID = envId; $0.sessionID = "claude:keeper-\(now)" }
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Keeper"
            $0.cwd = cwd
            $0.workspaceName = project
            $0.state = .working
            $0.attention = .running
            $0.role = .keeper
            $0.hostStatus = .working
            $0.updatedAtMs = now
            $0.turnStartedAtMs = now
            $0.brief = .with { $0.now = text; $0.source = .digest }
        }
    }

    /// The hub of BONFIRE_DEMO=nomachines once the first machine's command
    /// ran: the machine, its herdr, and what doctor found.
    static func joined(_ f: Fleet, name: String, now: Int64 = nowMs()) -> Fleet {
        var f = f
        let id = "m-" + name
        f.machines[id] = .with { $0.machineID = id; $0.name = name; $0.online = true; $0.os = "darwin"; $0.daemonBuild = 290 }
        f.envs[id + "/native"] = .with {
            $0.machineID = id
            $0.envID = "native"
            $0.status = .online
            $0.hostKind = "herdr"
            $0.hostVersion = "0.9.5"
            $0.setup = setup(now: now, codexHooks: false)
        }
        f.rev += 1
        return f
    }

    /// The fleet as a hub before briefs and teams would send it: no roles,
    /// briefs, attention, digests or handed-over cards.
    static func old(now: Int64 = nowMs()) -> Fleet {
        var f = make(now: now)
        for (k, var s) in f.sessions {
            s.role = .unspecified; s.attention = .unspecified; s.clearParent(); s.clearTeam(); s.clearBrief()
            s.clearEscalation(); s.archivedAtMs = 0; s.doneAtMs = 0; s.muted = false; s.teamQueued = []
            if s.lastText.isEmpty { s.lastText = s.title }
            f.sessions[k] = s
        }
        f.interactions["i-team"]?.clearHandledBy()
        return f
    }

    /// A session's turns for the session page: the leader's day, folded;
    /// a keeper's, with what the team said kept out of the way
    /// (docs/layout.md §11.3).
    static func turns(_ key: String, now: Int64 = nowMs()) -> [Turn] {
        let min: Int64 = 60_000
        func turn(_ n: Int, _ prompt: String, _ answer: String, digest: String, at: Int64, running: Bool = false,
                  team: Bool = false) -> Turn {
            .with {
                $0.turnID = "t\(n)"
                $0.seqFrom = UInt64(n * 10)
                $0.seqTo = UInt64(n * 10 + 9)
                $0.prompt = prompt
                $0.answer = answer
                $0.digest = digest
                $0.fromTeam = team
                $0.state = running ? .running : .done
                $0.startedAtMs = now - at * min
                $0.endedAtMs = running ? 0 : now - at * min + 3 * min
            }
        }
        /// A message taken in midway, after the turn's first steps; the team's when [team].
        func interject(_ t: inout Turn, _ text: String, team: Bool = false) {
            if t.steps.isEmpty {
                t.steps = [
                    .with { $0.kind = .tools; $0.count = 3; $0.seqFrom = t.seqFrom + 1; $0.seqTo = t.seqFrom + 3; $0.tools = [.with { $0.kind = .read; $0.count = 3 }] },
                    .with { $0.kind = .text; $0.text = t.answer; $0.seqFrom = t.seqFrom + 5; $0.seqTo = t.seqFrom + 5 },
                ]
            }
            if team { t.teamInterjections.append(UInt32(t.interjections.count)) }
            t.interjections.append(text)
            t.interjectionSeqs.append(t.seqFrom + 4)
        }
        if let custom = DemoFleet.timelineTurns(key, now: now) { return custom }
        if key.hasSuffix(fireKeeperSessionID) { return fireKeeperTurns(now: now) }
        if key.hasSuffix("claude:csv") { return events(now: now) }
        if key.hasSuffix("codex:docker") {
            var stopped = turn(1, "先把旧的构建缓存删了重跑", "正在检查缓存目录…", digest: "", at: 12)
            stopped.state = .interrupted
            stopped.endedAtMs = now - 8 * min
            var active = turn(2, "先建个标记文件再跑 CI 检查", "", digest: "", at: 2, running: true)
            active.activityKind = .other
            active.activity = "# 创建 a.txt"
            active.activitySinceMs = now - 15_000
            return [stopped, active]
        }
        if key.hasSuffix("codex:perm") {
            var waiting = turn(1, "在测试库上跑迁移脚本", "迁移脚本已经准备好，准备在测试库执行。", digest: "", at: 6, running: true)
            waiting.activityKind = .other
            waiting.activity = "# 执行迁移脚本"
            waiting.activitySinceMs = now - 20_000
            return [waiting]
        }
        if key.hasSuffix("pi:tests") {
            var active = turn(1, "跑一下导入导出性能测试", "", digest: "", at: 3, running: true)
            active.activityKind = .run
            active.activity = "go test -bench=. ./..."
            active.activitySinceMs = now - 12_000
            return [active]
        }
        if key.hasSuffix("claude:kb") {
            // A keeper: the user's asks, two leaders' questions in a row,
            // a leader's word taken in midway.
            var working = turn(4, "团队页先只做 iOS，Android 下周", "", digest: "", at: 2, running: true)
            interject(&working, "Leader「bonfire 团队页」：iOS 的 Worker 开好了", team: true)
            working.steps.removeLast()
            return [
                turn(1, "做 bonfire 团队页，再把 herdr 的页签布局理一理", "开了两个 Leader：「bonfire 团队页」「herdr 页签布局」。",
                     digest: "做团队页和页签布局 → 开了 2 个 Leader", at: 90),
                turn(2, "Leader「herdr 页签布局」求助：右边两列的 split 要不要跟着页签顺序走？",
                     "跟着页签顺序走，已经回给 Leader。", digest: "split 跟着页签顺序走，已回 Leader", at: 40, team: true),
                turn(3, "Worker「hub」问：SessionSummary 加 role 还是另开一个消息？",
                     "加在 SessionSummary 上，字段号接着往下排。", digest: "role 加在 SessionSummary 上", at: 15, team: true),
                working,
            ]
        }
        guard key.hasSuffix("claude:l22") || key.hasSuffix("codex:perm") || key.hasSuffix("claude:blog") else { return [] }
        let leader = key.hasSuffix("claude:l22")
        var asked = turn(4, "文档那边到哪了？", "README 改完了，题型说明还差日股那一节。", digest: "文档到哪了 → README 改完，题型说明差日股一节", at: 20)
        if leader { interject(&asked, "Worker「改文档」问：日股的题型说明放 README 还是单独一页？", team: true) }
        return [
            // The keeper's task: the leader's first turn, an event of its own.
            turn(1, "Keeper 派的任务：做 #22，格式照港股题", "定了计划：拆成 4 件，开了 4 个 Worker。", digest: "拆成 4 件，开了 4 个 Worker", at: 180, team: leader),
            turn(2, "Worker「写测试」做完", "看过测试，22 个都过。", digest: "看过测试，22 个都过", at: 110, team: leader),
            turn(3, "Worker「查兼容」问港股", "拿不准，转给你了。", digest: "拿不准，转给你", at: 60, team: leader),
            asked,
            turn(5, "Worker「改文档」做完了，等你审",
                 "文档改了 README 和题型说明，我在对照解析器的字段核对。「查兼容」出错是 CI 镜像缺 tzdata，已经让它换镜像重跑。",
                 digest: "", at: 4, team: leader),
        ]
    }

    /// The user's reply the session page adds a little after it opens: a
    /// new event, to see the one before it stay open.
    static func reply(_ key: String, now: Int64 = nowMs()) -> Turn? {
        guard key.hasSuffix("claude:csv") else { return nil }
        return .with {
            $0.turnID = "e-reply"
            $0.seqFrom = 5000
            $0.seqTo = 5099
            $0.prompt = "推到 main 吧，推完打正式版的 tag"
            $0.answer = "已推到 main，打了 `v0.10.2`。"
            $0.steps = [
                .with { $0.kind = .tools; $0.count = 3; $0.seqFrom = 5001; $0.seqTo = 5010; $0.tools = [.with { $0.kind = .run; $0.count = 3 }] },
                .with { $0.kind = .text; $0.text = "已推到 main，打了 `v0.10.2`。"; $0.seqFrom = 5011; $0.seqTo = 5011 },
            ]
            $0.state = .done
            $0.startedAtMs = now
            $0.endedAtMs = now + 30_000
        }
    }

    /// What the session page suggests sending next, for a session.
    static func suggestion(_ key: String) -> String {
        key.hasSuffix("claude:csv") ? "让 agent 推到 main" : ""
    }

    /// A day of one session, every way a turn starts and folds: an earlier
    /// conversation, a /clear, the user's turns, a background task's and a
    /// wakeup's, a turn before digests, digests old ("你：…") and new, turns
    /// since the user last looked (100 minutes ago), and the latest asking.
    static func events(now: Int64) -> [Turn] {
        let min: Int64 = 60_000
        var n = 0
        func turn(_ prompt: String, _ answer: String, digest: String = "", at: Int64, took: Int64 = 3,
                  notice: String = "", noticeText: String = "", tools: UInt32 = 4) -> Turn {
            n += 1
            let from = UInt64(n * 100)
            return .with {
                $0.turnID = "e\(n)"
                $0.seqFrom = from
                $0.seqTo = from + 99
                $0.prompt = prompt
                $0.answer = answer
                $0.digest = digest
                $0.state = .done
                $0.startedAtMs = now - at * min
                $0.endedAtMs = now - (at - took) * min
                $0.stats = .with { $0.tools = tools; $0.durationMs = took * min }
                if !notice.isEmpty {
                    $0.steps.append(.with { $0.kind = .notice; $0.label = notice; $0.text = noticeText; $0.seqFrom = from; $0.seqTo = from })
                }
                if tools > 0 {
                    $0.steps.append(.with {
                        $0.kind = .tools; $0.count = tools; $0.seqFrom = from + 1; $0.seqTo = from + 20
                        $0.tools = [.with { $0.kind = .read; $0.count = tools - tools / 2 }, .with { $0.kind = .run; $0.count = tools / 2 }]
                    })
                }
                if !answer.isEmpty {
                    $0.steps.append(.with { $0.kind = .text; $0.text = answer; $0.seqFrom = from + 21; $0.seqTo = from + 21 })
                }
            }
        }
        return [
            // Before the clear: fixing the login page's redirect.
            turn("修登录页跳转：登录以后要回到原来的页面", "改了 `login.ts` 和 `router.ts`，登录后带上 `next` 参数跳回去。\n\n已合并到 main。",
                 digest: "你：修登录页跳转 → 改了 2 个文件，已合并", at: 301),
            turn("加个「记住我」，7 天", "cookie 的过期时间改成 7 天，勾选框放在密码下面。",
                 digest: "加「记住我」7 天 → 加了 cookie 过期时间", at: 280),
            // Before digests: the last paragraph's first sentence stands for it.
            turn("退出登录以后把 cookie 也清掉", "我先看了退出的入口，它只清了内存里的会话。\n\n现在退出会清掉 cookie 和本地缓存。顺便补了一个测试。",
                 at: 262),
            turn("登录按钮加个加载状态", "点了以后按钮转圈、不能再点。", digest: "登录按钮加加载状态 → 转圈，防连点", at: 250),
            turn("/clear", "", at: 135, took: 0, tools: 0),
            turn("导出页的 CSV 太慢了，看看为什么，顺便看看能不能分页",
                 "我先看了导出的入口 `export_csv`，它对每一行都会单独去查一次用户表，1 万行就是 1 万次查询。\n\n是 N+1。我在后台跑了一个基准，跑完告诉你。",
                 digest: "导出页的 CSV 太慢，看看为什么 → 是 N+1：每行单独查一次用户表", at: 134, took: 6, tools: 14),
            turn("", "基准跑完了。1 万行导出用了 41 秒，其中查询占了 38 秒。",
                 digest: "后台基准：1 万行 41 秒，查询占 38 秒", at: 116, took: 1,
                 notice: "task_notification", noticeText: "bench export_csv 10k rows: done"),
            turn("那就改吧，顺便加分页", "改成一次批量查用户，导出接口加了 `page`、`pageSize`。\n\n改了 4 个文件，38 个测试全过。",
                 digest: "你：那就改吧，顺便加分页 → 改了 4 个文件，加了分页，38 个测试全过", at: 110, took: 8, tools: 21),
            // No digest yet: its last paragraph's first sentence.
            turn("", "按约好的时间看了一遍改动。\n\n审查发现 2 处空指针，已修。都在分页参数为空的时候。",
                 at: 61, took: 4, notice: "wakeup", noticeText: "复查导出改动"),
            turn("", "CI 跑完了，全过。", digest: "CI 通过", at: 61, took: 1,
                 notice: "task_notification", noticeText: "ci: passed", tools: 0),
            turn("发个预发布",
                 "打了 `v0.10.2-rc1`，CHANGELOG 也补上了：\n\n- 导出改成批量查用户，1 万行 41 秒 → 3.2 秒\n- 导出接口加了 `page`、`pageSize`\n\nCI 通过。要推到 main 吗？",
                 at: 3, took: 2, tools: 9),
        ]
    }
}
#endif
