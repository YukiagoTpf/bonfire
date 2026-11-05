#if DEBUG
import Foundation

/// A made-up fleet for screenshots and previews of the wall, the board and
/// the session page's gauges (docs/layout.md §10). Placeholder names only
/// (CLAUDE.md): my-mac, my-pc, /home/me/….
enum DemoFleet {
    static func make(now: Int64 = nowMs()) -> Fleet {
        let min: Int64 = 60_000
        var f = Fleet()
        f.machines["my-mac"] = .with { $0.machineID = "my-mac"; $0.name = "my-mac"; $0.online = true; $0.os = "darwin" }
        f.machines["my-pc"] = .with { $0.machineID = "my-pc"; $0.name = "my-pc"; $0.online = true; $0.os = "linux" }
        f.envs["my-mac/native"] = .with { $0.machineID = "my-mac"; $0.envID = "native" }
        f.envs["my-pc/native"] = .with { $0.machineID = "my-pc"; $0.envID = "native" }

        func add(_ id: String, _ state: SessionState, machine: String = "my-mac", project: String, title: String,
                 agent: String = "claude", model: String = "claude-opus-5-5", emoji: String = "", at: Int64,
                 _ edit: (inout SessionSummary) -> Void = { _ in }) {
            var s = SessionSummary.with {
                $0.ref = .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = "\(agent):\(id)" }
                $0.agent = agent
                $0.model = model
                $0.title = title
                $0.cwd = "/home/me/\(project)"
                $0.workspaceName = project
                $0.state = state
                $0.hostStatus = state == .offline ? .notRunning : state == .working ? .working : .idle
                $0.emoji = emoji
                $0.updatedAtMs = now - at * min
                $0.lastTurnEndedAtMs = state == .working ? 0 : now - at * min
            }
            edit(&s)
            f.sessions[s.ref.key] = s
        }
        func todos(_ items: [(String, Bonfire_V1_TodoStatus)]) -> [Bonfire_V1_TodoItem] {
            items.map { t in .with { $0.text = t.0; $0.status = t.1 } }
        }

        add("ask", .needsYou, project: "bonfire", title: "看板瓦片的协议字段", emoji: "🧩", at: 2) {
            $0.pendingInteractions = 1
            $0.contextTokens = 120_000; $0.contextWindow = 200_000
        }
        add("perm", .needsYou, machine: "my-pc", project: "payments-api", title: "退款对账迁移", agent: "codex",
            model: "gpt-5.5-codex", emoji: "🗄️", at: 4)
        add("wall", .working, project: "bonfire", title: "重构瓦片布局", emoji: "🧱", at: 1) {
            $0.turnStartedAtMs = now - 23 * min
            $0.activityKind = .edit
            $0.activity = "apps/apple/Bonfire/UI/WallView.swift"
            $0.activitySinceMs = now - 40_000
            $0.recent = ["Bash swift build", "Edit TileGrid.swift +38 −6", "Edit WallView.swift +12 −3"]
            $0.todos = todos([("拆出瓦片组件", .done), ("两列网格", .done), ("需要你的大瓦片", .done),
                              ("看板五列", .inProgress), ("会话页仪表", .pending), ("截图", .pending)])
            $0.editedFiles = 4; $0.linesAdded = 213; $0.linesRemoved = 57
            $0.contextTokens = 142_000; $0.contextWindow = 200_000
            $0.costUsd = 2.84
        }
        add("docker", .working, machine: "my-pc", project: "game-client", title: "Fix the flaky asset bundle build on CI runners",
            agent: "codex", model: "gpt-5.5-codex", emoji: "🚨", at: 1) {
            $0.turnStartedAtMs = now - 6 * min
            $0.activityKind = .run
            $0.activity = "docker compose up --build"
            $0.activitySinceMs = now - 12_000
            $0.recent = ["Read ci/build.yml", "Bash docker compose up --build"]
            $0.contextTokens = 178_000; $0.contextWindow = 200_000
        }
        add("tests", .working, project: "payments-api", title: "跑性能测试", agent: "pi", model: "deepseek-v4-pro", emoji: "⏱️", at: 3) {
            $0.turnStartedAtMs = now - 3 * min
            $0.activityKind = .unspecified
            $0.activitySinceMs = now - 5_000
            $0.contextTokens = 36_000; $0.contextWindow = 128_000
        }
        add("blog", .unread, project: "blog", title: "写 Go 1.27 迭代器的介绍文章，三个例子加一张对比表", emoji: "✍️", at: 8) {
            $0.lastText = "初稿写好了：三个例子、一张对比表，放在 posts/go-iter.md，约 2400 字。"
            $0.editedFiles = 1; $0.linesAdded = 180
        }
        add("typo", .unread, machine: "my-pc", project: "game-client", title: "改错别字", emoji: "☕", at: 15) {
            $0.recent = ["Edit README.md +1 −1"]
            $0.editedFiles = 1; $0.linesAdded = 1; $0.linesRemoved = 1
        }
        add("loop", .idle, project: "bonfire", title: "每小时看一眼 CI", emoji: "🔁", at: 20) {
            $0.waiting = true
        }
        add("seen1", .idle, project: "bonfire", title: "协议文档补 5.6 节", emoji: "📝", at: 30)
        add("seen2", .idle, machine: "my-pc", project: "payments-api", title: "对账脚本", at: 55)
        add("seen3", .idle, project: "blog", title: "Draft the RSS feed", at: 90)
        add("old", .offline, project: "bonfire", title: "旧的头像实验", at: 300)

        f.interactions["i-ask"] = .with {
            $0.id = "i-ask"
            $0.state = .pending
            $0.createdAtMs = now - 2 * min
            $0.session = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:ask" }
            $0.question = .with {
                $0.questions = [.with {
                    $0.question = "瓦片上的实时预览要几行？"
                    $0.options = ["3 行", "只要当前动作", "5 行"].map { l in .with { $0.label = l } }
                }]
            }
        }
        f.interactions["i-perm"] = .with {
            $0.id = "i-perm"
            $0.state = .pending
            $0.createdAtMs = now - 4 * min
            $0.session = .with { $0.machineID = "my-pc"; $0.envID = "native"; $0.sessionID = "codex:perm" }
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = "make migrate DB=test"
                $0.scopes = [.session]
            }
        }
        return f
    }
}
#endif
