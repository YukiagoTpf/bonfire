#if DEBUG
import Foundation

extension DemoFleet {
    /// Adds trouble fixtures (stalled, parentTold stalled, interrupted Leader with task,
    /// interrupted solo, and optional grouped restart batch) for Layout H demo review.
    static func applyTroubleDemo(_ f: inout Fleet, now: Int64) {
        let min: Int64 = 60_000
        let batchMode = ProcessInfo.processInfo.environment["BONFIRE_DEMO_TROUBLE"] == "batch"

        func ts(_ minsAgo: Int64) -> Int64 {
            max(1_000, now - minsAgo * min)
        }

        // 1. User's stalled Leader (≥ 60 min + auto-nudged note).
        let stalledRef = Bonfire_V1_SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "claude:l-stalled"
        }
        f.sessions[stalledRef.key] = .with {
            $0.ref = stalledRef
            $0.agent = "claude"
            $0.role = .leader
            $0.state = .working
            $0.hostStatus = .working
            $0.attention = .waitingOnYou
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.cwd = "/home/me/bonfire"
            $0.turnStartedAtMs = ts(70)
            $0.updatedAtMs = ts(1)
            $0.brief = .with {
                $0.goal = "排查长连接重连抖动"
                $0.now = "在等心跳超时日志"
            }
            $0.trouble = .with {
                $0.kind = .stalled
                $0.sinceMs = ts(65)
                $0.step = 2
                $0.nudgedAtMs = ts(35)
            }
        }

        // 2. Stalled Leader with `parentTold` (stays running, quiet amber note).
        let parentStalledRef = Bonfire_V1_SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "claude:l-parent-stalled"
        }
        f.sessions[parentStalledRef.key] = .with {
            $0.ref = parentStalledRef
            $0.agent = "codex"
            $0.role = .leader
            $0.parent = .with {
                $0.machineID = "my-mac"
                $0.envID = "native"
                $0.sessionID = "claude:kb"
            }
            $0.state = .working
            $0.hostStatus = .working
            $0.attention = .running
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.cwd = "/home/me/bonfire"
            $0.turnStartedAtMs = ts(18)
            $0.updatedAtMs = ts(2)
            $0.brief = .with {
                $0.goal = "重构 SQLite 事务锁"
                $0.now = "正在等待集成测试结果"
            }
            $0.trouble = .with {
                $0.kind = .stalled
                $0.sinceMs = ts(12)
                $0.step = 1
                $0.parentTold = true
            }
        }

        // 3. Interrupted Leader with an `.interrupted` task.
        let intLeaderRef = Bonfire_V1_SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "claude:l-int"
        }
        f.sessions[intLeaderRef.key] = .with {
            $0.ref = intLeaderRef
            $0.agent = "claude"
            $0.role = .leader
            $0.state = .offline
            $0.hostStatus = .notRunning
            $0.attention = .waitingOnYou
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.cwd = "/home/me/bonfire"
            $0.launcher = "claude"
            $0.updatedAtMs = ts(8)
            $0.brief = .with {
                $0.goal = "补齐断线重连与任务恢复"
                $0.now = "正在补状态机测试"
            }
            $0.trouble = .with {
                $0.kind = .interrupted
                $0.sinceMs = ts(8)
            }
        }
        f.tasks["task-bf-int"] = .with {
            $0.id = "task-bf-int"
            $0.projectID = "proj-bonfire"
            $0.goal = "补齐断线重连与任务恢复"
            $0.state = .interrupted
            $0.leaderSessionID = intLeaderRef.key
            $0.createdAtMs = ts(25)
            $0.updatedAtMs = ts(8)
        }

        // 4. Interrupted solo session (or restart batch when BONFIRE_DEMO_TROUBLE=batch).
        let intSoloRef = Bonfire_V1_SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "claude:s-int"
        }
        f.sessions[intSoloRef.key] = .with {
            $0.ref = intSoloRef
            $0.agent = "claude"
            $0.role = .unspecified
            $0.state = .offline
            $0.hostStatus = .notRunning
            $0.attention = .waitingOnYou
            $0.workspaceName = "docs-site"
            $0.cwd = "/home/me/docs-site"
            $0.launcher = "claude"
            $0.updatedAtMs = ts(5)
            $0.brief = .with {
                $0.goal = "清理过期文档缓存"
            }
            $0.trouble = .with {
                $0.kind = .interrupted
                $0.sinceMs = ts(5)
                if batchMode {
                    $0.batchID = "demo-restart-1"
                    $0.batchSize = 3
                }
            }
        }

        if batchMode {
            let b2Ref = Bonfire_V1_SessionRef.with {
                $0.machineID = "my-mac"
                $0.envID = "native"
                $0.sessionID = "codex:s-int2"
            }
            f.sessions[b2Ref.key] = .with {
                $0.ref = b2Ref
                $0.agent = "codex"
                $0.role = .unspecified
                $0.state = .offline
                $0.hostStatus = .notRunning
                $0.attention = .waitingOnYou
                $0.workspaceName = "billing-cron"
                $0.cwd = "/home/me/billing-cron"
                $0.launcher = "codex"
                $0.updatedAtMs = ts(5)
                $0.brief = .with {
                    $0.goal = "排查每日对账脚本超时"
                }
                $0.trouble = .with {
                    $0.kind = .interrupted
                    $0.sinceMs = ts(5)
                    $0.batchID = "demo-restart-1"
                    $0.batchSize = 3
                }
            }
        }

        // 5. Pane-unverified Codex sessions on my-mac (F19): hidden from Home, projects, solo and counts;
        // surfaced only inside MachinePage's quiet disclosure row.
        let unverified1Ref = Bonfire_V1_SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "codex:pane-unverified-1"
        }
        f.sessions[unverified1Ref.key] = .with {
            $0.ref = unverified1Ref
            $0.agent = "codex"
            $0.role = .unspecified
            $0.state = .needsYou
            $0.hostStatus = .paneUnverified
            $0.attention = .waitingOnYou
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.cwd = "/home/me/bonfire"
            $0.updatedAtMs = ts(3)
            $0.brief = .with {
                $0.goal = "排查 iOS 推送证书轮换"
            }
        }
        let unverified2Ref = Bonfire_V1_SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "codex:pane-unverified-2"
        }
        f.sessions[unverified2Ref.key] = .with {
            $0.ref = unverified2Ref
            $0.agent = "codex"
            $0.role = .unspecified
            $0.state = .working
            $0.hostStatus = .paneUnverified
            $0.attention = .running
            $0.workspaceName = "docs-site"
            $0.cwd = "/home/me/docs-site"
            $0.updatedAtMs = ts(2)
            $0.brief = .with {
                $0.goal = "优化 SQLite 批量索引脚本"
            }
        }
    }

    static func troubleSessionTurns(_ key: String, now: Int64 = nowMs()) -> [Turn]? {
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
                $0.endedAtMs = running ? 0 : now - (at - 3) * min
            }
        }
        switch key {
        case "my-mac/native/claude:l-stalled":
            return [
                makeTurn("st-1", prompt: "排查 WebSocket 断线后心跳重连抖动的原因，定位是否漏了退避计时器。",
                         answer: "已核对重连退避参数与日志时间戳，准备在本地回放长连接超时用例。", at: 75),
                makeTurn("st-2", prompt: "继续（Bonfire：12 分钟没有进展，已自动打断）",
                         answer: "正在重新运行集成测试并监听心跳日志，等待进程输出。", at: 65, running: true),
            ]
        case "my-mac/native/claude:l-parent-stalled":
            return [
                makeTurn("pst-1", prompt: "把 ledger 写入迁到串行队列并补并发单测，验证不再出现 SQLITE_BUSY。",
                         answer: "已加上队列串行化封装，正在跑 `go test -race` 并发验证。", at: 18, running: true),
            ]
        case "my-mac/native/claude:l-int":
            return [
                makeTurn("int-1", prompt: "补齐断线重连后把中断的任务恢复成进行中并写入项目流水。",
                         answer: "已完成 hub 端状态迁移与流水写入逻辑，正准备运行回归测试时宿主进程退出。", at: 12, running: true),
            ]
        default:
            return nil
        }
    }
}
#endif
