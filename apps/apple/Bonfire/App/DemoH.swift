#if DEBUG
import Foundation

// Layout H's made-up fleet (BONFIRE_DEMO=1): the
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
        f.sessions[ref("l22").key]?.effort = "high"
        status("l23", todo: (1, 3), added: 58, removed: 12, activity: "在比对两种去重办法", recent: ["Read bank/dedupe.go"])
        status("lt", todo: (3, 6), added: 420, removed: 95, activity: "跑 go test ./internal/hub/...")
        f.sessions[ref("lt").key]?.effort = "medium"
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
            $0.brief = .with { $0.now = "换证书和清旧证书都待批准"; $0.source = .digest }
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
        let noFK = ProcessInfo.processInfo.environment["BONFIRE_DEMO_NO_FK"] == "1"
        let fk = ref(String(fireKeeperSessionID.dropFirst("claude:".count)))
        f.sessions[fk.key] = .with {
            $0.ref = fk
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Fire Keeper"
            $0.cwd = "/home/me"
            $0.role = .fireKeeper
            $0.state = noFK ? .offline : .idle
            $0.attention = .quiet
            $0.hostStatus = noFK ? .notRunning : .idle
            $0.updatedAtMs = now - 12 * min
            $0.lastTurnEndedAtMs = now - 12 * min
            $0.seenAtMs = now - 12 * min
            $0.contextTokens = 41_000
            $0.contextWindow = 200_000
            $0.handoffs = [
                .with {
                    $0.id = "ho-draft"
                    $0.projectID = "proj-bonfire"
                    $0.text = "首页的红点太小，手机上看不清。把 Keeper、Leader 行上的红点从 9 点放大到 11 点，深色模式下也要看得清；改完截一张浅色、一张深色的图给我。"
                    $0.state = .draft
                    $0.createdAtMs = now - 79 * min
                },
                .with {
                    $0.id = "ho-sent"
                    $0.projectID = "proj-quiz"
                    $0.text = "港股题型排进 backlog，等 #22 日股题型合并以后再开。"
                    $0.state = .sent
                    $0.createdAtMs = now - 49 * min
                    $0.smith = ref("kq")
                },
                .with {
                    $0.id = "ho-sending"
                    $0.projectID = "proj-bonfire"
                    $0.text = "iPad 布局 H 的侧边栏补上规范项目分组，合并项目后自动切到目标项目页。"
                    $0.state = .sending
                    $0.createdAtMs = now - 25 * min
                },
                .with {
                    $0.id = "ho-failed"
                    $0.projectID = "proj-gw"
                    $0.text = "核对新证书链之后清理 certs.old，顺手检查 nginx reload 日志。"
                    $0.state = .failed
                    $0.createdAtMs = now - 14 * min
                    $0.error = "my-pc 上的 gateway Keeper 暂时离线"
                    $0.smith = gk
                },
            ]
        }

        // Online local environments with "folders" cap so demo mode supports Add Project.
        f.envs["my-mac/native"]?.status = .online
        f.envs["my-mac/native"]?.hostKind = "herdr"
        f.envs["my-mac/native"]?.caps = ["folders"]
        f.envs["my-pc/native"]?.status = .online
        f.envs["my-pc/native"]?.hostKind = "herdr"
        f.envs["my-pc/native"]?.caps = ["folders"]

        let rtEnv = Bonfire_V1_Env.with {
            $0.machineID = "my-mac"
            $0.envID = "runtime"
            $0.hostKind = "runtime"
            $0.status = .online
            $0.caps = ["start", "folders"]
        }
        f.envs["my-mac/runtime"] = rtEnv

        // my-pc's runtime too, so every demo machine is a valid R2 target.
        f.envs["my-pc/runtime"] = Bonfire_V1_Env.with {
            $0.machineID = "my-pc"
            $0.envID = "runtime"
            $0.hostKind = "runtime"
            $0.status = .online
            $0.caps = ["start", "folders"]
        }

        // Canonical L3 projects (docs/layout.md §12.7).
        f.projects = [
            "proj-bonfire": .with {
                $0.id = "proj-bonfire"
                $0.name = "bonfire"
                $0.locations = [
                    .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.dir = "/home/me/bonfire" },
                    .with { $0.machineID = "my-pc"; $0.envID = "native"; $0.dir = "/home/me/bonfire" },
                ]
                $0.createdAtMs = now - 7 * 24 * 60 * min
                $0.rev = 3
                $0.remote = "github.com/me/bonfire"
            },
            "proj-quiz": .with {
                $0.id = "proj-quiz"
                $0.name = "quiz-plugin"
                $0.locations = [
                    .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.dir = "/home/me/quiz-plugin" },
                ]
                $0.createdAtMs = now - 5 * 24 * 60 * min
                $0.rev = 2
                $0.remote = "github.com/me/quiz-plugin"
            },
            "proj-gw": .with {
                $0.id = "proj-gw"
                $0.name = "gateway"
                $0.locations = [
                    .with { $0.machineID = "my-pc"; $0.envID = "native"; $0.dir = "/home/me/gateway" },
                ]
                $0.createdAtMs = now - 3 * 24 * 60 * min
                $0.rev = 1
                $0.remote = "github.com/me/gateway"
            },
        ]

        // Bind project sessions by canonical project_id; leave solo non-project sessions empty.
        let projectIdByName = ["bonfire": "proj-bonfire", "quiz-plugin": "proj-quiz", "gateway": "proj-gw"]
        for (k, var s) in f.sessions where !s.isFireKeeper {
            if let pid = projectIdByName[projectName(s)] {
                s.projectID = pid
                f.sessions[k] = s
            }
        }

        // Canonical L3 tasks with acceptance criteria & evidence (docs/layout.md §12.7).
        f.tasks = [
            "task-bf-1": .with {
                $0.id = "task-bf-1"
                $0.projectID = "proj-bonfire"
                $0.goal = "布局 H 项目页与账本（流水、沉淀、任务）"
                $0.state = .review
                $0.leaderSessionID = ref("lt").key
                $0.dir = "/home/me/bonfire/.worktrees/l3ios"
                $0.createdAtMs = now - 180 * min
                $0.updatedAtMs = now - 8 * min
                $0.rev = 4
                $0.acceptance = .with {
                    $0.criteria = [
                        .with { $0.text = "项目页四段切换（会话 | 流水 | 沉淀 | 任务）在大字号下可横向滚动"; $0.met = true },
                        .with { $0.text = "沉淀支持一键确认与并发冲突重载，不借红点"; $0.met = true },
                        .with { $0.text = "iPhone 与 iPad 布局 H 截图逐张目视检查通过"; $0.met = false },
                    ]
                    $0.tools = ["xcodebuild test", "simctl screenshot"]
                    $0.evidence = [
                        .with {
                            $0.kind = "截图"
                            $0.note = "iPad 横屏布局 H 项目页沉淀分组预览"
                            $0.reviewed = false
                            $0.blob = .with {
                                $0.blobID = "demo-ev-1"
                                $0.name = "ipad-project-notes.png"
                                $0.mime = "image/png"
                                $0.size = 184_320
                            }
                        },
                        .with {
                            $0.kind = "测试日志"
                            $0.note = "BonfireTests 全量通过记录"
                            $0.reviewed = true
                            $0.blob = .with {
                                $0.blobID = "demo-ev-2"
                                $0.name = "bonfire-tests.log"
                                $0.mime = "text/plain"
                                $0.size = 12_480
                            }
                        },
                    ]
                }
            },
            "task-bf-2": .with {
                $0.id = "task-bf-2"
                $0.projectID = "proj-bonfire"
                $0.goal = "herdr 页签布局双栏焦点切换"
                $0.state = .working
                $0.leaderSessionID = ref("lh").key
                $0.dir = "/home/me/bonfire"
                $0.createdAtMs = now - 90 * min
                $0.updatedAtMs = now - 15 * min
                $0.rev = 2
                $0.acceptance = .with {
                    $0.criteria = [
                        .with { $0.text = "双栏切焦点不丢失输入框草稿"; $0.met = true },
                        .with { $0.text = "键盘快捷键在分屏下全部生效"; $0.met = false },
                    ]
                    $0.tools = ["vitest"]
                }
            },
            "task-bf-3": .with {
                $0.id = "task-bf-3"
                $0.projectID = "proj-bonfire"
                $0.goal = "账本推送断线重连防丢单测"
                $0.state = .planning
                $0.createdAtMs = now - 50 * min
                $0.updatedAtMs = now - 45 * min
                $0.rev = 1
            },
            "task-bf-4": .with {
                $0.id = "task-bf-4"
                $0.projectID = "proj-bonfire"
                $0.goal = "协议层新增 ledger.proto 与 Swift 绑定"
                $0.state = .done
                $0.createdAtMs = now - 600 * min
                $0.updatedAtMs = now - 240 * min
                $0.rev = 5
            },
            "task-bf-5": .with {
                $0.id = "task-bf-5"
                $0.projectID = "proj-bonfire"
                $0.goal = "旧版缓存迁移脚本演练"
                $0.state = .failed
                $0.createdAtMs = now - 500 * min
                $0.updatedAtMs = now - 300 * min
                $0.rev = 2
            },
            "task-qz-1": .with {
                $0.id = "task-qz-1"
                $0.projectID = "proj-quiz"
                $0.goal = "#22 日股题型接入与范围确认"
                $0.state = .waiting
                $0.leaderSessionID = ref("l22").key
                $0.createdAtMs = now - 120 * min
                $0.updatedAtMs = now - 5 * min
                $0.rev = 3
            },
            "task-gw-1": .with {
                $0.id = "task-gw-1"
                $0.projectID = "proj-gw"
                $0.goal = "网关更换新证书并清理旧目录"
                $0.state = .waiting
                $0.leaderSessionID = lg.key
                $0.createdAtMs = now - 60 * min
                $0.updatedAtMs = now - 2 * min
                $0.rev = 2
            },
        ]
        applyListsDemo(&f, now: now)
        applyTroubleDemo(&f, now: now)
        applyHeadlessMoveDemo(&f, now: now)
        applyWorktreeDemo(&f, now: now)
        applyAskPreviewDemo(&f, now: now)
        augmentSessionDemo(&f, now: now)
        applyPhoneV7Demo(&f, now: now)
        return f
    }

    /// Adds Phone v7 showcase fixtures (offline `lab-box`, `acme-api` project with multi-Leader
    /// `task-auth`, 4 Workers, destructive approval, `waitingForWorkers`, and Keeper-started `task-audit`)
    /// without disturbing existing quiz-plugin / bonfire / gateway test expectations. Placeholder names only.
    private static func applyPhoneV7Demo(_ f: inout Fleet, now: Int64) {
        let min: Int64 = 60_000
        func ref(_ sessionId: String, _ machine: String = "my-mac") -> SessionRef {
            .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = sessionId }
        }

        // Offline computer for computer strip + quiet offline row.
        f.machines["lab-box"] = .with {
            $0.machineID = "lab-box"
            $0.name = "lab-box"
            $0.online = false
            $0.os = "linux"
            $0.lastSeenMs = now - 180 * min
        }

        f.projects["proj-acme"] = .with {
            $0.id = "proj-acme"
            $0.name = "acme-api"
            $0.locations = [.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.dir = "/home/me/acme-api" }]
            $0.createdAtMs = now - 2 * 24 * 60 * min
            $0.rev = 2
            $0.remote = "github.com/me/acme-api"
        }

        let kAcme = ref("claude:k-acme")
        f.sessions[kAcme.key] = .with {
            $0.ref = kAcme
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "acme-api Keeper"
            $0.cwd = "/home/me/acme-api"
            $0.workspaceName = "acme-api"
            $0.projectID = "proj-acme"
            $0.role = .keeper
            $0.state = .idle
            $0.attention = .quiet
            $0.hostStatus = .idle
            $0.updatedAtMs = now - 4 * min
            $0.lastTurnEndedAtMs = now - 4 * min
        }

        let l1 = ref("claude:auth-l1")
        let l2 = ref("codex:auth-l2")
        let w1 = ref("codex:auth-w1")
        let w2 = ref("claude:auth-w2")
        let w3 = ref("codex:auth-w3")
        let w4 = ref("claude:auth-w4")
        let lAudit = ref("codex:auth-audit")
        let lDone = ref("claude:auth-done")

        f.tasks["task-auth"] = .with {
            $0.id = "task-auth"
            $0.projectID = "proj-acme"
            $0.goal = "重构 auth 会话层"
            $0.state = .working
            $0.leaderSessionID = l1.key
            $0.leaderSessionIds = [l1.key, l2.key]
            $0.branch = "feat/auth-tokens"
            $0.dir = "/home/me/acme-api/.bonfire/worktrees/auth-tokens"
            $0.createdAtMs = now - 40 * min
            $0.updatedAtMs = now - 20_000
            $0.rev = 3
        }
        f.tasks["task-audit"] = .with {
            $0.id = "task-audit"
            $0.projectID = "proj-acme"
            $0.goal = "补审计日志"
            $0.state = .waiting
            $0.leaderSessionID = lAudit.key
            $0.leaderSessionIds = [lAudit.key]
            $0.dir = "/home/me/acme-api"
            $0.createdAtMs = now - 18 * min
            $0.updatedAtMs = now - 6 * min
            $0.rev = 1
        }
        f.tasks["task-auth-done"] = .with {
            $0.id = "task-auth-done"
            $0.projectID = "proj-acme"
            $0.goal = "修限流器边界"
            $0.state = .done
            $0.leaderSessionID = lDone.key
            $0.leaderSessionIds = [lDone.key]
            $0.dir = "/home/me/acme-api"
            $0.createdAtMs = now - 240 * min
            $0.updatedAtMs = now - 90 * min
            $0.rev = 2
        }

        f.sessions[l1.key] = .with {
            $0.ref = l1
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.effort = "high"
            $0.title = "方案和实现"
            $0.cwd = "/home/me/acme-api"
            $0.workspaceName = "acme-api"
            $0.projectID = "proj-acme"
            $0.taskID = "task-auth"
            $0.role = .leader
            $0.userDriven = true
            $0.waitingForWorkers = true
            $0.hostStatus = .idle
            $0.state = .idle
            $0.attention = .quiet
            $0.linesAdded = 240
            $0.linesRemoved = 68
            $0.contextTokens = 62_000
            $0.contextWindow = 200_000
            $0.updatedAtMs = now - 20_000
            $0.lastTurnEndedAtMs = now - 20_000
            $0.brief = .with { $0.goal = "方案和实现"; $0.now = "等待 Worker 完成迁移与测试"; $0.source = .digest }
        }
        f.sessions[l2.key] = .with {
            $0.ref = l2
            $0.agent = "codex"
            $0.model = "gpt-5.4"
            $0.effort = "medium"
            $0.title = "审每个 diff"
            $0.cwd = "/home/me/acme-api"
            $0.workspaceName = "acme-api"
            $0.projectID = "proj-acme"
            $0.taskID = "task-auth"
            $0.role = .leader
            $0.userDriven = true
            $0.hostStatus = .idle
            $0.state = .idle
            $0.attention = .quiet
            $0.contextTokens = 28_000
            $0.contextWindow = 200_000
            $0.updatedAtMs = now - 90_000
            $0.lastTurnEndedAtMs = now - 90_000
            $0.brief = .with { $0.goal = "审每个 diff"; $0.now = "已审完 token.go，待看迁移脚本"; $0.source = .digest }
        }
        f.sessions[w1.key] = .with {
            $0.ref = w1
            $0.agent = "codex"
            $0.model = "gpt-5.4"
            $0.effort = "medium"
            $0.title = "写迁移脚本"
            $0.cwd = "/home/me/acme-api"
            $0.workspaceName = "acme-api"
            $0.projectID = "proj-acme"
            $0.taskID = "task-auth"
            $0.role = .worker
            $0.parent = l1
            $0.hostStatus = .idle
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.pendingInteractions = 1
            $0.turnStartedAtMs = now - 72_000
            $0.updatedAtMs = now - 15_000
            $0.brief = .with { $0.goal = "写迁移脚本"; $0.now = "最后一步需要删除 sessions_legacy"; $0.source = .digest }
        }
        f.sessions[w2.key] = .with {
            $0.ref = w2
            $0.agent = "claude"
            $0.model = "claude-sonnet-5-5"
            $0.effort = "medium"
            $0.title = "跑 auth 测试"
            $0.cwd = "/home/me/acme-api"
            $0.workspaceName = "acme-api"
            $0.projectID = "proj-acme"
            $0.taskID = "task-auth"
            $0.role = .worker
            $0.parent = l1
            $0.hostStatus = .working
            $0.state = .working
            $0.attention = .running
            $0.activity = "运行 go test ./internal/auth/..."
            $0.turnStartedAtMs = now - 41_000
            $0.updatedAtMs = now - 10_000
        }
        f.sessions[w3.key] = .with {
            $0.ref = w3
            $0.agent = "codex"
            $0.model = "gpt-5.4"
            $0.title = "修 lint"
            $0.cwd = "/home/me/acme-api"
            $0.workspaceName = "acme-api"
            $0.projectID = "proj-acme"
            $0.taskID = "task-auth"
            $0.role = .worker
            $0.parent = l1
            $0.hostStatus = .working
            $0.state = .working
            $0.attention = .running
            $0.activity = "运行 golangci-lint run ./..."
            $0.turnStartedAtMs = now - 65_000
            $0.updatedAtMs = now - 18_000
        }
        f.sessions[w4.key] = .with {
            $0.ref = w4
            $0.agent = "claude"
            $0.model = "claude-sonnet-5-5"
            $0.title = "建表脚本"
            $0.cwd = "/home/me/acme-api"
            $0.workspaceName = "acme-api"
            $0.projectID = "proj-acme"
            $0.taskID = "task-auth"
            $0.role = .worker
            $0.parent = l1
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .archived
            $0.finishedAtMs = now - 5 * min
            $0.archivedAtMs = now - 5 * min
            $0.turnStartedAtMs = now - 7 * min
            $0.lastTurnEndedAtMs = now - 5 * min
            $0.updatedAtMs = now - 5 * min
            $0.lastText = "refresh_tokens 建表 migration 已落盘并跑通本地检查。"
        }
        f.sessions[lAudit.key] = .with {
            $0.ref = lAudit
            $0.agent = "codex"
            $0.model = "gpt-5.4"
            $0.title = "补审计日志"
            $0.cwd = "/home/me/acme-api"
            $0.workspaceName = "acme-api"
            $0.projectID = "proj-acme"
            $0.taskID = "task-audit"
            $0.role = .leader
            $0.parent = kAcme
            $0.userDriven = false
            $0.hostStatus = .idle
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.pendingInteractions = 1
            $0.updatedAtMs = now - 6 * min
            $0.brief = .with { $0.goal = "补审计日志"; $0.now = "计划待批"; $0.source = .digest }
        }
        f.sessions[lDone.key] = .with {
            $0.ref = lDone
            $0.agent = "claude"
            $0.model = "claude-sonnet-5-5"
            $0.title = "修限流器边界"
            $0.cwd = "/home/me/acme-api"
            $0.workspaceName = "acme-api"
            $0.projectID = "proj-acme"
            $0.taskID = "task-auth-done"
            $0.role = .leader
            $0.userDriven = true
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .archived
            $0.finishedAtMs = now - 90 * min
            $0.archivedAtMs = now - 90 * min
            $0.updatedAtMs = now - 90 * min
            $0.lastText = "已补齐突发流量窗口边界单测并合入。"
        }

        f.interactions["i-auth-drop"] = .with {
            $0.id = "i-auth-drop"
            $0.session = w1
            $0.state = .pending
            $0.via = .runtime
            $0.createdAtMs = now - 35_000
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = "psql \"$DB\" -c \"DROP TABLE sessions_legacy\""
                $0.input = "{\"command\":\"psql \\\"$DB\\\" -c \\\"DROP TABLE sessions_legacy\\\"\"}"
                $0.destructive = true
                $0.destructiveReason = "会删除表 sessions_legacy"
                $0.scopes = [.once]
                $0.options = [.with { $0.kind = "allow_once"; $0.destructive = true }]
            }
        }
        f.interactions["i-auth-plan"] = .with {
            $0.id = "i-auth-plan"
            $0.session = lAudit
            $0.state = .pending
            $0.via = .runtime
            $0.createdAtMs = now - 6 * min
            $0.plan = .with {
                $0.planMarkdown = "1. 新增 `audit_events` 表和索引\n2. 在登录、刷新与撤销接口写入审计事件\n3. 补充回归测试覆盖失败路径"
            }
        }

        // Quiet projects on my-mac (docs/layout.md 13.1, 14.1):
        // one completed-only project (`docs-site`, 已完成 1) and one idle empty project (`design-notes`).
        f.projects["proj-docs"] = .with {
            $0.id = "proj-docs"
            $0.name = "docs-site"
            $0.locations = [.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.dir = "/home/me/docs-site" }]
            $0.createdAtMs = now - 6 * 24 * 60 * min
            $0.rev = 2
            $0.remote = "github.com/me/docs-site"
        }
        f.projects["proj-notes"] = .with {
            $0.id = "proj-notes"
            $0.name = "design-notes"
            $0.locations = [.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.dir = "/home/me/design-notes" }]
            $0.createdAtMs = now - 10 * 24 * 60 * min
            $0.rev = 1
        }
        let lDocsDone = ref("claude:docs-done")
        f.tasks["task-docs-done"] = .with {
            $0.id = "task-docs-done"
            $0.projectID = "proj-docs"
            $0.goal = "补齐导航目录和搜索索引"
            $0.state = .done
            $0.leaderSessionID = lDocsDone.key
            $0.leaderSessionIds = [lDocsDone.key]
            $0.dir = "/home/me/docs-site"
            $0.createdAtMs = now - 400 * min
            $0.updatedAtMs = now - 150 * min
            $0.rev = 2
        }
        f.sessions[lDocsDone.key] = .with {
            $0.ref = lDocsDone
            $0.agent = "claude"
            $0.model = "claude-sonnet-5-5"
            $0.title = "补齐导航目录和搜索索引"
            $0.cwd = "/home/me/docs-site"
            $0.workspaceName = "docs-site"
            $0.projectID = "proj-docs"
            $0.taskID = "task-docs-done"
            $0.role = .leader
            $0.userDriven = true
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .archived
            $0.finishedAtMs = now - 150 * min
            $0.archivedAtMs = now - 150 * min
            $0.updatedAtMs = now - 150 * min
            $0.lastText = "文档站搜索索引与侧边目录已上线。"
        }
    }

    /// The second space (「公司」) for `BONFIRE_DEMO=spaces`: has its own Fire Keeper,
    /// its own `bonfire` project (separate from Personal's `bonfire`), a `billing`
    /// project with a Leader waiting on the user (so the space switcher red dot lights),
    /// and a dedicated work machine (`work-mac`). Placeholder names only.
    static func companySpace(now: Int64 = nowMs()) -> Fleet {
        let min: Int64 = 60_000
        var f = Fleet()
        f.machines["work-mac"] = .with {
            $0.machineID = "work-mac"
            $0.name = "work-mac"
            $0.online = true
            $0.os = "darwin"
        }
        f.envs["work-mac/native"] = .with {
            $0.machineID = "work-mac"
            $0.envID = "native"
            $0.hostKind = "herdr"
            $0.status = .online
            $0.caps = ["folders"]
        }
        f.envs["work-mac/runtime"] = .with {
            $0.machineID = "work-mac"
            $0.envID = "runtime"
            $0.hostKind = "runtime"
            $0.status = .online
            $0.caps = ["ledger", "fire_keeper_swap", "start", "send", "folders"]
        }

        func ref(_ id: String) -> SessionRef {
            .with { $0.machineID = "work-mac"; $0.envID = "native"; $0.sessionID = "claude:\(id)" }
        }

        f.projects = [
            "corp-bonfire": .with {
                $0.id = "corp-bonfire"
                $0.name = "bonfire"
                $0.locations = [.with { $0.machineID = "work-mac"; $0.envID = "native"; $0.dir = "/home/me/work/bonfire" }]
                $0.createdAtMs = now - 4 * 24 * 60 * min
                $0.rev = 2
            },
            "corp-billing": .with {
                $0.id = "corp-billing"
                $0.name = "billing-api"
                $0.locations = [.with { $0.machineID = "work-mac"; $0.envID = "native"; $0.dir = "/home/me/work/billing-api" }]
                $0.createdAtMs = now - 10 * 24 * 60 * min
                $0.rev = 5
            },
        ]

        // Company's own Fire Keeper (completely separate from Personal's).
        let fk = ref("fire-keeper-company")
        f.sessions[fk.key] = .with {
            $0.ref = fk
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Fire Keeper"
            $0.cwd = "/home/me/work"
            $0.role = .fireKeeper
            $0.state = .idle
            $0.attention = .quiet
            $0.hostStatus = .idle
            $0.updatedAtMs = now - 6 * min
            $0.lastTurnEndedAtMs = now - 6 * min
            $0.seenAtMs = now - 6 * min
        }

        // Billing Smith & waiting Leader (lights the red dot on 「公司」 in the switcher).
        let bk = ref("corp-k-billing")
        f.sessions[bk.key] = .with {
            $0.ref = bk
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "billing-api keeper"
            $0.cwd = "/home/me/work/billing-api"
            $0.workspaceName = "billing-api"
            $0.projectID = "corp-billing"
            $0.role = .keeper
            $0.state = .idle
            $0.attention = .quiet
            $0.hostStatus = .idle
            $0.updatedAtMs = now - 4 * min
            $0.brief = .with { $0.now = "月末对账任务待确认"; $0.source = .digest }
            $0.team = .with { $0.leaders = 1 }
        }

        let bl = ref("corp-l-billing")
        f.sessions[bl.key] = .with {
            $0.ref = bl
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "月末发票对账修复"
            $0.cwd = "/home/me/work/billing-api"
            $0.workspaceName = "billing-api"
            $0.projectID = "corp-billing"
            $0.role = .leader
            $0.parent = bk
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.hostStatus = .idle
            $0.emoji = "🧾"
            $0.updatedAtMs = now - 3 * min
            $0.seenAtMs = now - 20 * min
            $0.pendingInteractions = 1
            $0.brief = .with { $0.goal = "月末发票对账修复"; $0.now = "要跑生产只读校验脚本"; $0.source = .digest }
        }
        f.interactions["i-corp-check"] = .with {
            $0.id = "i-corp-check"
            $0.state = .pending
            $0.createdAtMs = now - 3 * min
            $0.session = bl
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = "go test ./billing/reconcile/..."
                $0.reason = "验证月末对账边界用例"
                $0.options = [
                    .with { $0.id = "allow"; $0.label = "Yes"; $0.kind = "allow_once" },
                    .with { $0.id = "deny"; $0.label = "No"; $0.kind = "deny_once" },
                ]
            }
        }

        // Same-named `bonfire` project in Company space, with its own Smith so isolation is obvious.
        let ck = ref("corp-k-bonfire")
        f.sessions[ck.key] = .with {
            $0.ref = ck
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "bonfire keeper"
            $0.cwd = "/home/me/work/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "corp-bonfire"
            $0.role = .keeper
            $0.state = .working
            $0.attention = .running
            $0.hostStatus = .working
            $0.updatedAtMs = now - 2 * min
            $0.brief = .with { $0.now = "整理公司内部网关配置"; $0.source = .digest }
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
                                text: "首页的红点太小，手机上看不清。把 Keeper、Leader 行上的红点从 9 点放大到 11 点，深色模式下也要看得清；改完截一张浅色、一张深色的图给我。")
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
            turn(1, "记一下：首页红点太小，手机上看不清", ["记下了，放在 bonfire 的想法里。", "要不要顺便交给 bonfire Keeper？"],
                 at: 26 * 60, tools: [(.edit, 1)]),
            turn(2, "Go 1.27 的迭代器怎么写？给个例子", [go], at: 3 * 60, tools: [(.web, 2), (.read, 3)]),
            turn(3, "交给 bonfire Keeper 吧", ["好，写好了，你看一眼再发："], at: 80),
            turn(4, "quiz-plugin 那边把港股题也排进 backlog", ["交给 quiz-plugin Keeper 了，等 #22 合并以后它再开。"], at: 50,
                 tools: [(.read, 1)]),
            turn(5, "今天各处怎么样？",
                 ["三个 Keeper 都在：\n\n- **quiz-plugin**：#22 日股题型在问港股，#23 题库去重在比对办法\n- **bonfire**：团队页和页签布局都在写\n- **gateway**：换证书的 `systemctl restart` 命令待批准；清旧证书那一步改不回来，我没替你批\n\nAgents 页上有红点的是待处理事项。"],
                 at: 12, tools: [(.read, 4), (.search, 2), (.edit, 1)],
                 notices: [("tool_error", "读 gateway 的账本超时，用的是 20 分钟前的缓存")]),
        ]
    }

    /// What the Fire Keeper suggests saying next (two at most).
    static let fireKeeperSuggestions = ["交给 gateway Keeper", "今天还有什么要我定的？"]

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
        return ("翻之前的笔记", .search, "记下了：「\(text)」。\n\n要交给哪个 Keeper，跟我说一声，我把前后的想法一起写给它。",
                [.with { $0.kind = .tools; $0.tools = [.with { $0.kind = .search; $0.count = 1 }, .with { $0.kind = .edit; $0.count = 1 }] }])
    }

    static func browseFolders(
        _ fleet: Fleet,
        machineId: String,
        envId: String,
        path: String,
        query: String,
        limit: UInt32
    ) -> Bonfire_V1_FolderList {
        let home = "/home/me"
        func projectId(for dir: String) -> String {
            fleet.projects.values.first { p in
                p.locations.contains { $0.machineID == machineId && $0.envID == envId && $0.dir == dir }
            }?.id ?? ""
        }
        func makeEntry(
            _ dir: String,
            name: String,
            git: Bool,
            source: String,
            branch: String = "",
            remote: String = "",
            agent: String = "",
            usedAtMs: Int64 = 0
        ) -> Bonfire_V1_FolderEntry {
            .with {
                $0.path = dir
                $0.name = name
                $0.git = git
                $0.source = source
                $0.branch = branch
                $0.remote = remote
                $0.agent = agent
                $0.usedAtMs = usedAtMs
                $0.projectID = projectId(for: dir)
            }
        }

        let trimmedPath = path.trimmingCharacters(in: .whitespaces)
        if !trimmedPath.isEmpty {
            let expanded = trimmedPath == "~" ? home : (trimmedPath.hasPrefix("~/") ? home + String(trimmedPath.dropFirst(1)) : trimmedPath)
            let baseDir = expanded.hasSuffix("/") ? (expanded.count > 1 ? String(expanded.dropLast()) : "/") : (URL(fileURLWithPath: expanded).deletingLastPathComponent().path)
            let prefix = expanded.hasSuffix("/") ? "" : URL(fileURLWithPath: expanded).lastPathComponent
            let children: [Bonfire_V1_FolderEntry] = [
                makeEntry("/home/me/bonfire", name: "bonfire", git: true, source: "child", branch: "main", remote: "github.com/me/bonfire"),
                makeEntry("/home/me/bonfire-wt", name: "bonfire-wt", git: true, source: "child", branch: "feat/add-project", remote: "github.com/me/bonfire"),
                makeEntry("/home/me/notes", name: "notes", git: false, source: "child"),
                makeEntry("/home/me/payments-api", name: "payments-api", git: true, source: "child", branch: "fix/migrate", remote: "github.com/me/payments-api"),
                makeEntry("/home/me/tidepool", name: "tidepool", git: true, source: "child", branch: "main", remote: "github.com/me/tidepool"),
            ].filter { prefix.isEmpty || $0.name.lowercased().hasPrefix(prefix.lowercased()) }
            return .with {
                $0.dir = baseDir
                $0.home = home
                $0.folders = Array(children.prefix(Int(max(1, limit))))
                $0.more = false
            }
        }

        var suggestions: [Bonfire_V1_FolderEntry] = [
            makeEntry("/home/me/bonfire", name: "bonfire", git: true, source: "running", branch: "main", remote: "github.com/me/bonfire", agent: "claude"),
            makeEntry("/home/me/payments-api", name: "payments-api", git: true, source: "running", branch: "fix/migrate", remote: "github.com/me/payments-api", agent: "codex"),
            makeEntry("/home/me/bonfire-wt", name: "bonfire-wt", git: true, source: "workspace", branch: "feat/add-project", remote: "github.com/me/bonfire"),
            makeEntry("/home/me/notes", name: "notes", git: false, source: "workspace"),
            makeEntry("/home/me/tidepool", name: "tidepool", git: true, source: "recent", branch: "main", remote: "github.com/me/tidepool", usedAtMs: nowMs() - 180_000),
            makeEntry("/home/me/code/ledger-tools", name: "ledger-tools", git: true, source: "scan", branch: "main", remote: "github.com/me/ledger-tools"),
        ]
        if machineId == "my-pc" {
            suggestions = [
                makeEntry("/home/me/gateway", name: "gateway", git: true, source: "running", branch: "main", remote: "github.com/me/gateway", agent: "claude"),
                makeEntry("/home/me/game-client", name: "game-client", git: true, source: "recent", branch: "main", remote: "github.com/me/game-client", usedAtMs: nowMs() - 360_000),
                makeEntry("/home/me/notes", name: "notes", git: false, source: "scan"),
            ]
        }
        let q = query.trimmingCharacters(in: .whitespaces)
        if !q.isEmpty {
            suggestions = suggestions.filter { $0.path.localizedCaseInsensitiveContains(q) || $0.name.localizedCaseInsensitiveContains(q) }
        }
        return .with {
            $0.home = home
            $0.folders = Array(suggestions.prefix(Int(max(1, limit))))
            $0.more = false
        }
    }

    static func addProject(_ fleet: inout Fleet, machineId: String, envId: String, dir: String) -> HubProject {
        let cleanDir = dir.count > 1 && (dir.hasSuffix("/") || dir.hasSuffix("\\")) ? String(dir.dropLast()) : dir
        if let existing = fleet.projects.values.first(where: { p in
            p.locations.contains { $0.machineID == machineId && $0.envID == envId && $0.dir == cleanDir }
        }) {
            return existing
        }
        let name = cleanDir.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? cleanDir
        let id = "proj-demo-\(UUID().uuidString.prefix(8).lowercased())"
        let remote = (cleanDir.hasSuffix("notes") || !cleanDir.hasPrefix("/")) ? "" : "github.com/me/\(name)"
        let proj = HubProject.with {
            $0.id = id
            $0.name = name
            $0.keys = ["dir:\(machineId):\(envId):\(cleanDir)"]
            $0.locations = [.with { $0.machineID = machineId; $0.envID = envId; $0.dir = cleanDir }]
            $0.createdAtMs = nowMs()
            $0.rev = 1
            $0.remote = remote
        }
        fleet.projects[id] = proj
        rehomeSessions(&fleet, machineId: machineId, envId: envId)
        return proj
    }

    @discardableResult
    static func removeProject(_ fleet: inout Fleet, projectId: String) -> HubProject? {
        ProjectRemoval.applyRemoval(&fleet, projectId: projectId)
    }

    static func restoreProject(_ fleet: inout Fleet, project: HubProject) {
        fleet.projects[project.id] = project
        for loc in project.locations {
            rehomeSessions(&fleet, machineId: loc.machineID, envId: loc.envID)
        }
    }

    private static func rehomeSessions(_ fleet: inout Fleet, machineId: String, envId: String) {
        for (k, var s) in fleet.sessions where !s.isFireKeeper && s.ref.machineID == machineId && s.ref.envID == envId {
            s.projectID = ProjectRemoval.deepestProjectId(
                in: fleet.projects,
                machineId: machineId,
                envId: envId,
                cwd: s.cwd
            )
            fleet.sessions[k] = s
        }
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
