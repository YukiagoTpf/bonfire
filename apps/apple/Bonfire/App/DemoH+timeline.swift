#if DEBUG
import Foundation

// Demo transcripts and raw items for Layout H timeline rendering verification
// (`BONFIRE_DEMO=1`). Kept in a separate file so existing
// session/home demo scenarios remain intact.

extension DemoFleet {
    static func timelineTurns(_ key: String, now: Int64 = nowMs()) -> [Turn]? {
        if key.hasSuffix("claude:lt") { return timelineRunningTurn(now: now) }
        if key.hasSuffix("claude:seen1") { return timelineFinishedTurn(now: now) }
        if key.hasSuffix("claude:seen2") { return timelineFailedTurn(now: now) }
        if key.hasSuffix("claude:blog") { return timelineLongCodeTurn(now: now) }
        if key.hasSuffix("claude:lh") { return timelineStreamingCodeTurn(now: now) }
        return nil
    }

    static func liveTail(_ key: String) -> String {
        if key.hasSuffix("claude:lh") { return streamingCodeLiveTail }
        return ""
    }

    static func items(_ key: String, now: Int64 = nowMs()) -> [UInt64: Item] {
        var map: [UInt64: Item] = [:]
        let built: [Item]
        if key.hasSuffix("claude:lt") {
            built = runningItems(now: now)
        } else if key.hasSuffix("claude:seen1") {
            built = finishedItems(now: now)
        } else if key.hasSuffix("claude:seen2") {
            built = failedItems(now: now)
        } else if key.hasSuffix("claude:blog") {
            built = longCodeItems(now: now)
        } else if key.hasSuffix("claude:lh") {
            built = streamingCodeItems(now: now)
        } else if key.hasSuffix(fireKeeperSessionID) {
            built = fireKeeperTurn5Items(now: now)
        } else {
            return [:]
        }
        for item in built { map[item.seq] = item }
        return map
    }

    // MARK: - Turns

    private static func timelineRunningTurn(now: Int64) -> [Turn] {
        [Turn.with {
            $0.turnID = "tl-running"
            $0.seqFrom = 100
            $0.seqTo = 107
            $0.prompt = "把 hub 的 session items 分页测通并跑一遍单测"
            $0.state = .running
            $0.startedAtMs = now - 75_000
            $0.activityKind = .run
            $0.activity = "go test -race ./internal/hub/..."
            $0.activitySinceMs = now - 12_000
        }]
    }

    private static func timelineFinishedTurn(now: Int64) -> [Turn] {
        let min: Int64 = 60_000
        return [Turn.with {
            $0.turnID = "tl-finished"
            $0.seqFrom = 200
            $0.seqTo = 229
            $0.prompt = "按新渲染规范整理 iOS 时间线和改动汇总"
            $0.state = .done
            $0.startedAtMs = now - 25 * min
            $0.endedAtMs = now - 25 * min + 130_000
        }]
    }

    private static func timelineFailedTurn(now: Int64) -> [Turn] {
        let min: Int64 = 60_000
        let interrupted = Turn.with {
            $0.turnID = "tl-interrupted"
            $0.seqFrom = 250
            $0.seqTo = 252
            $0.prompt = "核对昨天凌晨的通道流水"
            $0.answer = "已拉取前 300 条记录，正在核对小数位误差…"
            $0.state = .interrupted
            $0.startedAtMs = now - 65 * min
            $0.endedAtMs = now - 64 * min
        }
        let failed = Turn.with {
            $0.turnID = "tl-failed"
            $0.seqFrom = 300
            $0.seqTo = 307
            $0.prompt = "重跑对账脚本校验第 402 批"
            $0.state = .done
            $0.startedAtMs = now - 18 * min
            $0.endedAtMs = now - 17 * min + 18_000
        }
        return [interrupted, failed]
    }

    private static func timelineLongCodeTurn(now: Int64) -> [Turn] {
        let min: Int64 = 60_000
        return [Turn.with {
            $0.turnID = "tl-longcode"
            $0.seqFrom = 400
            $0.seqTo = 402
            $0.prompt = "给一篇包含完整 Go 示例和 diff 说明的总结"
            $0.state = .done
            $0.startedAtMs = now - 10 * min
            $0.endedAtMs = now - 10 * min + 16_000
        }]
    }

    private static func timelineStreamingCodeTurn(now: Int64) -> [Turn] {
        [Turn.with {
            $0.turnID = "tl-streaming-code"
            $0.seqFrom = 500
            $0.seqTo = 503
            $0.prompt = "流式输出一段分栏代码检查工具函数"
            $0.state = .running
            $0.startedAtMs = now - 18_000
            $0.activityKind = .unspecified
            $0.activitySinceMs = now - 4_000
        }]
    }

    // MARK: - Item builders

    private static func readPair(useSeq: UInt64, resultSeq: UInt64, path: String, summary: String, output: String, startMs: Int64, durationMs: Int64) -> [Item] {
        let id = "tool-\(useSeq)"
        let use = Item.with {
            $0.seq = useSeq
            $0.kind = .toolUse
            $0.toolUseID = id
            $0.toolName = "Read"
            $0.toolKind = .read
            $0.filePath = path
            $0.toolSummary = summary
            $0.tsMs = startMs
        }
        let res = Item.with {
            $0.seq = resultSeq
            $0.kind = .toolResult
            $0.toolUseID = id
            $0.text = output
            $0.tsMs = startMs + durationMs
        }
        return [use, res]
    }

    private static func searchPair(useSeq: UInt64, resultSeq: UInt64, query: String, output: String, startMs: Int64, durationMs: Int64) -> [Item] {
        let id = "tool-\(useSeq)"
        let use = Item.with {
            $0.seq = useSeq
            $0.kind = .toolUse
            $0.toolUseID = id
            $0.toolName = "Grep"
            $0.toolKind = .search
            $0.toolSummary = query
            $0.tsMs = startMs
        }
        let res = Item.with {
            $0.seq = resultSeq
            $0.kind = .toolResult
            $0.toolUseID = id
            $0.text = output
            $0.tsMs = startMs + durationMs
        }
        return [use, res]
    }

    private static func runPair(useSeq: UInt64, resultSeq: UInt64?, cmd: String, output: String, failed: Bool = false, startMs: Int64, durationMs: Int64) -> [Item] {
        let id = "tool-\(useSeq)"
        let use = Item.with {
            $0.seq = useSeq
            $0.kind = .toolUse
            $0.toolUseID = id
            $0.toolName = "Bash"
            $0.toolKind = .run
            $0.toolSummary = cmd
            $0.toolInput = "{\"command\":\(jsonString(cmd))}"
            $0.tsMs = startMs
        }
        guard let resultSeq else { return [use] }
        let res = Item.with {
            $0.seq = resultSeq
            $0.kind = .toolResult
            $0.toolUseID = id
            $0.text = output
            $0.isError = failed
            $0.tsMs = startMs + durationMs
        }
        return [use, res]
    }

    private static func editPair(useSeq: UInt64, resultSeq: UInt64, path: String, added: UInt32, removed: UInt32, diff: String, startMs: Int64, durationMs: Int64) -> [Item] {
        let id = "tool-\(useSeq)"
        let use = Item.with {
            $0.seq = useSeq
            $0.kind = .toolUse
            $0.toolUseID = id
            $0.toolName = "Edit"
            $0.toolKind = .edit
            $0.filePath = path
            $0.toolSummary = path
            $0.linesAdded = added
            $0.linesRemoved = removed
            $0.diff = diff
            $0.tsMs = startMs
        }
        let res = Item.with {
            $0.seq = resultSeq
            $0.kind = .toolResult
            $0.toolUseID = id
            $0.text = "updated"
            $0.tsMs = startMs + durationMs
        }
        return [use, res]
    }

    private static func jsonString(_ s: String) -> String {
        let data = try? JSONEncoder().encode(s)
        return data.flatMap { String(data: $0, encoding: .utf8) } ?? "\"\""
    }

    // MARK: - Scene item sets

    private static func runningItems(now: Int64) -> [Item] {
        let t0 = now - 75_000
        return readPair(
            useSeq: 100, resultSeq: 101,
            path: "/home/me/bonfire/internal/hub/session_items.go",
            summary: "internal/hub/session_items.go",
            output: "func (h *Hub) sessionItems(from, to uint64) []Item { ... }",
            startMs: t0, durationMs: 1_200
        ) + readPair(
            useSeq: 102, resultSeq: 103,
            path: "/home/me/bonfire/internal/hub/session_items_test.go",
            summary: "internal/hub/session_items_test.go",
            output: "func TestItemsPageBounds(t *testing.T) { ... }",
            startMs: t0 + 1_400, durationMs: 1_100
        ) + [
            Item.with {
                $0.seq = 104
                $0.kind = .text
                $0.role = .assistant
                $0.text = "分页边界在 `seqFrom > seqTo` 时会直接返回空切片；接下来运行完整测试套件验证竞态情况。"
                $0.tsMs = t0 + 3_000
            }
        ] + runPair(
            useSeq: 105, resultSeq: 106,
            cmd: "go test ./internal/hub/... -run TestItemsPage -v",
            output: "=== RUN   TestItemsPageBounds\n--- PASS: TestItemsPageBounds (0.04s)\nPASS\nok  bonfire/internal/hub  0.19s",
            startMs: t0 + 4_000, durationMs: 2_000
        ) + runPair(
            useSeq: 107, resultSeq: nil,
            cmd: "go test -race ./internal/hub/...",
            output: "",
            startMs: now - 12_000, durationMs: 0
        )
    }

    private static func finishedItems(now: Int64) -> [Item] {
        let t0 = now - 25 * 60_000
        let sampleDiff1 = """
        @@ -12,6 +12,9 @@ struct TurnView: View {
        -    let segs = Segment.of(t)
        +    let process = TurnProcess(turn: t, items: items, cwd: cwd, live: live, waiting: waiting)
        +    if running {
        +        ProcessBlocksView(blocks: process.blocks)
        +    }
        """
        let sampleDiff2 = """
        @@ -18,4 +18,7 @@ struct CodeBlock: View {
        -    Text("\\(i + 1)")
        +    let highlighted = SyntaxHighlight.tokenize(code, language: language)
        +    Text(CodeBlockLayout.toggleLabel(totalLines: total, expanded: expanded))
        """
        let sampleDiff3 = """
        @@ -10,3 +10,5 @@ struct Markdown: View {
        -    ForEach(Array(MarkdownBlock.parse(text).enumerated()))
        +    ForEach(splitMarkdownBlocks(text, isFinal: !isStreaming))
        """
        let sampleDiff4 = """
        @@ -1,4 +1,6 @@
        +enum SyntaxHighlight {
        +    static func tokenize(_ code: String, language: String) -> [[HighlightRun]]
        +}
        """
        let sampleDiff5 = """
        @@ -220,2 +220,3 @@
        -  - iOS 旧规则
        +  - iOS 对齐 TurnProcess 批分组与代码块 24 行折起
        """
        return readPair(
            useSeq: 200, resultSeq: 201,
            path: "/home/me/bonfire/apps/apple/Bonfire/UI/TurnView.swift",
            summary: "apps/apple/Bonfire/UI/TurnView.swift",
            output: "struct TurnView<B: View>: View { ... }",
            startMs: t0, durationMs: 1_200
        ) + readPair(
            useSeq: 202, resultSeq: 203,
            path: "/home/me/bonfire/apps/apple/Bonfire/UI/Code.swift",
            summary: "apps/apple/Bonfire/UI/Code.swift",
            output: "struct CodeBlock: View { ... }",
            startMs: t0 + 1_300, durationMs: 1_000
        ) + readPair(
            useSeq: 204, resultSeq: 205,
            path: "/home/me/bonfire/apps/apple/Bonfire/UI/Markdown.swift",
            summary: "apps/apple/Bonfire/UI/Markdown.swift",
            output: "struct Markdown: View { ... }",
            startMs: t0 + 2_400, durationMs: 1_000
        ) + searchPair(
            useSeq: 206, resultSeq: 207,
            query: "TurnProcess",
            output: "Bonfire/Data/TurnProcess.swift:10: struct TurnProcess",
            startMs: t0 + 3_500, durationMs: 1_200
        ) + searchPair(
            useSeq: 208, resultSeq: 209,
            query: "CodeBlock(",
            output: "Bonfire/UI/Markdown.swift:45: CodeBlock(code: s, language: language)",
            startMs: t0 + 4_800, durationMs: 1_000
        ) + [
            Item.with {
                $0.seq = 210
                $0.kind = .thinking
                $0.text = "先把过程渲染统一接入 TurnProcess，把代码块改成 24 行折起与语法着色，并在回答结尾列出 5 个改动文件的可展开 diff。"
                $0.tsMs = t0 + 6_000
            },
            Item.with {
                $0.seq = 211
                $0.kind = .text
                $0.role = .assistant
                $0.text = "摸清结构后，先改造代码块与 Markdown 流式渲染，再把 `TurnView` 切换为基于 `TurnProcess` 的批分组视图。"
                $0.tsMs = t0 + 20_000
            },
        ] + editPair(
            useSeq: 212, resultSeq: 213,
            path: "/home/me/bonfire/apps/apple/Bonfire/UI/TurnView.swift",
            added: 18, removed: 5, diff: sampleDiff1, startMs: t0 + 22_000, durationMs: 2_000
        ) + editPair(
            useSeq: 214, resultSeq: 215,
            path: "/home/me/bonfire/apps/apple/Bonfire/UI/Code.swift",
            added: 10, removed: 1, diff: sampleDiff2, startMs: t0 + 25_000, durationMs: 2_000
        ) + editPair(
            useSeq: 216, resultSeq: 217,
            path: "/home/me/bonfire/apps/apple/Bonfire/UI/Markdown.swift",
            added: 6, removed: 1, diff: sampleDiff3, startMs: t0 + 28_000, durationMs: 1_500
        ) + editPair(
            useSeq: 218, resultSeq: 219,
            path: "/home/me/bonfire/apps/apple/Bonfire/UI/SyntaxHighlight.swift",
            added: 4, removed: 0, diff: sampleDiff4, startMs: t0 + 30_000, durationMs: 1_500
        ) + editPair(
            useSeq: 220, resultSeq: 221,
            path: "/home/me/bonfire/docs/ui-guidelines.md",
            added: 2, removed: 1, diff: sampleDiff5, startMs: t0 + 32_000, durationMs: 1_000
        ) + runPair(
            useSeq: 222, resultSeq: 223,
            cmd: "cd apps/apple && xcodegen generate",
            output: "Created project at apps/apple/Bonfire.xcodeproj",
            startMs: t0 + 34_000, durationMs: 2_000
        ) + runPair(
            useSeq: 224, resultSeq: 225,
            cmd: "swift test --filter TimelineRenderTests",
            output: "Test run with 6 tests passed after 0.08 seconds.",
            startMs: t0 + 37_000, durationMs: 12_000
        ) + [
            Item.with {
                $0.seq = 226
                $0.kind = .toolUse
                $0.toolName = "Agent"
                $0.toolKind = .agent
                $0.toolUseID = "timeline-explore"
                $0.toolInput = #"{"description":"核对分页测试覆盖"}"#
                $0.tsMs = t0 + 28_000
                $0.backgroundTask = .with {
                    $0.kind = "agent"; $0.toolUseID = "timeline-explore"; $0.agentType = "Explore"
                    $0.state = "running"; $0.startedAtMs = t0 + 28_000
                    $0.progress = "正在读分页测试"; $0.toolUses = 13; $0.totalTokens = 90_230
                }
            },
            Item.with {
                $0.seq = 227
                $0.kind = .toolUse
                $0.toolName = "Agent"
                $0.toolKind = .agent
                $0.toolUseID = "timeline-review"
                $0.toolInput = #"{"description":"复核时间线布局"}"#
                $0.tsMs = t0 + 30_000
                $0.backgroundTask = .with {
                    $0.kind = "agent"; $0.toolUseID = "timeline-review"; $0.agentType = "Review"
                    $0.state = "completed"; $0.foreground = true
                    $0.startedAtMs = t0 + 30_000; $0.endedAtMs = t0 + 128_000
                }
            },
            Item.with {
                $0.seq = 228
                $0.kind = .toolResult
                $0.toolUseID = "timeline-review"
                $0.text = "**复核完成**\n\n- 最终回答和附件留在原位。\n- 展开的改动保留逐行差异。"
                $0.tsMs = t0 + 128_000
            },
            Item.with {
                $0.seq = 229
                $0.kind = .text
                $0.role = .assistant
                $0.text = """
                已完成时间线过程展示、代码块高亮与 24 行折起改造，并补全了 5 个改动文件的内联 diff 预览：

                ```swift
                let process = TurnProcess(turn: turn, items: items, cwd: cwd)
                if let changes = process.changes {
                    TurnChangesCard(turnID: turn.turnID, changes: changes)
                }
                ```

                你可以点上方的「已处理」展开全部过程与中间说明，或点下方改动卡里的任意文件查看逐行 diff。
                """
                $0.tsMs = t0 + 129_000
            }
        ]
    }

    private static func failedItems(now: Int64) -> [Item] {
        let min: Int64 = 60_000
        let t0 = now - 65 * min
        let t1 = now - 18 * min
        return [
            Item.with { $0.seq = 250; $0.kind = .unspecified },
            Item.with {
                $0.seq = 251
                $0.kind = .text
                $0.role = .assistant
                $0.text = "已拉取前 300 条记录，正在核对小数位误差…"
                $0.tsMs = t0 + 10_000
            },
            Item.with { $0.seq = 252; $0.kind = .unspecified },
        ] + readPair(
            useSeq: 300, resultSeq: 301,
            path: "/home/me/payments-api/scripts/reconcile.py",
            summary: "scripts/reconcile.py",
            output: "def verify_batch(batch_id: int) -> None: ...",
            startMs: t1, durationMs: 1_200
        ) + readPair(
            useSeq: 302, resultSeq: 303,
            path: "/home/me/payments-api/config/batches.yaml",
            summary: "config/batches.yaml",
            output: "batch_402:\n  expected_total: 1280.00",
            startMs: t1 + 1_500, durationMs: 1_000
        ) + runPair(
            useSeq: 304, resultSeq: 305,
            cmd: "python3 scripts/reconcile.py --batch 402 --strict",
            output: "Traceback (most recent call last):\n  File \"scripts/reconcile.py\", line 84, in verify_batch\n    raise AssertionError(\"balance mismatch on batch #402: expected 1280.00, got 1279.98\")\nAssertionError: balance mismatch on batch #402: expected 1280.00, got 1279.98",
            failed: true,
            startMs: t1 + 3_000, durationMs: 4_000
        ) + [
            Item.with {
                $0.seq = 306
                $0.kind = .notice
                $0.noticeKind = "tool_error"
                $0.isError = true
                $0.text = "对账脚本在第 402 批校验中断，请核对原始结算流水"
                $0.tsMs = t1 + 8_000
            },
            Item.with {
                $0.seq = 307
                $0.kind = .text
                $0.role = .assistant
                $0.text = "第 402 批对账校验失败，差额 `0.02`，失败详情见上方自动展开的运行步骤。"
                $0.tsMs = t1 + 9_000
            },
        ]
    }

    private static func longCodeItems(now: Int64) -> [Item] {
        let t0 = now - 10 * 60_000
        let sampleGo = (1...36).map { i in
            "    fmt.Printf(\"step %02d -> ready=%v\\n\", \(i), state[\(i)] != nil)"
        }.joined(separator: "\n")
        let answer = """
        这是整理好的长代码块（共 44 行，默认第 24 行折起并带底部淡出），以及紧随其后的一段 `diff` 围栏示例：

        ```go
        package worker

        import "fmt"

        // RunBatch dispatches queued jobs in order.
        func RunBatch(state map[int]bool) int {
        \(sampleGo)
            return len(state)
        }
        ```

        对应的精简补丁如下：

        ```diff
        @@ -40,2 +40,3 @@ func RunBatch(state map[int]bool) int {
        -    return 0
        +    // report live active count
        +    return len(state)
        ```
        """
        return readPair(
            useSeq: 400, resultSeq: 401,
            path: "/home/me/blog/posts/go-iter.md",
            summary: "posts/go-iter.md",
            output: "# Go 1.27 iterators draft",
            startMs: t0, durationMs: 1_200
        ) + [
            Item.with {
                $0.seq = 402
                $0.kind = .text
                $0.role = .assistant
                $0.text = answer
                $0.tsMs = t0 + 5_000
            }
        ]
    }

    private static func streamingCodeItems(now: Int64) -> [Item] {
        let t0 = now - 18_000
        return readPair(
            useSeq: 500, resultSeq: 501,
            path: "/home/me/bonfire/apps/apple/Bonfire/UI/LayoutH/HShell.swift",
            summary: "apps/apple/Bonfire/UI/LayoutH/HShell.swift",
            output: "struct HShell: View { ... }",
            startMs: t0, durationMs: 1_200
        ) + readPair(
            useSeq: 502, resultSeq: 503,
            path: "/home/me/bonfire/apps/apple/Bonfire/UI/LayoutH/HPadShell.swift",
            summary: "apps/apple/Bonfire/UI/LayoutH/HPadShell.swift",
            output: "struct HPadShell: View { ... }",
            startMs: t0 + 1_400, durationMs: 1_100
        )
    }

    private static let streamingCodeLiveTail: String = {
        let lines = (1...28).map { i in
            "        items.append(ColumnItem(index: \(i), label: \"column-\(i)\"))"
        }.joined(separator: "\n")
        return """
        正在流式生成分栏检查函数（围栏未闭合时保持完整展示、不提前折起）：

        ```swift
        struct SplitColumnChecker {
            func buildColumns() -> [ColumnItem] {
                var items: [ColumnItem] = []
        \(lines)
                return items
            }
        """
    }()

    private static func fireKeeperTurn5Items(now: Int64) -> [Item] {
        let min: Int64 = 60_000
        let t0 = now - 12 * min
        var items: [Item] = []
        items.append(contentsOf: readPair(useSeq: 500, resultSeq: 501, path: "quiz-plugin/ledger.md", summary: "quiz-plugin/ledger.md", output: "#22 asking about HKEX support", startMs: t0, durationMs: 1_100))
        items.append(contentsOf: readPair(useSeq: 502, resultSeq: 503, path: "bonfire/ledger.md", summary: "bonfire/ledger.md", output: "team page + layout H in progress", startMs: t0 + 1_200, durationMs: 1_000))
        items.append(contentsOf: readPair(useSeq: 504, resultSeq: 505, path: "gateway/cache.md", summary: "gateway/cache.md", output: "cached summary from 20m ago", startMs: t0 + 2_300, durationMs: 1_000))
        items.append(contentsOf: readPair(useSeq: 506, resultSeq: 507, path: "AGENTS.md", summary: "AGENTS.md", output: "rules summary", startMs: t0 + 3_400, durationMs: 1_000))
        items.append(contentsOf: searchPair(useSeq: 508, resultSeq: 509, query: "systemctl restart", output: "gateway/rotate: pending destructive confirmation", startMs: t0 + 4_500, durationMs: 1_200))
        let noteDiff = """
        @@ -3,2 +3,4 @@
        - status: checking
        + status: waiting_user (gateway restart)
        """
        items.append(contentsOf: editPair(useSeq: 511, resultSeq: 512, path: "notes/daily.md", added: 2, removed: 1, diff: noteDiff, startMs: t0 + 6_000, durationMs: 1_500))
        items.append(Item.with {
            $0.seq = 510
            $0.kind = .text
            $0.role = .assistant
            $0.text = "三个 Keeper 都在：\n\n- **quiz-plugin**：#22 日股题型在问港股，#23 题库去重在比对办法\n- **bonfire**：团队页和页签布局都在写\n- **gateway**：换证书的 `systemctl restart` 命令待批准；清旧证书那一步改不回来，我没替你批\n\nAgents 页上有红点的是待处理事项。"
            $0.tsMs = t0 + 20_000
        })
        items.append(Item.with {
            $0.seq = 550
            $0.kind = .notice
            $0.noticeKind = "tool_error"
            $0.isError = true
            $0.text = "读 gateway 的账本超时，用的是 20 分钟前的缓存"
            $0.tsMs = t0 + 25_000
        })
        let present = Set(items.map(\.seq))
        for s in UInt64(500)...UInt64(599) where !present.contains(s) {
            items.append(Item.with { $0.seq = s; $0.kind = .unspecified })
        }
        return items.sorted { $0.seq < $1.seq }
    }
}
#endif
