#if DEBUG
import Foundation

extension DemoFleet {
    static let worktreeAskSessionKey = "my-mac/runtime/claude:wt-ask"
    static let worktreeKeptSessionKey = "my-mac/runtime/claude:wt-kept"

    /// Adds demo ended sessions with worktrees (`ASK` and `KEPT`) plus a
    /// main-checkout running Leader on `/home/me/bonfire` so simulator screenshots
    /// and manual checks cover welcome sheet + worktree cards without a live hub.
    static func applyWorktreeDemo(_ f: inout Fleet, now: Int64) {
        let min: Int64 = 60_000
        func ts(_ minsAgo: Int64) -> Int64 { max(1_000, now - minsAgo * min) }

        // Ensure runtime envs advertise `worktrees` in demo mode.
        for key in ["my-mac/runtime", "my-pc/runtime"] {
            if var env = f.envs[key], !env.caps.contains("worktrees") {
                env.caps.append("worktrees")
                f.envs[key] = env
            }
        }

        // Ended user-driven Leader waiting on worktree keep/delete decision (`ASK`).
        let askRef = SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "runtime"
            $0.sessionID = "claude:wt-ask"
        }
        f.sessions[askRef.key] = .with {
            $0.ref = askRef
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "结账页优惠券校验"
            $0.cwd = "/home/me/bonfire/.bonfire/worktrees/checkout-coupon-validate"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.userDriven = true
            $0.state = .offline
            $0.hostStatus = .notRunning
            $0.attention = .waitingOnYou
            $0.updatedAtMs = ts(4)
            $0.lastTurnEndedAtMs = ts(4)
            $0.seenAtMs = ts(5)
            $0.brief = .with {
                $0.goal = "结账页优惠券校验"
                $0.outcome = "已补齐满减和过期提示校验，单元测试全部通过。"
                $0.source = .digest
            }
            $0.worktree = .with {
                $0.dir = "/home/me/bonfire/.bonfire/worktrees/checkout-coupon-validate"
                $0.branch = "checkout-coupon-validate"
                $0.base = "main"
                $0.repoRoot = "/home/me/bonfire"
                $0.state = .ask
            }
        }

        // Ended session whose worktree was kept (`KEPT`), exposing 「删掉 worktree」 in ⋯ menu.
        let keptRef = SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "runtime"
            $0.sessionID = "claude:wt-kept"
        }
        f.sessions[keptRef.key] = .with {
            $0.ref = keptRef
            $0.agent = "claude"
            $0.model = "claude-sonnet-5-5"
            $0.title = "修登录超时重连"
            $0.cwd = "/home/me/bonfire/.bonfire/worktrees/fix-login-timeout"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.userDriven = true
            $0.state = .offline
            $0.hostStatus = .notRunning
            $0.attention = .archived
            $0.updatedAtMs = ts(35)
            $0.lastTurnEndedAtMs = ts(35)
            $0.seenAtMs = ts(30)
            $0.brief = .with {
                $0.goal = "修登录超时重连"
                $0.outcome = "已修复超时后的重试退避。"
                $0.source = .digest
            }
            $0.worktree = .with {
                $0.dir = "/home/me/bonfire/.bonfire/worktrees/fix-login-timeout"
                $0.branch = "fix-login-timeout"
                $0.base = "main"
                $0.repoRoot = "/home/me/bonfire"
                $0.state = .kept
            }
        }
    }

    /// Demo dirty counts when DELETE is requested without `force`:
    /// `wt-ask` has 3 uncommitted files and 2 unmerged commits (matches protocol example).
    static func dirtyWorktreeLoss(for key: String) -> (uncommitted: UInt32, unmerged: UInt32)? {
        if key == worktreeAskSessionKey {
            return (3, 2)
        }
        return nil
    }

    static func worktreeSessionTurns(_ key: String, now: Int64 = nowMs()) -> [Turn]? {
        let min: Int64 = 60_000
        switch key {
        case worktreeAskSessionKey:
            return [
                .with {
                    $0.turnID = "wt-ask-1"
                    $0.seqFrom = 1
                    $0.seqTo = 12
                    $0.prompt = "给结账页加上优惠券输入和校验，支持满减和过期提示。"
                    $0.answer = "已经在独立 worktree 里完成优惠券输入、满减门槛和过期提示校验，所有单元测试均已通过。改动尚未合并到 `main`。"
                    $0.state = .done
                    $0.startedAtMs = now - 14 * min
                    $0.endedAtMs = now - 4 * min
                },
            ]
        case worktreeKeptSessionKey:
            return [
                .with {
                    $0.turnID = "wt-kept-1"
                    $0.seqFrom = 1
                    $0.seqTo = 8
                    $0.prompt = "排查登录超时重连时的退避计时问题。"
                    $0.answer = "已修正登录超时后的重试退避逻辑并补齐回归测试。"
                    $0.state = .done
                    $0.startedAtMs = now - 45 * min
                    $0.endedAtMs = now - 35 * min
                },
            ]
        default:
            return nil
        }
    }
}
#endif
