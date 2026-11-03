package app.bonfire.data

import bonfire.v1.Persona

/*
 * Session avatars (docs/layout.md §5) as plain data: which family of models
 * a session's persona comes from, what counts as one emoji, and what a
 * family may be called. No UI, so that it can be tested on the JVM.
 */

/** The families the avatar settings list first, in this order; a hub may have others. */
val COMMON_FAMILIES = listOf("claude", "gpt", "deepseek", "gemini", "kimi", "qwen", "glm", "grok")

/**
 * The model-name beginnings of each family, matched top to bottom
 * (docs/protocol.md §5.3). Change it on both apps together.
 */
private val familyPrefixes = listOf(
    "claude" to listOf("claude", "opus", "sonnet", "haiku"),
    "gpt" to listOf("gpt", "chatgpt", "codex"),
    "deepseek" to listOf("deepseek"),
    "gemini" to listOf("gemini", "gemma"),
    "kimi" to listOf("kimi", "moonshot"),
    "qwen" to listOf("qwen", "qwq"),
    "glm" to listOf("glm", "chatglm", "codegeex"),
    "grok" to listOf("grok"),
    "mistral" to listOf("mistral", "codestral", "devstral", "magistral", "ministral", "pixtral"),
    "llama" to listOf("llama", "codellama"),
    "minimax" to listOf("minimax", "abab"),
    "doubao" to listOf("doubao", "seed"),
)

/** A Volcengine endpoint id ("ep-20250101…"): Doubao, as these are used. */
private val volcEndpoint = Regex("^ep-\\d")

/**
 * Vendor words looked for anywhere in a name no beginning matched
 * ("us.anthropic.claude-…" on Bedrock), in this order.
 */
private val familyWords = listOf(
    "claude" to "claude", "anthropic" to "claude", "gpt" to "gpt", "openai" to "gpt",
    "deepseek" to "deepseek", "gemini" to "gemini", "kimi" to "kimi", "moonshot" to "kimi",
    "qwen" to "qwen", "glm" to "glm", "zhipu" to "glm", "grok" to "grok", "minimax" to "minimax",
    "mistral" to "mistral", "llama" to "llama", "doubao" to "doubao",
)

/** The family for models no rule knows; it can have a picture of its own. */
const val OTHER_FAMILY = "other"

/** OpenAI's reasoning models: "o3", "o4-mini". */
private val oSeries = Regex("^o\\d")

/** "claude-opus-5-5[1m]": the context window an agent writes after the name. */
private val trailingBracket = Regex("\\[[^\\]]*]$")

private fun familyByName(name: String): String? {
    for ((family, prefixes) in familyPrefixes) {
        if (prefixes.any { name.startsWith(it) }) return family
        if (family == "gpt" && oSeries.containsMatchIn(name)) return family
        if (family == "doubao" && volcEndpoint.containsMatchIn(name)) return family
    }
    return null
}

/**
 * The family a session's persona comes from (docs/protocol.md §5.3): by
 * its model as the agent names it ("claude-opus-5-5[1m]",
 * "deepseek/deepseek-v4-pro"), else by the provider before the "/", else
 * by a vendor's word in it, else [OTHER_FAMILY]: Claude Code runs any
 * model through a gateway, so an unknown one is not taken for Claude. With
 * no model yet (or Claude's "default"), by its agent.
 */
fun modelFamily(model: String, agent: String): String {
    val m = model.trim().lowercase().replace(trailingBracket, "").trim()
    if (m.isEmpty() || m == "default") {
        return when (agent) {
            "claude" -> "claude"
            "codex" -> "gpt"
            else -> OTHER_FAMILY
        }
    }
    val parts = m.split('/')
    familyByName(parts.last())?.let { return it }
    // "moonshot/k2", "openrouter/anthropic/…": the nearest provider first.
    for (provider in parts.dropLast(1).asReversed()) {
        when (provider) {
            "anthropic" -> return "claude"
            "openai" -> return "gpt"
            "google" -> return "gemini"
        }
        familyByName(provider)?.let { return it }
    }
    familyWords.firstOrNull { m.contains(it.first) }?.let { return it.second }
    return OTHER_FAMILY
}

private val familyNames = mapOf(
    "claude" to "Claude", "gpt" to "GPT", "deepseek" to "DeepSeek", "gemini" to "Gemini", "kimi" to "Kimi",
    "qwen" to "Qwen", "glm" to "GLM", "grok" to "Grok", "mistral" to "Mistral", "llama" to "Llama", "minimax" to "MiniMax",
    "doubao" to "豆包", OTHER_FAMILY to "其它模型",
)

/**
 * Each family's colour, as its persona pictures' backgrounds (ARGB): the
 * ring around a small persona badge, so a 20 dp one still tells its family
 * (docs/layout.md §5). The same on iOS.
 */
private val familyColors = mapOf(
    "claude" to 0xFFD97757, "gpt" to 0xFF10A37F, "deepseek" to 0xFF4D6BFE, "gemini" to 0xFFA8B8FF,
    "kimi" to 0xFF1B2A55, "qwen" to 0xFF615CED, "glm" to 0xFFDDE3EA, "grok" to 0xFF26262A,
    "minimax" to 0xFFF0447A, "mistral" to 0xFFFFB000, "llama" to 0xFF9FD4F5, "doubao" to 0xFF00C2CC,
    OTHER_FAMILY to 0xFF8C8279,
)

/** A family's colour as ARGB; null for one the app does not know. */
fun familyColor(family: String?): Long? = family?.let { familyColors[it] }

/** How a family is shown: "Claude", "GPT", "DeepSeek"; one the app does not know, as the hub names it. */
fun familyName(family: String): String = familyNames[family] ?: family

/**
 * The persona picture for a session on hub [hubId]: its own hub's for the
 * family, else another hub's, in the order given (docs/protocol.md §5.3).
 * With the hub it comes from: the picture is fetched there.
 */
fun pickPersona(byHub: Map<String, Map<String, Persona>>, hubId: String, family: String?): Pair<String, Persona>? {
    if (family == null) return null
    byHub[hubId]?.get(family)?.let { return hubId to it }
    for ((h, personas) in byHub) personas[family]?.let { return h to it }
    return null
}

/**
 * The emoji a session's avatar sheet offers: calm work first, then what a
 * task is about, then the tense ones. Any other comes from the keyboard.
 */
val COMMON_EMOJI = listOf(
    "☕", "🌱", "🧹", "✏️", "📝", "📚", "🎨", "🧩",
    "🔧", "🛠️", "🧪", "🔬", "🔍", "🐛", "🧭", "💡",
    "📦", "🧱", "🏗️", "🌐", "📱", "🖥️", "🗄️", "🔒",
    "🤖", "🧠", "📈", "⏱️", "🎮", "🎵", "💬", "🎯",
    "🚀", "⚡", "🔥", "🧯", "🚨", "💥", "✅", "🎉",
)

/**
 * A family's key as the hub takes it (docs/protocol.md §5.3): a lowercase
 * letter or digit, then also ".", "_" and "-"; at most 32.
 */
fun validFamily(f: String): Boolean =
    f.length in 1..32 && f.withIndex().all { (i, c) -> c in 'a'..'z' || c in '0'..'9' || (i > 0 && (c == '.' || c == '_' || c == '-')) }

/**
 * Whether s is one emoji, as the hub checks it (docs/protocol.md §5.2,
 * protocol.ValidEmoji): a pictograph with maybe a presentation selector
 * and a skin tone, several joined by ZWJ (👩‍💻), a flag, or a keycap (#️⃣).
 * Words and two emoji side by side are not.
 */
fun validEmoji(s: String): Boolean {
    if (s.isEmpty() || s.encodeToByteArray().size > 64) return false
    val rs = s.codePoints().toArray()
    when {
        isRegional(rs[0]) -> return rs.size == 2 && isRegional(rs[1])
        isKeycapBase(rs[0]) -> {
            var i = 1
            if (i < rs.size && rs[i] == VS16) i++
            return i == rs.size - 1 && rs[i] == KEYCAP
        }
    }
    var i = 0
    while (true) {
        // One element: a pictograph, its selectors and skin tone, its tags.
        if (i >= rs.size || !isPictograph(rs[i])) return false
        i++
        while (i < rs.size && (rs[i] == VS15 || rs[i] == VS16 || isSkinTone(rs[i]))) i++
        if (i < rs.size && isTag(rs[i])) {
            while (i < rs.size && isTag(rs[i])) i++
            if (i >= rs.size || rs[i] != CANCEL_TAG) return false
            i++
        }
        if (i == rs.size) return true
        if (rs[i] != ZWJ) return false
        i++
    }
}

private const val ZWJ = 0x200D
private const val VS15 = 0xFE0E
private const val VS16 = 0xFE0F
private const val KEYCAP = 0x20E3
private const val CANCEL_TAG = 0xE007F

/** Unicode's Extended_Pictographic, roughly: the code points an emoji starts with (the hub's list). */
private val pictographs = arrayOf(
    0x00A9..0x00A9, 0x00AE..0x00AE, 0x203C..0x203C, 0x2049..0x2049,
    0x2122..0x2122, 0x2139..0x2139, 0x2194..0x2199, 0x21A9..0x21AA,
    0x231A..0x231B, 0x2328..0x2328, 0x2388..0x2388, 0x23CF..0x23CF,
    0x23E9..0x23F3, 0x23F8..0x23FA, 0x24C2..0x24C2, 0x25AA..0x25AB,
    0x25B6..0x25B6, 0x25C0..0x25C0, 0x25FB..0x25FE, 0x2600..0x27BF,
    0x2934..0x2935, 0x2B05..0x2B07, 0x2B1B..0x2B1C, 0x2B50..0x2B50,
    0x2B55..0x2B55, 0x3030..0x3030, 0x303D..0x303D, 0x3297..0x3297,
    0x3299..0x3299, 0x1F000..0x1F1E5, 0x1F200..0x1FAFF, 0x1FC00..0x1FFFD,
)

private fun isPictograph(c: Int) = pictographs.any { c in it }
private fun isRegional(c: Int) = c in 0x1F1E6..0x1F1FF
private fun isSkinTone(c: Int) = c in 0x1F3FB..0x1F3FF
private fun isTag(c: Int) = c in 0xE0020..0xE007E
private fun isKeycapBase(c: Int) = c == '#'.code || c == '*'.code || c in '0'.code..'9'.code
