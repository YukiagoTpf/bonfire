package app.bonfire.shell

import com.google.gson.JsonParser
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import java.util.Base64

class ShellPersonaBridgeTest {
    @Test fun validPersonaMethodsReachTheNativeHandler() = runTest {
        val replies = mutableListOf<String>()
        val calls = mutableListOf<String>()
        val bridge = BridgeDispatcher(this) { op, args ->
            calls += "${op.name}:${args.text("method")}"
            mapOf("status" to 200, "body" to "{}")
        }
        fun receive(raw: String) = bridge.receive(raw, ShellPolicy.ORIGIN, true, replies::add)
        receive("""{"t":"cast","op":"hello","a":{"v":1}}""")
        receive("""{"t":"req","id":1,"op":"persona","a":{"family":"fire_keeper","method":"PUT","b64":"AQ==","type":"image/png"}}""")
        receive("""{"t":"req","id":2,"op":"persona","a":{"family":"fire_keeper","method":"DELETE"}}""")
        assertEquals(listOf("persona:PUT", "persona:DELETE"), calls)
        assertTrue(replies.all { JsonParser.parseString(it).asJsonObject["ok"].asBoolean })
    }

    @Test fun validatesPersonaMethodFamilyTypeAndExactBodyLimit() = runTest {
        val replies = mutableListOf<String>()
        val sizes = mutableListOf<Int>()
        val bridge = BridgeDispatcher(this) { _, args -> sizes += args.bytes("b64", ShellPolicy.MAX_PERSONA).size }
        bridge.receive("""{"t":"cast","op":"hello","a":{"v":1}}""", ShellPolicy.ORIGIN, true, replies::add)
        val max = 512 * 1024
        val encodedMax = Base64.getEncoder().encodeToString(ByteArray(max))
        val encodedOversize = Base64.getEncoder().encodeToString(ByteArray(max + 1))
        val valid = """{"family":"${"a_".repeat(20)}","method":"PUT","type":"image/webp","b64":"$encodedMax"}"""
        val invalid = listOf(
            """{"family":"claude","method":"POST"}""",
            """{"family":"../claude","method":"DELETE"}""",
            """{"family":"${"a".repeat(41)}","method":"DELETE"}""",
            """{"family":"claude","method":"DELETE","b64":"AQ=="}""",
            """{"family":"claude","method":"PUT","type":"image/png"}""",
            """{"family":"claude","method":"PUT","type":"text/plain","b64":"AQ=="}""",
            """{"family":"claude","method":"PUT","type":"image/*","b64":"AQ=="}""",
            """{"family":"claude","method":"PUT","type":"image/png","b64":""}""",
            """{"family":"claude","method":"PUT","type":"image/png","b64":"!!!!"}""",
            """{"family":"claude","method":"PUT","type":"image/png","b64":"$encodedOversize"}""",
        )
        (listOf(valid) + invalid).forEachIndexed { index, args ->
            bridge.receive("""{"t":"req","id":${index + 1},"op":"persona","a":$args}""", ShellPolicy.ORIGIN, true, replies::add)
        }
        assertEquals(listOf(max), sizes)
        val responses = replies.map { JsonParser.parseString(it).asJsonObject }
        assertTrue(responses.first()["ok"].asBoolean)
        assertEquals(List(invalid.size) { "invalid" }, responses.drop(1).map { it["err"].asString })
    }
}
