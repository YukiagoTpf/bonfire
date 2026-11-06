package app.bonfire.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test

/** What the box keeps after a send (docs/ui-polish.md §4, F26). */
class DraftsTest {
    @Test
    fun typedAfterTheSendStays() {
        assertEquals(" world", leftAfterSend("hello world", "hello"))
        assertEquals("", leftAfterSend("hello", "hello"))
    }

    @Test
    fun voiceTypingRewriteGoes() {
        // Still going at the send, it dropped a filler word and changed a mark.
        val sent = "终端那边是取消了，OK。呃，你看一下怎么去改一下吧？是什么问题？是不是我的bug"
        val box = "终端那边是取消了，OK。你看一下怎么去改一下吧，是什么问题？是不是我的bug"
        assertEquals("", leftAfterSend(box, sent))
        assertEquals("", leftAfterSend("Can you check this, please?", "can you check this please"))
    }

    @Test
    fun otherTextStays() {
        assertEquals("something else entirely", leftAfterSend("something else entirely", "hello there"))
        assertEquals("hello there and a lot more typed after it", leftAfterSend("hello there and a lot more typed after it", "hello there."))
        assertFalse(sameWords("", "hi"))
        assertFalse(sameWords("！？", "hi"))
    }
}
