package app.bonfire.data

import bonfire.v1.Persona
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AvatarsTest {
    @Test
    fun familyByModel() {
        val cases = listOf(
            "claude-opus-5-5[1m]" to "claude",
            "Claude-Sonnet-4" to "claude",
            "opus" to "claude",
            "haiku" to "claude",
            "gpt-5.5-codex" to "gpt",
            "chatgpt-4o-latest" to "gpt",
            "codex-mini" to "gpt",
            "o3" to "gpt",
            "o4-mini" to "gpt",
            "deepseek/deepseek-v4-pro" to "deepseek",
            "deepseek-chat" to "deepseek",
            "gemini-3-pro" to "gemini",
            "google/gemma-3" to "gemini",
            "kimi-k2" to "kimi",
            "moonshot-v1-8k" to "kimi",
            "qwen3-coder" to "qwen",
            "qwq-32b" to "qwen",
            "glm-4.6" to "glm",
            "chatglm3" to "glm",
            "grok-4" to "grok",
            "mistral-large" to "mistral",
            "devstral-small" to "mistral",
            "llama-4-maverick" to "llama",
            "MiniMax-M2" to "minimax",
            // OpenRouter's names: the provider goes first.
            "openai/gpt-5" to "gpt",
            "openrouter/qwen/qwen3-max" to "qwen",
        )
        for ((model, family) in cases) assertEquals(model, family, modelFamily(model, "pi"))
    }

    @Test
    fun familyByProviderThenAgent() {
        // The model name says nothing; the provider does.
        assertEquals("kimi", modelFamily("moonshot/k2", "pi"))
        assertEquals("kimi", modelFamily("moonshotai/k2", "pi"))
        assertEquals("claude", modelFamily("anthropic/next", "pi"))
        assertEquals("gpt", modelFamily("openai/next", "pi"))
        assertEquals("gemini", modelFamily("google/next", "pi"))
        assertEquals("claude", modelFamily("openrouter/anthropic/next", "pi"))
        // Neither: the agent.
        assertEquals("claude", modelFamily("", "claude"))
        assertEquals("claude", modelFamily("default", "claude"))
        assertEquals("gpt", modelFamily("", "codex"))
        assertEquals(OTHER_FAMILY, modelFamily("", "pi"))
        // A model no rule knows is not taken for Claude, even in Claude Code:
        // it is a harness that runs any model through a gateway.
        assertEquals(OTHER_FAMILY, modelFamily("some-gateway-model", "claude"))
        assertEquals(OTHER_FAMILY, modelFamily("local/my-model", "pi"))
        // "o" alone is not OpenAI's.
        assertEquals(OTHER_FAMILY, modelFamily("olmo-2", "pi"))
    }

    @Test
    fun familiesSeenThroughGateways() {
        val cases = mapOf(
            "deepseek/deepseek-v4-pro" to "deepseek",
            "us.anthropic.claude-sonnet-4-5-20250929-v1:0" to "claude",
            "ep-20250101123456-abcde" to "doubao",
            "doubao-seed-1-6" to "doubao",
            "codegeex-4" to "glm",
            "abab6.5s-chat" to "minimax",
            "codellama-70b" to "llama",
            "MiniMax-M2" to "minimax",
            "ministral-8b" to "mistral",
            "opusplan" to "claude",
        )
        for ((model, family) in cases) assertEquals(model, family, modelFamily(model, "claude"))
    }

    @Test
    fun familyNames() {
        assertEquals("Claude", familyName("claude"))
        assertEquals("GPT", familyName("gpt"))
        assertEquals("DeepSeek", familyName("deepseek"))
        assertEquals("MiniMax", familyName("minimax"))
        assertEquals("my-model", familyName("my-model"))
        for (f in COMMON_FAMILIES) assertTrue(f, validFamily(f))
    }

    @Test
    fun familyKeys() {
        for (f in listOf("claude", "gpt", "a", "0x", "my.model_v2-b", "a".repeat(32))) assertTrue(f, validFamily(f))
        for (f in listOf("", "Claude", "-x", ".x", "_x", "a b", "a/b", "数", "a".repeat(33))) assertFalse(f, validFamily(f))
    }

    @Test
    fun oneEmoji() {
        // The hub's own cases (internal/protocol/emoji_test.go).
        val good = listOf(
            "🚨", "☕", "🧩", "⏱️", "⏱", "❤️", "✅", "🔥",
            "👍🏽", "👩‍💻", "🏃🏽‍♀️", "🧑🏻‍🤝‍🧑🏼", "🏳️‍🌈", "🇯🇵", "#️⃣", "1⃣",
            "🏴󠁧󠁢󠁳󠁣󠁴󠁿", // Scotland
            "©️",
        )
        for (s in good) assertTrue(s, validEmoji(s))
        val bad = listOf(
            "", "a", "1", "#", "ok", "🚨 urgent", "🚨🔥", "🚨\n", " 🚨", "修", "🇯", "🇯🇵🇺🇸",
            "‍🚨", "🚨‍", "#️", "🏴󠁧", "\uD83D",
            "👩‍💻‍👩‍💻‍👩‍💻‍👩‍💻‍👩‍💻‍👩‍💻", // too long
        )
        for (s in bad) assertFalse(s, validEmoji(s))
    }

    @Test
    fun theSheetOffersOnlyEmoji() {
        for (e in COMMON_EMOJI) assertTrue(e, validEmoji(e))
        assertEquals(COMMON_EMOJI.size, COMMON_EMOJI.toSet().size)
    }

    @Test
    fun personaFromTheSessionsHubFirst() {
        fun p(id: String) = Persona(family = "claude", image_id = id)
        val byHub = linkedMapOf(
            "home" to mapOf("claude" to p("a")),
            "work" to mapOf("claude" to p("b"), "gpt" to Persona(family = "gpt", image_id = "c")),
        )
        assertEquals("work" to p("b"), pickPersona(byHub, "work", "claude"))
        assertEquals("home" to p("a"), pickPersona(byHub, "home", "claude"))
        // None on its own hub: another hub's.
        assertEquals("work", pickPersona(byHub, "home", "gpt")?.first)
        assertEquals("home" to p("a"), pickPersona(byHub, "lab", "claude"))
        assertNull(pickPersona(byHub, "home", "kimi"))
        assertNull(pickPersona(byHub, "home", null))
    }
}
