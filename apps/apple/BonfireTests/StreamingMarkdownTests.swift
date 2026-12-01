import Testing
@testable import Bonfire

struct StreamingMarkdownTests {
    @Test func finishedPrefixRetainsSourceAndIDsWhileTailGrows() throws {
        let prefix = "# 标题\r\n\r\nOne line\r\ncontinued  \r\n\r\n"
        let first = splitMarkdownBlocks(prefix + "Tail")
        let next = splitMarkdownBlocks(prefix + "Tail grows\r\n\r\nNext")
        try #require(first.count == 3 && next.count == 4)
        #expect(first.prefix(2).map(\.isComplete) == [true, true])
        #expect(first.prefix(2) == next.prefix(2))
        #expect(first.map(\.source) == ["# 标题", "One line\r\ncontinued  ", "Tail"])
        #expect(first[1].id == "# 标题\r\n\r\n".utf8.count)
        #expect(first[2].id == next[2].id && !first[2].isComplete && next[2].isComplete)
        #expect(next[3].block == .paragraph("Next"))
    }

    @Test func anOpenFenceIsOneGrowingBlockAndItsClosingLineMustMatch() throws {
        let intro = "A paragraph\n\n"
        let code = "````swift\nlet value = 1\n```\n~~~~\n```` text\n\n"
        let open = splitMarkdownBlocks(intro + code)
        #expect(open.count == 2)
        let tail = try #require(open.last)
        #expect(tail.source == code && tail.isOpenFence && !tail.isComplete)
        #expect(tail.block == .code("let value = 1\n```\n~~~~\n```` text\n\n", language: "swift"))

        let closed = splitMarkdownBlocks(intro + code + "`````\n\nNext")
        try #require(closed.count == 3)
        #expect(closed[0] == open[0])
        #expect(closed[1].id == tail.id && closed[1].isComplete && !closed[1].isOpenFence)
        #expect(closed[1].source == code + "`````")
        #expect(closed[2].source == "Next")
        #expect(splitMarkdownBlocks("~~~sh\necho 'ok'\n~~~", isFinal: true).map(\.block) == [.code("echo 'ok'", language: "sh")])
        #expect(splitMarkdownBlocks("```\ntext", isFinal: true).last?.isComplete == true)
    }

    @Test func unterminatedBoundaryDoesNotFreezePreviousBlock() {
        let staged = splitMarkdownBlocks("Paragraph\n---")
        #expect(staged.map(\.block) == [.paragraph("Paragraph"), .rule])
        #expect(staged.allSatisfy { !$0.isComplete })
        let continued = splitMarkdownBlocks("Paragraph\n---more")
        #expect(continued.map(\.block) == [.paragraph("Paragraph\n---more")])
        #expect(continued.map(\.id) == [0])
        let terminated = splitMarkdownBlocks("Paragraph\n---\nnext")
        #expect(terminated.map(\.isComplete) == [true, true, false])
        #expect(splitMarkdownBlocks("   \n\n").isEmpty)
    }

    @Test func sourceBlocksUseTheNativeListQuoteTableAndRuleGrammar() {
        let source = """
        - [x] First
          continued
          - Nested
        - Last

        > Quoted
        > again

        | File | Changes |
        | -- | --: |
        | `a|b` | +1 |

        ***
        """
        let blocks = splitMarkdownBlocks(source, isFinal: true)
        #expect(blocks.map(\.isComplete) == [true, true, true, true])
        #expect(blocks.map(\.block) == [
            .list([.init(indent: 0, marker: "☑", text: "First\ncontinued"), .init(indent: 1, marker: "•", text: "Nested"),
                   .init(indent: 0, marker: "•", text: "Last")]),
            .quote("Quoted\nagain"), .table([["File", "Changes"], ["`a|b`", "+1"]]), .rule,
        ])
        #expect(blocks.map(\.block) == MarkdownBlock.parse(source))
    }
}
