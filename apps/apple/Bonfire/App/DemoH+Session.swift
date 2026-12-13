#if DEBUG
import Foundation

// Rich session-level demo fixtures for Layout H screenshots & unit tests (BONFIRE_DEMO=1).
// Placeholder names only (CLAUDE.md): my-mac, my-pc, /home/me/...

extension DemoFleet {
    static func augmentSessionDemo(_ f: inout Fleet, now: Int64) {
        let min: Int64 = 60_000
        func ref(_ id: String, _ machine: String = "my-mac") -> SessionRef {
            .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = "claude:\(id)" }
        }
        func workerRef(_ id: String, agent: String = "codex") -> SessionRef {
            .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "\(agent):\(id)" }
        }

        let kq = ref("kq")

        // Enrich l22 (#22 日股题型) with named todos & edit stats so Leader inspector is rich.
        if var l22 = f.sessions[ref("l22").key] {
            l22.editedFiles = 4
            l22.linesAdded = 312
            l22.linesRemoved = 40
            l22.todos = [
                .with { $0.id = "1"; $0.text = "确认日股题型字段 schema"; $0.status = .done },
                .with { $0.id = "2"; $0.text = "实现 parser/jp.go 四类题型转换"; $0.status = .done },
                .with { $0.id = "3"; $0.text = "补齐 22 条日股边界单测并过 CI"; $0.status = .inProgress },
                .with { $0.id = "4"; $0.text = "更新题库 README 与示例"; $0.status = .pending },
            ]
            f.sessions[ref("l22").key] = l22
        }

        // Add a second working Leader (#24 导入校验) + one unseen Leader (#25 导出 JSON) + a second finished Leader (#20).
        // Combined with l22 (waiting), l23 (working), l21 (finished):
        // Smith kq has 4 running Leaders (1 waiting, 2 working, 1 unseen) + 2 finished Leaders.
        let l24 = ref("l24")
        f.sessions[l24.key] = .with {
            $0.ref = l24
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Validate quiz CSV import"
            $0.cwd = "/home/me/quiz-plugin"
            $0.workspaceName = "quiz-plugin"
            $0.projectID = "proj-quiz"
            $0.role = .leader
            $0.parent = kq
            $0.state = .working
            $0.attention = .running
            $0.hostStatus = .working
            $0.emoji = "📥"
            $0.updatedAtMs = now - 16 * min
            $0.turnStartedAtMs = now - 16 * min
            $0.seenAtMs = now - 40 * min
            $0.brief = .with { $0.goal = "#24 导入校验"; $0.now = "在测 Excel 日期列边界用例"; $0.source = .digest }
            $0.team = .with { $0.workers = 1; $0.working = 1 }
            $0.editedFiles = 2
            $0.linesAdded = 94
            $0.linesRemoved = 11
            $0.todos = [
                .with { $0.id = "1"; $0.text = "补 Excel 序列号日期转换"; $0.status = .done },
                .with { $0.id = "2"; $0.text = "跑 import_test 表格用例"; $0.status = .inProgress },
            ]
        }

        let l25 = ref("l25")
        f.sessions[l25.key] = .with {
            $0.ref = l25
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Export JSON v2 schema"
            $0.cwd = "/home/me/quiz-plugin"
            $0.workspaceName = "quiz-plugin"
            $0.projectID = "proj-quiz"
            $0.role = .leader
            $0.parent = kq
            $0.state = .unread
            $0.attention = .new
            $0.hostStatus = .idle
            $0.emoji = "📦"
            $0.updatedAtMs = now - 35 * min
            $0.lastTurnEndedAtMs = now - 35 * min
            $0.seenAtMs = now - 80 * min
            $0.brief = .with {
                $0.goal = "#25 导出 JSON"
                $0.now = "已对齐 v2 schema，待你确认合入"
                $0.outcome = "新增 v2 导出命令与 golden tests，全过"
                $0.source = .digest
            }
            $0.editedFiles = 3
            $0.linesAdded = 148
            $0.linesRemoved = 19
        }

        let l20 = ref("l20")
        f.sessions[l20.key] = .with {
            $0.ref = l20
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "Compress question images"
            $0.cwd = "/home/me/quiz-plugin"
            $0.workspaceName = "quiz-plugin"
            $0.projectID = "proj-quiz"
            $0.role = .leader
            $0.parent = kq
            $0.state = .offline
            $0.attention = .archived
            $0.hostStatus = .notRunning
            $0.emoji = "🖼️"
            $0.updatedAtMs = now - 420 * min
            $0.lastTurnEndedAtMs = now - 420 * min
            $0.doneAtMs = now - 420 * min
            $0.seenAtMs = now - 400 * min
            $0.brief = .with {
                $0.goal = "#20 题图压缩"
                $0.now = "已归档"
                $0.outcome = "改成 WebP 转码，包体积降了 62%"
                $0.source = .digest
            }
        }

        // Update kq brief/team/edit totals.
        if var smith = f.sessions[kq.key] {
            smith.editedFiles = 6
            smith.linesAdded = 370
            smith.linesRemoved = 52
            smith.brief = .with {
                $0.goal = "quiz-plugin 总控"
                $0.now = "4 个 Leader 推进中：#22 港股范围待确认，#23/#24 工作中"
                $0.source = .digest
            }
            smith.team = .with {
                $0.leaders = 4
                $0.leadersWorking = 2
                $0.waiting = 1
            }
            f.sessions[kq.key] = smith
        }

        // Give l23 (#23 题库去重) two live Workers so its summary bar reads "2 个 Worker 在跑".
        let l23 = ref("l23")
        let w5 = workerRef("w5", agent: "claude")
        f.sessions[w5.key] = .with {
            $0.ref = w5
            $0.agent = "claude"
            $0.model = "claude-sonnet-4-5"
            $0.title = "fingerprint index"
            $0.cwd = "/home/me/quiz-plugin"
            $0.workspaceName = "quiz-plugin"
            $0.projectID = "proj-quiz"
            $0.role = .worker
            $0.parent = l23
            $0.state = .working
            $0.attention = .team
            $0.hostStatus = .working
            $0.updatedAtMs = now - 11 * min
            $0.turnStartedAtMs = now - 11 * min
            $0.seenAtMs = now - 30 * min
            $0.brief = .with { $0.goal = "写指纹索引"; $0.now = "在实现题干 SimHash 索引"; $0.source = .digest }
        }
        let w6 = workerRef("w6", agent: "codex")
        f.sessions[w6.key] = .with {
            $0.ref = w6
            $0.agent = "codex"
            $0.model = "gpt-5.5-codex"
            $0.title = "dedupe benchmark"
            $0.cwd = "/home/me/quiz-plugin"
            $0.workspaceName = "quiz-plugin"
            $0.projectID = "proj-quiz"
            $0.role = .worker
            $0.parent = l23
            $0.state = .working
            $0.attention = .team
            $0.hostStatus = .working
            $0.updatedAtMs = now - 7 * min
            $0.turnStartedAtMs = now - 7 * min
            $0.seenAtMs = now - 25 * min
            $0.brief = .with { $0.goal = "跑基准对比"; $0.now = "跑 5 万道题去重基准耗时"; $0.source = .digest }
        }

        // Live worker under l24.
        let w7 = workerRef("w7", agent: "claude")
        f.sessions[w7.key] = .with {
            $0.ref = w7
            $0.agent = "claude"
            $0.model = "claude-sonnet-4-5"
            $0.title = "excel date fixtures"
            $0.cwd = "/home/me/quiz-plugin"
            $0.workspaceName = "quiz-plugin"
            $0.projectID = "proj-quiz"
            $0.role = .worker
            $0.parent = l24
            $0.state = .working
            $0.attention = .team
            $0.hostStatus = .working
            $0.updatedAtMs = now - 9 * min
            $0.turnStartedAtMs = now - 9 * min
            $0.brief = .with { $0.goal = "测日期边界"; $0.now = "写 1900 闰年边界 fixture"; $0.source = .digest }
        }

        // Enrich task-qz-1 with acceptance criteria & timestamps matching Smith dispatch history.
        f.tasks["task-qz-1"] = .with {
            $0.id = "task-qz-1"
            $0.projectID = "proj-quiz"
            $0.goal = "#22 日股题型接入与范围确认"
            $0.state = .waiting
            $0.leaderSessionID = ref("l22").key
            $0.dir = "/home/me/quiz-plugin/.worktrees/jp-quiz"
            $0.createdAtMs = now - 118 * min
            $0.updatedAtMs = now - 4 * min
            $0.rev = 4
            $0.acceptance = .with {
                $0.criteria = [
                    .with { $0.text = "支持四位代码与 REITs 日股题型解析"; $0.met = true },
                    .with { $0.text = "港股兼容范围经用户拍板后再确定是否单开"; $0.met = false },
                    .with { $0.text = "parser/jp_test.go 覆盖率 >= 90% 且 CI 绿灯"; $0.met = true },
                ]
                $0.tools = ["go test", "golangci-lint"]
            }
        }
        f.tasks["task-qz-2"] = .with {
            $0.id = "task-qz-2"
            $0.projectID = "proj-quiz"
            $0.goal = "#23 题库 SimHash 去重与基准"
            $0.state = .working
            $0.leaderSessionID = l23.key
            $0.dir = "/home/me/quiz-plugin"
            $0.createdAtMs = now - 74 * min
            $0.updatedAtMs = now - 7 * min
            $0.rev = 2
            $0.acceptance = .with {
                $0.criteria = [
                    .with { $0.text = "5 万题规模去重耗时 < 300ms"; $0.met = true },
                    .with { $0.text = "误杀率低于 0.5%"; $0.met = false },
                ]
                $0.tools = ["go test -bench=."]
            }
        }
        f.tasks["task-qz-4"] = .with {
            $0.id = "task-qz-4"
            $0.projectID = "proj-quiz"
            $0.goal = "#24 导入校验与 Excel 日期边界"
            $0.state = .working
            $0.leaderSessionID = l24.key
            $0.dir = "/home/me/quiz-plugin"
            $0.createdAtMs = now - 72 * min
            $0.updatedAtMs = now - 16 * min
            $0.rev = 1
        }
        f.tasks["task-qz-5"] = .with {
            $0.id = "task-qz-5"
            $0.projectID = "proj-quiz"
            $0.goal = "#25 导出 JSON v2 schema 对齐"
            $0.state = .review
            $0.leaderSessionID = l25.key
            $0.dir = "/home/me/quiz-plugin"
            $0.createdAtMs = now - 176 * min
            $0.updatedAtMs = now - 35 * min
            $0.rev = 3
        }
        f.tasks["task-qz-21"] = .with {
            $0.id = "task-qz-21"
            $0.projectID = "proj-quiz"
            $0.goal = "#21 选择题解析"
            $0.state = .done
            $0.leaderSessionID = ref("l21").key
            $0.createdAtMs = now - 355 * min
            $0.updatedAtMs = now - 300 * min
            $0.rev = 5
        }
        f.tasks["task-qz-20"] = .with {
            $0.id = "task-qz-20"
            $0.projectID = "proj-quiz"
            $0.goal = "#20 题图压缩"
            $0.state = .done
            $0.leaderSessionID = l20.key
            $0.createdAtMs = now - 475 * min
            $0.updatedAtMs = now - 420 * min
            $0.rev = 4
        }
    }

    static func sessionTurns(_ key: String, now: Int64 = nowMs()) -> [Turn]? {
        let min: Int64 = 60_000
        func makeTurn(
            _ id: String,
            seq: UInt64,
            prompt: String,
            answer: String,
            digest: String,
            at: Int64,
            took: Int64 = 4,
            running: Bool = false,
            team: Bool = false,
            edits: [(String, UInt32, UInt32)] = []
        ) -> Turn {
            .with {
                $0.turnID = id
                $0.seqFrom = seq
                $0.seqTo = seq + 9
                $0.prompt = prompt
                $0.answer = answer
                $0.digest = digest
                $0.fromTeam = team
                $0.state = running ? .running : .done
                $0.startedAtMs = now - at * min
                $0.endedAtMs = running ? 0 : now - (at - took) * min
                $0.edits = edits.map { path, add, rem in
                    .with { $0.path = path; $0.linesAdded = add; $0.linesRemoved = rem }
                }
                if !edits.isEmpty {
                    $0.steps = [
                        .with {
                            $0.kind = .tools
                            $0.count = UInt32(edits.count + 2)
                            $0.seqFrom = seq + 1
                            $0.seqTo = seq + 4
                            $0.tools = [
                                .with { $0.kind = .read; $0.count = 2 },
                                .with { $0.kind = .edit; $0.count = UInt32(edits.count) },
                            ]
                        },
                        .with { $0.kind = .text; $0.text = answer; $0.seqFrom = seq + 5; $0.seqTo = seq + 5 },
                    ]
                }
            }
        }

        // Phone v7 multi-Leader task: auth-l1 (方案和实现), auth-l2 (审每个 diff), and Worker auth-w1 (写迁移脚本).
        if key.hasSuffix("claude:auth-l1") {
            let w1 = SessionRef(key: "my-mac/native/codex:auth-w1")
            let w2 = SessionRef(key: "my-mac/native/claude:auth-w2")
            let w3 = SessionRef(key: "my-mac/native/codex:auth-w3")
            let w4 = SessionRef(key: "my-mac/native/claude:auth-w4")
            return [
                .with {
                    $0.turnID = "auth-l1-t1"
                    $0.seqFrom = 10
                    $0.seqTo = 24
                    $0.prompt = "把 auth 会话层换成短期 token。先出方案，改动拆给 Worker，合并前每个 diff 你先看一遍。"
                    $0.answer = "方案分三块：新增 `token.go`，refresh token 存新表，旧表迁过去再删除。拆成四件交给 Worker。"
                    $0.state = .done
                    $0.startedAtMs = now - 2 * min
                    $0.endedAtMs = now - 55_000
                    $0.launchedWorkers = [w1, w2, w3, w4]
                    $0.edits = [
                        .with { $0.path = "/home/me/acme-api/internal/auth/token.go"; $0.linesAdded = 184; $0.linesRemoved = 42 },
                        .with { $0.path = "/home/me/acme-api/internal/auth/store.go"; $0.linesAdded = 56; $0.linesRemoved = 26 },
                    ]
                    $0.steps = [
                        .with {
                            $0.kind = .tools
                            $0.count = 9
                            $0.seqFrom = 11
                            $0.seqTo = 19
                            $0.tools = [
                                .with { $0.kind = .read; $0.count = 4 },
                                .with { $0.kind = .run; $0.count = 5 },
                            ]
                        },
                        .with {
                            $0.kind = .text
                            $0.text = "方案分三块：新增 `token.go`，refresh token 存新表，旧表迁过去再删除。拆成四件交给 Worker。"
                            $0.seqFrom = 20
                            $0.seqTo = 20
                        },
                    ]
                },
            ]
        }

        if key.hasSuffix("codex:auth-l2") {
            return [
                makeTurn(
                    "auth-l2-t1", seq: 10,
                    prompt: "帮我盯着 auth 改动，合并前每个 diff 看一遍边界和并发安全",
                    answer: "已看完 `token.go` 的签名和过期校验，等迁移脚本和测试跑完再一起核对最终 diff。",
                    digest: "已审 token.go，待看迁移脚本",
                    at: 4, took: 2
                ),
            ]
        }

        if key.hasSuffix("codex:auth-w1") {
            return [
                .with {
                    $0.turnID = "auth-w1-t1"
                    $0.seqFrom = 10
                    $0.seqTo = 20
                    $0.prompt = "把 sessions_legacy 的数据迁到 refresh_tokens，迁完删除旧表"
                    $0.answer = "迁移脚本写好了，1 万行样本跑过，条数对得上。最后一步删除 `sessions_legacy`。"
                    $0.fromTeam = true
                    $0.state = .done
                    $0.startedAtMs = now - 90_000
                    $0.endedAtMs = now - 18_000
                    $0.steps = [
                        .with {
                            $0.kind = .tools
                            $0.count = 4
                            $0.seqFrom = 11
                            $0.seqTo = 14
                            $0.tools = [
                                .with { $0.kind = .read; $0.count = 2 },
                                .with { $0.kind = .edit; $0.count = 1 },
                                .with { $0.kind = .run; $0.count = 1 },
                            ]
                        },
                        .with {
                            $0.kind = .text
                            $0.text = "迁移脚本写好了，1 万行样本跑过，条数对得上。最后一步删除 `sessions_legacy`。"
                            $0.seqFrom = 15
                            $0.seqTo = 15
                        },
                    ]
                },
            ]
        }

        if key.hasSuffix("claude:auth-w2") {
            return [
                .with {
                    $0.turnID = "auth-w2-t1"
                    $0.seqFrom = 10
                    $0.seqTo = 17
                    $0.prompt = "跑 auth 单元测试并核对 token 过期与刷新边界"
                    $0.fromTeam = true
                    $0.state = .running
                    $0.startedAtMs = now - 41_000
                    $0.steps = [
                        .with {
                            $0.kind = .tools
                            $0.count = 7
                            $0.seqFrom = 11
                            $0.seqTo = 17
                            $0.tools = [
                                .with { $0.kind = .read; $0.count = 3 },
                                .with { $0.kind = .run; $0.count = 4 },
                            ]
                        },
                    ]
                },
            ]
        }

        if key.hasSuffix("codex:auth-w3") {
            return [
                .with {
                    $0.turnID = "auth-w3-t1"
                    $0.seqFrom = 10
                    $0.seqTo = 13
                    $0.prompt = "跑 golangci-lint 并修复 auth 包内告警"
                    $0.fromTeam = true
                    $0.state = .running
                    $0.startedAtMs = now - 65_000
                    $0.steps = [
                        .with {
                            $0.kind = .tools
                            $0.count = 3
                            $0.seqFrom = 11
                            $0.seqTo = 13
                            $0.tools = [
                                .with { $0.kind = .edit; $0.count = 1 },
                                .with { $0.kind = .run; $0.count = 2 },
                            ]
                        },
                    ]
                },
            ]
        }

        if key.hasSuffix("claude:auth-w4") {
            return [
                .with {
                    $0.turnID = "auth-w4-t1"
                    $0.seqFrom = 10
                    $0.seqTo = 16
                    $0.prompt = "新增 refresh_tokens 建表 migration 并跑通本地校验"
                    $0.answer = "refresh_tokens 建表 migration 已落盘并跑通本地检查。"
                    $0.fromTeam = true
                    $0.state = .done
                    $0.startedAtMs = now - 7 * min
                    $0.endedAtMs = now - 5 * min
                    $0.steps = [
                        .with {
                            $0.kind = .tools
                            $0.count = 6
                            $0.seqFrom = 11
                            $0.seqTo = 16
                            $0.tools = [
                                .with { $0.kind = .read; $0.count = 2 },
                                .with { $0.kind = .edit; $0.count = 2 },
                                .with { $0.kind = .run; $0.count = 2 },
                            ]
                        },
                    ]
                },
            ]
        }

        // Smith for quiz-plugin (`claude:kq`): turns timed so Leaders #20, #21, #25, #22, #23/#24 sit after each dispatch turn.
        if key.hasSuffix("claude:kq") {
            return [
                makeTurn(
                    "kq-t1", seq: 100,
                    prompt: "先做 #20 题图压缩和 #21 选择题解析，尽量不打断现有导入脚本",
                    answer: "好，我拆成两条任务分别给 Leader 去写，各自隔离在独立 worktree。",
                    digest: "派工 #20 题图压缩、#21 选择题解析",
                    at: 480, took: 130,
                    edits: [("/home/me/quiz-plugin/docs/roadmap.md", 18, 4)]
                ),
                makeTurn(
                    "kq-t2", seq: 200,
                    prompt: "#25 JSON v2 导出格式对齐也安排一下，先别动旧 v1 字段",
                    answer: "已派给 Leader「#25 导出 JSON」处理，跑通后会带 golden tests 给你审。",
                    digest: "派工 #25 导出 JSON，保持 v1 兼容",
                    at: 180, took: 10
                ),
                makeTurn(
                    "kq-t3", seq: 300,
                    prompt: "今天重点开 #22 日股题型；顺便看看 #23 去重和 #24 导入校验",
                    answer: "三个 Leader 都已拉起：#22 正带 4 个 Worker 拆日股题，#23/#24 并行推进。",
                    digest: "拉起 #22 日股题型、#23 题库去重、#24 导入校验",
                    at: 120, took: 55,
                    edits: [("/home/me/quiz-plugin/schema/types.json", 42, 8)]
                ),
                makeTurn(
                    "kq-t4", seq: 400,
                    prompt: "Leader「#22 日股题型」求助：Worker「查兼容」问要不要连港股一起支持？",
                    answer: "这类产品范围交给用户决定比较好，已转到「#22 日股题型」卡片，待回答。",
                    digest: "#22 港股兼容范围已转你拍板",
                    at: 12, took: 2, team: true
                ),
            ]
        }

        // Leader #22: keep DemoFleet.turns structure and add file edits so Inspector改动 is populated.
        if key.hasSuffix("claude:l22") {
            var base = DemoFleet.turns(key, now: now)
            if base.count >= 4 {
                base[0].edits = [
                    .with { $0.path = "/home/me/quiz-plugin/parser/jp.go"; $0.linesAdded = 186; $0.linesRemoved = 18 },
                    .with { $0.path = "/home/me/quiz-plugin/parser/reit.go"; $0.linesAdded = 84; $0.linesRemoved = 6 },
                ]
                base[1].edits = [
                    .with { $0.path = "/home/me/quiz-plugin/parser/jp_test.go"; $0.linesAdded = 42; $0.linesRemoved = 4 },
                ]
                base[3].edits = [
                    .with { $0.path = "/home/me/quiz-plugin/README.md"; $0.linesAdded = 14; $0.linesRemoved = 12 },
                ]
            }
            return base
        }

        // Leader #23: working with 2 Workers.
        if key.hasSuffix("claude:l23") {
            return [
                makeTurn(
                    "l23-t1", seq: 100,
                    prompt: "Keeper 开的任务：做 #23 题库去重，先把 SimHash 和 MinHash 耗时对比出来",
                    answer: "拆成两个 Worker：「写指纹索引」和「跑基准对比」。",
                    digest: "拆成 2 个 Worker 写索引与基准对比",
                    at: 70, took: 4, team: true
                ),
                makeTurn(
                    "l23-t2", seq: 120,
                    prompt: "进度如何？5 万题以内稳不稳定？",
                    answer: "",
                    digest: "",
                    at: 25, took: 0, running: true
                ),
            ]
        }

        // Read-only Worker #w4 under l22 (needsYou, pending card i-esc).
        if key.hasSuffix("codex:w4") {
            var waitingTurn = makeTurn(
                "w4-t2", seq: 20,
                prompt: "顺便核一下港股代码的 5 位数字和日股 4 位+字母混合规则要不要兼容",
                answer: "日股已经改成兼容东证新字母尾缀（比如 `130A`），港股 5 位前导零写法和现有校验有冲突，范围待确认。",
                digest: "",
                at: 15, took: 1, running: true, team: true
            )
            waitingTurn.activityKind = .other
            waitingTurn.activity = "等待回答：港股兼容范围"
            return [
                makeTurn(
                    "w4-t1", seq: 10,
                    prompt: "Leader 开的任务：查日股题型解析器的 CI 与符号兼容性",
                    answer: "CI 镜像里原本缺 `tzdata`，补完时区表后日股开闭市测试全过了。",
                    digest: "补完 tzdata，日股 CI 用例已全过",
                    at: 42, took: 5, team: true,
                    edits: [("/home/me/quiz-plugin/.github/workflows/ci.yml", 6, 2)]
                ),
                waitingTurn,
            ]
        }

        // Working Worker #w1 under l22 (parser/jp.go).
        if key.hasSuffix("claude:w1") {
            return [
                makeTurn(
                    "w1-t1", seq: 10,
                    prompt: "Leader 开的任务：写 parser/jp.go 四类日股题型解析",
                    answer: "已完成前两种证券代码与 ETF 配对，正在写第 3 种信用交易拆股逻辑。",
                    digest: "",
                    at: 12, took: 0, running: true, team: true,
                    edits: [("/home/me/quiz-plugin/parser/jp.go", 186, 18)]
                ),
            ]
        }

        return askPreviewSessionTurns(key, now: now)
            ?? worktreeSessionTurns(key, now: now)
            ?? troubleSessionTurns(key, now: now)
            ?? headlessMoveSessionTurns(key, now: now)
    }

    static func changes(_ key: String) -> Bonfire_V1_ChangeList {
        let jpDiff = """
        @@ -42,8 +42,16 @@ func ParseJapaneseTicker(raw string) (Ticker, error) {
        -    if len(raw) != 4 {
        -        return Ticker{}, ErrInvalidCode
        +    code := strings.ToUpper(strings.TrimSpace(raw))
        +    if !jpTickerPattern.MatchString(code) {
        +        return Ticker{}, fmt.Errorf("%w: %s", ErrInvalidCode, raw)
             }
        -    return Ticker{Market: MarketTSE, Code: raw}, nil
        +    kind := KindEquity
        +    if strings.HasSuffix(code, "R") {
        +        kind = KindREIT
        +    }
        +    return Ticker{Market: MarketTSE, Code: code, Kind: kind}, nil
         }
        """

        let jpTestDiff = """
        @@ -18,4 +18,12 @@ func TestParseJapaneseTicker(t *testing.T) {
             assertValid(t, "7203", KindEquity)
        +    assertValid(t, "130A", KindEquity)
        +    assertValid(t, "8951", KindEquity)
        +    assertInvalid(t, "HK00700")
         }
        """

        let readmeDiff = """
        @@ -112,4 +112,8 @@
         ## 支持市场
        -- 美股、A 股、港股基础代码
        +- 美股、A 股、日股（东证数字 + 字母尾缀）
        +- REITs 与 ETF 题型映射表见 docs/jp-types.md
        """

        if key.hasSuffix("claude:l22") || key.hasSuffix("claude:kq") || key.hasSuffix("claude:w1") || key.hasSuffix("codex:w4") {
            return .with {
                $0.files = [
                    .with {
                        $0.path = "parser/jp.go"
                        $0.status = "modified"
                        $0.linesAdded = 186
                        $0.linesRemoved = 18
                        $0.diff = jpDiff
                    },
                    .with {
                        $0.path = "parser/jp_test.go"
                        $0.status = "modified"
                        $0.linesAdded = 42
                        $0.linesRemoved = 4
                        $0.diff = jpTestDiff
                    },
                    .with {
                        $0.path = "parser/reit.go"
                        $0.status = "added"
                        $0.linesAdded = 84
                        $0.linesRemoved = 0
                        $0.diff = "@@ -0,0 +1,6 @@\n+package parser\n+\n+const KindREIT = \"reit\"\n+func IsREITCode(code string) bool { return len(code) == 4 && code[0] == '8' }\n"
                    },
                    .with {
                        $0.path = "README.md"
                        $0.status = "modified"
                        $0.linesAdded = 14
                        $0.linesRemoved = 12
                        $0.diff = readmeDiff
                    },
                ]
            }
        }

        if key.hasSuffix("claude:l23") {
            return .with {
                $0.files = [
                    .with {
                        $0.path = "dedupe/simhash.go"
                        $0.status = "added"
                        $0.linesAdded = 58
                        $0.linesRemoved = 0
                        $0.diff = "@@ -0,0 +1,5 @@\n+package dedupe\n+\n+func Fingerprint(stem string) uint64 {\n+    return simHash64(normalizeStem(stem))\n+}\n"
                    },
                    .with {
                        $0.path = "dedupe/simhash_test.go"
                        $0.status = "modified"
                        $0.linesAdded = 21
                        $0.linesRemoved = 12
                        $0.diff = "@@ -10,3 +10,5 @@\n+func Benchmark50k(b *testing.B) {\n+    runBench(b, 50_000)\n+}\n"
                    },
                ]
            }
        }

        return .with {
            $0.files = [
                .with {
                    $0.path = "export/csv.go"
                    $0.status = "modified"
                    $0.linesAdded = 48
                    $0.linesRemoved = 9
                    $0.diff = "@@ -22,4 +22,7 @@\n-    rows := loadUsersOneByOne(ids)\n+    rows := loadUsersBatch(ids, page, pageSize)\n"
                },
            ]
        }
    }
}
#endif
