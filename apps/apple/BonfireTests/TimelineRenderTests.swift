import Foundation
import Testing
@testable import Bonfire

struct TimelineRenderTests {
    @Test func syntaxHighlightCanonicalLanguagesAndPlainCaps() {
        #expect(SyntaxHighlight.canonicalLanguage("sh") == "bash")
        #expect(SyntaxHighlight.canonicalLanguage("zsh") == "bash")
        #expect(SyntaxHighlight.canonicalLanguage("tsx") == "ts")
        #expect(SyntaxHighlight.canonicalLanguage("jsx") == "js")
        #expect(SyntaxHighlight.canonicalLanguage("py") == "python")
        #expect(SyntaxHighlight.canonicalLanguage("yml") == "yaml")
        #expect(SyntaxHighlight.canonicalLanguage("unknown-lang") == nil)
        #expect(SyntaxHighlight.isDiffLanguage("diff"))
        #expect(SyntaxHighlight.isDiffLanguage("patch"))
        #expect(!SyntaxHighlight.isDiffLanguage("swift"))

        let tooManyLines = (1...2005).map { "let x\($0) = \($0)" }.joined(separator: "\n")
        let overLineRuns = SyntaxHighlight.tokenize(tooManyLines, language: "swift")
        #expect(overLineRuns.count == 2005)
        #expect(overLineRuns.allSatisfy { line in line.allSatisfy { $0.role == .plain } })

        let bigLine = "let s = \"" + String(repeating: "a", count: 101 * 1024) + "\""
        let overByteRuns = SyntaxHighlight.tokenize(bigLine, language: "swift")
        #expect(overByteRuns.allSatisfy { line in line.allSatisfy { $0.role == .plain } })
    }

    @Test func syntaxHighlightCuratedLanguages() {
        let swiftRuns = SyntaxHighlight.tokenize("struct Foo: Sendable {\n  // note\n  let n = 42\n  return \"hi\"\n}", language: "swift")
            .flatMap { $0 }
        #expect(swiftRuns.contains(HighlightRun(text: "struct", role: .keyword)))
        #expect(swiftRuns.contains(HighlightRun(text: "Foo", role: .type)))
        #expect(swiftRuns.contains(HighlightRun(text: "// note", role: .comment)))
        #expect(swiftRuns.contains(HighlightRun(text: "42", role: .number)))
        #expect(swiftRuns.contains(HighlightRun(text: "\"hi\"", role: .string)))

        let goRuns = SyntaxHighlight.tokenize("func main() {\n  fmt.Println(\"ok\")\n}", language: "go").flatMap { $0 }
        #expect(goRuns.contains(HighlightRun(text: "func", role: .keyword)))
        #expect(goRuns.contains(HighlightRun(text: "Println", role: .function)))
        #expect(goRuns.contains(HighlightRun(text: "\"ok\"", role: .string)))

        let jsonRuns = SyntaxHighlight.tokenize("{\"port\": 8080, \"ok\": true}", language: "json").flatMap { $0 }
        #expect(jsonRuns.contains(HighlightRun(text: "\"port\"", role: .variable)))
        #expect(jsonRuns.contains(HighlightRun(text: "8080", role: .number)))
        #expect(jsonRuns.contains(HighlightRun(text: "true", role: .keyword)))

        let yamlRuns = SyntaxHighlight.tokenize("# header\nname: bonfire\ncount: 3", language: "yaml").flatMap { $0 }
        #expect(yamlRuns.contains(HighlightRun(text: "# header", role: .comment)))
        #expect(yamlRuns.contains(HighlightRun(text: "name", role: .variable)))
        #expect(yamlRuns.contains(HighlightRun(text: "3", role: .number)))

        let bashRuns = SyntaxHighlight.tokenize("#!/bin/sh\necho $HOME", language: "sh").flatMap { $0 }
        #expect(bashRuns.contains(HighlightRun(text: "$HOME", role: .variable)))
    }

    @Test func codeBlockFoldingAndStreamingException() {
        #expect(CodeBlockLayout.previewLines == 24)
        #expect(!CodeBlockLayout.isFolded(totalLines: 24, expanded: false, streaming: false))
        #expect(CodeBlockLayout.isFolded(totalLines: 25, expanded: false, streaming: false))
        #expect(!CodeBlockLayout.isFolded(totalLines: 40, expanded: true, streaming: false))
        #expect(!CodeBlockLayout.isFolded(totalLines: 40, expanded: false, streaming: true))
        #expect(CodeBlockLayout.visibleLineCount(totalLines: 40, expanded: false, streaming: false) == 24)
        #expect(CodeBlockLayout.visibleLineCount(totalLines: 40, expanded: false, streaming: true) == 40)
        #expect(CodeBlockLayout.title(for: "") == "代码")
        #expect(CodeBlockLayout.title(for: "  go ") == "go")
        #expect(CodeBlockLayout.toggleLabel(totalLines: 40, expanded: false) == "显示全部 40 行")
        #expect(CodeBlockLayout.toggleLabel(totalLines: 40, expanded: true) == "收起")
        #expect(CodeBlockLayout.wrapLabel(wrapped: false) == "自动换行")
        #expect(CodeBlockLayout.wrapLabel(wrapped: true) == "不换行")
        #expect(CodeBlockLayout.showsWrapToggle(language: "swift"))
        #expect(CodeBlockLayout.showsWrapToggle(language: ""))
        #expect(!CodeBlockLayout.showsWrapToggle(language: "diff"))
        #expect(!CodeBlockLayout.showsWrapToggle(language: "patch"))
    }

    @Test func processToggleStatePreservesUserChoiceOverDefault() {
        var open: Set<String> = []
        #expect(ProcessToggleState.isOpen("batch:b1", defaultOpen: true, in: open))
        #expect(!ProcessToggleState.isOpen("fold:f1", defaultOpen: false, in: open))

        // User closes an auto-opened active batch: remains closed even while defaultOpen stays true.
        ProcessToggleState.toggle("batch:b1", defaultOpen: true, in: &open)
        #expect(!ProcessToggleState.isOpen("batch:b1", defaultOpen: true, in: open))

        // User opens it again: remains open even after defaultOpen flips to false when next block starts.
        ProcessToggleState.toggle("batch:b1", defaultOpen: true, in: &open)
        #expect(ProcessToggleState.isOpen("batch:b1", defaultOpen: false, in: open))

        // Clearing overrides returns to default behavior.
        ProcessToggleState.toggle("fold:f1", defaultOpen: false, in: &open)
        #expect(ProcessToggleState.isOpen("fold:f1", defaultOpen: false, in: open))
    }

    @Test func processFormattingAndCommandLineSplit() {
        #expect(ProcessFormat.duration(ms: 999) == nil)
        #expect(ProcessFormat.duration(ms: 1000) == "1 秒")
        #expect(ProcessFormat.duration(ms: 130_000) == "2 分 10 秒")
        #expect(ProcessFormat.running(ms: 0) == "工作中")
        #expect(ProcessFormat.running(ms: 12_000) == "工作中 · 12 秒")

        let cmd = ProcessRunCommand.parse(summary: "git status", input: "{\"command\":\"line1\\nline2\\nline3\\nline4\"}")
        #expect(cmd.lines.count == 4)
        #expect(cmd.needsFold)
    }

    @Test func chatItemsUseTurnProcessFoldAndKeepErrorNoticePinned() {
        let noon: Int64 = 1_795_780_800_000
        let turn = Turn.with {
            $0.turnID = "t-chat"
            $0.prompt = "查账本"
            $0.startedAtMs = noon
            $0.endedAtMs = noon + 12_000
            $0.state = .done
            $0.steps = [
                .with {
                    $0.kind = .tools
                    $0.tools = [
                        .with { $0.kind = .read; $0.count = 3 },
                        .with { $0.kind = .edit; $0.count = 1 },
                    ]
                },
                .with { $0.kind = .text; $0.text = "查好了。" },
                .with { $0.kind = .notice; $0.label = "tool_error"; $0.text = "读 gateway 超时" },
            ]
        }
        let items = ChatItems.build([turn], now: noon)
        #expect(items.contains { item in
            if case .notice(_, _, let text, let tone) = item {
                return text == "读 gateway 超时" && tone == .error
            }
            return false
        })
        #expect(items.contains { item in
            if case .process(_, let fold, _) = item {
                return fold.summary.line.hasPrefix("已处理")
            }
            return false
        })
    }
}
