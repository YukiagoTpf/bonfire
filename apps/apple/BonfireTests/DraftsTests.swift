import Testing
@testable import Bonfire

/// What the box keeps after a send (docs/ui-polish.md §4, F26).
struct DraftsTests {
    @Test func typedAfterTheSendStays() {
        #expect(Drafts.left("hello world", after: "hello") == " world")
        #expect(Drafts.left("hello", after: "hello") == "")
    }

    @Test func dictationRewriteGoes() {
        // Dictation still going at the send dropped a filler word and changed a mark.
        let sent = "终端那边是取消了，OK。呃，你看一下怎么去改一下吧？是什么问题？是不是我的bug"
        let box = "终端那边是取消了，OK。你看一下怎么去改一下吧，是什么问题？是不是我的bug"
        #expect(Drafts.left(box, after: sent) == "")
        #expect(Drafts.left("Can you check this, please?", after: "can you check this please") == "")
    }

    @Test func otherTextStays() {
        #expect(Drafts.left("something else entirely", after: "hello there") == "something else entirely")
        #expect(Drafts.left("hello there and a lot more typed after it", after: "hello there.") == "hello there and a lot more typed after it")
        #expect(!Drafts.sameWords("", "hi"))
        #expect(!Drafts.sameWords("！？", "hi"))
    }
}
