#if DEBUG
import Foundation

extension DemoFleet {
    /// Adds debug-only fixtures for `SessionSummary.headless_move` states (offer on a busy Leader,
    /// WAITING, FAILED with detail & retry, SUCCEEDED with replacement, and the new headless session
    /// with `moved_from`) so simulator screenshots and manual checks need no hub.
    static func applyHeadlessMoveDemo(_ f: inout Fleet, now: Int64) {
        let min: Int64 = 60_000
        func ts(_ minsAgo: Int64) -> Int64 { max(1_000, now - minsAgo * min) }

        let offerRef = SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "claude:hl-offer"
        }
        f.sessions[offerRef.key] = .with {
            $0.ref = offerRef
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Migrate terminal worker pool"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.state = .working
            $0.hostStatus = .working
            $0.attention = .running
            $0.updatedAtMs = ts(2)
            $0.turnStartedAtMs = ts(6)
            $0.seenAtMs = ts(1)
            $0.brief = .with {
                $0.goal = "重构终端会话迁移流程"
                $0.now = "正在补协议状态机回归测试"
                $0.source = .digest
            }
            $0.headlessMove = .with {
                $0.targetEnvID = "runtime"
                $0.offerMethod = .resume
                $0.phase = .unspecified
            }
        }

        let waitingRef = SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "claude:hl-waiting"
        }
        f.sessions[waitingRef.key] = .with {
            $0.ref = waitingRef
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Sync ledger schema checks"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.state = .working
            $0.hostStatus = .working
            $0.attention = .running
            $0.updatedAtMs = ts(1)
            $0.turnStartedAtMs = ts(4)
            $0.seenAtMs = ts(1)
            $0.brief = .with {
                $0.goal = "校准账本索引迁移脚本"
                $0.now = "在跑最后一轮单元测试"
                $0.source = .digest
            }
            $0.headlessMove = .with {
                $0.phase = .waiting
                $0.method = .resume
                $0.offerMethod = .resume
                $0.interrupt = false
                $0.startedAtMs = ts(1)
                $0.updatedAtMs = ts(1)
            }
        }

        let failedRef = SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "claude:hl-failed"
        }
        f.sessions[failedRef.key] = .with {
            $0.ref = failedRef
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Verify runtime policy"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.state = .idle
            $0.hostStatus = .idle
            $0.attention = .quiet
            $0.updatedAtMs = ts(3)
            $0.seenAtMs = ts(2)
            $0.brief = .with {
                $0.goal = "检查无头运行时策略白名单"
                $0.now = "等待调整工作目录权限后重试"
                $0.source = .digest
            }
            $0.headlessMove = .with {
                $0.targetEnvID = "runtime"
                $0.offerMethod = .resume
                $0.phase = .failed
                $0.method = .resume
                $0.problem = "target_unavailable"
                $0.detail = "runtime policy denies /home/me/bonfire"
                $0.oldRunning = true
                $0.startedAtMs = ts(4)
                $0.updatedAtMs = ts(3)
            }
        }

        let doneRef = SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "claude:hl-done"
        }
        let newRef = SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "runtime"
            $0.sessionID = "claude:hl-new"
        }

        f.sessions[doneRef.key] = .with {
            $0.ref = doneRef
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Move session to runtime"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.state = .offline
            $0.hostStatus = .notRunning
            $0.attention = .archived
            $0.updatedAtMs = ts(5)
            $0.seenAtMs = ts(4)
            $0.brief = .with {
                $0.goal = "清理旧窗格保活钩子"
                $0.now = "已交接给无头运行时"
                $0.source = .digest
            }
            $0.headlessMove = .with {
                $0.phase = .succeeded
                $0.method = .resume
                $0.replacement = newRef
                $0.startedAtMs = ts(6)
                $0.updatedAtMs = ts(5)
            }
        }

        f.sessions[newRef.key] = .with {
            $0.ref = newRef
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Move session to runtime"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.state = .idle
            $0.hostStatus = .idle
            $0.attention = .quiet
            $0.updatedAtMs = ts(2)
            $0.seenAtMs = ts(1)
            $0.brief = .with {
                $0.goal = "清理旧窗格保活钩子"
                $0.now = "已在无头运行时接着做"
                $0.source = .digest
            }
            $0.headlessMove = .with {
                $0.movedFrom = doneRef
            }
        }
    }

    static func headlessMoveSessionTurns(_ key: String, now: Int64 = nowMs()) -> [Turn]? {
        let min: Int64 = 60_000
        func makeTurn(_ id: String, prompt: String, answer: String, at: Int64, running: Bool = false) -> Turn {
            .with {
                $0.turnID = id
                $0.seqFrom = 1
                $0.seqTo = 10
                $0.prompt = prompt
                $0.answer = answer
                $0.state = running ? .running : .done
                $0.startedAtMs = now - at * min
                $0.endedAtMs = running ? 0 : now - (at - 2) * min
            }
        }
        switch key {
        case "my-mac/native/claude:hl-offer":
            return [
                makeTurn(
                    "hl-o1",
                    prompt: "把终端里还在跑的会话切换状态机拆成纯函数，顺便补全边界单测。",
                    answer: "已经整理完 `HeadlessMove` 的阶段文案与按钮规则，正在运行测试核对各失败码和忙闲分支。",
                    at: 6,
                    running: true
                ),
            ]
        case "my-mac/native/claude:hl-waiting":
            return [
                makeTurn(
                    "hl-w1",
                    prompt: "跑完账本迁移测试后把结果汇总出来。",
                    answer: "已执行 `go test ./internal/ledger/...`，正在整理最后一组并发用例的输出。",
                    at: 4,
                    running: true
                ),
            ]
        case "my-mac/native/claude:hl-failed":
            return [
                makeTurn(
                    "hl-f1",
                    prompt: "检查当前目录是否允许被无头运行时接管。",
                    answer: "当前目录不在运行时的默认白名单里，调整本机策略后就可以再次切换。",
                    at: 8
                ),
            ]
        case "my-mac/native/claude:hl-done":
            return [
                makeTurn(
                    "hl-d1",
                    prompt: "把旧窗格的保活钩子清理掉，切到无头后继续跑。",
                    answer: "已完成本轮清理并写好状态，接下来会在无头运行时里继续。",
                    at: 10
                ),
            ]
        case "my-mac/runtime/claude:hl-new":
            return [
                makeTurn(
                    "hl-n1",
                    prompt: "继续完成剩下的回归测试。",
                    answer: "已接手原会话上下文，所有回归测试均已通过。",
                    at: 3
                ),
            ]
        default:
            return nil
        }
    }
}
#endif
