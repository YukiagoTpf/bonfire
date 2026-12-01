#if DEBUG
import Foundation

// Demo additions for Layout H IA-1 lists/project pages/status marks:
// - waiting Smith (`gk` in gateway, repliable in words)
// - `bonfire` project with 3 running Leaders (including a Worker ask rolled up + an error Leader) and 2 finished Leaders
// Placeholder names only (CLAUDE.md).
extension DemoFleet {
    static func applyListsDemo(_ f: inout Fleet, now: Int64) {
        let min: Int64 = 60_000
        func ref(_ id: String, _ machine: String = "my-mac") -> SessionRef {
            .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = "claude:\(id)" }
        }

        // 1. Make gateway Smith (`gk`) wait on a question in words.
        let gk = ref("kg", "my-pc")
        if var smith = f.sessions[gk.key] {
            smith.state = .needsYou
            smith.attention = .waitingOnYou
            smith.updatedAtMs = now - 5 * min
            smith.escalation = .with {
                $0.text = "新证书切到 staging 验证还是直接上生产？"
                $0.atMs = now - 5 * min
            }
            f.sessions[gk.key] = smith
        }

        // 2. Give `bonfire` 3 running Leaders (1 with rolled-up Worker ask, 1 with worker error, 1 working) + 2 finished Leaders.
        let kb = ref("kb")
        if var bonfireSmith = f.sessions[kb.key] {
            bonfireSmith.team = .with { $0.leaders = 3; $0.leadersWorking = 2 }
            f.sessions[kb.key] = bonfireSmith
        }

        // Mark `lh` with a failed worker so the error triangle appears on `bonfire` project page.
        let lh = ref("lh")
        if var layoutLeader = f.sessions[lh.key] {
            layoutLeader.state = .idle
            layoutLeader.attention = .quiet
            layoutLeader.hostStatus = .idle
            layoutLeader.turnStartedAtMs = 0
            layoutLeader.lastTurnEndedAtMs = now - 7 * min
            layoutLeader.team = .with { $0.workers = 2; $0.working = 1; $0.failed = 1 }
            f.sessions[lh.key] = layoutLeader
        }

        // 3rd running Leader (`lb3`) working itself, with a Worker asking via `askingWorker`.
        let lb3 = ref("lb3")
        f.sessions[lb3.key] = .with {
            $0.ref = lb3
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Fix list state marks"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.parent = kb
            $0.state = .working
            $0.attention = .running
            $0.hostStatus = .working
            $0.emoji = "🎯"
            $0.updatedAtMs = now - 4 * min
            $0.turnStartedAtMs = now - 4 * min
            $0.brief = .with { $0.goal = "统一列表状态标记"; $0.now = "核对红点圆环与墨色点"; $0.source = .digest }
            $0.team = .with { $0.workers = 1; $0.waiting = 1 }
            $0.todos = [
                .with { $0.text = "替换状态点组件"; $0.status = .done },
                .with { $0.text = "补充单元测试"; $0.status = .inProgress },
            ]
            $0.linesAdded = 84
            $0.linesRemoved = 16
        }

        let wbAsk = ref("wb-ask")
        f.sessions[wbAsk.key] = .with {
            $0.ref = wbAsk
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "verify state marks"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .worker
            $0.parent = lb3
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.hostStatus = .idle
            $0.updatedAtMs = now - 3 * min
            $0.pendingInteractions = 1
            $0.brief = .with { $0.goal = "跑状态标记单测"; $0.ask = "要运行 swift test 吗？"; $0.source = .digest }
        }
        f.interactions["i-worker-ask"] = .with {
            $0.id = "i-worker-ask"
            $0.state = .pending
            $0.createdAtMs = now - 3 * min
            $0.session = wbAsk
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = "xcodebuild test -only-testing:BonfireTests/LayoutHTests"
                $0.reason = "验证状态标记与项目页计数逻辑"
                $0.scopes = [.once, .session]
            }
        }

        // 2 finished Leaders in `bonfire` for 「已完成 2」 DisclosureGroup.
        let done1 = ref("lb-done1")
        f.sessions[done1.key] = .with {
            $0.ref = done1
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Unify state palette tokens"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.parent = kb
            $0.state = .idle
            $0.attention = .archived
            $0.hostStatus = .idle
            $0.doneAtMs = now - 120 * min
            $0.updatedAtMs = now - 120 * min
            $0.lastTurnEndedAtMs = now - 120 * min
            $0.emoji = "✅"
            $0.brief = .with { $0.goal = "统一状态色板"; $0.outcome = "已合并到 main"; $0.source = .digest }
        }
        let done2 = ref("lb-done2")
        f.sessions[done2.key] = .with {
            $0.ref = done2
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Migrate project directory index"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.parent = kb
            $0.state = .offline
            $0.attention = .archived
            $0.hostStatus = .notRunning
            $0.doneAtMs = now - 240 * min
            $0.updatedAtMs = now - 240 * min
            $0.lastTurnEndedAtMs = now - 240 * min
            $0.emoji = "📦"
            $0.brief = .with { $0.goal = "迁移项目目录索引"; $0.outcome = "3 个项目已关联"; $0.source = .digest }
        }
    }
}
#endif
