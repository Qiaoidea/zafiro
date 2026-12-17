// 保护：本地 MCP 屏幕工具不能缺失会话或混用不同客户端的虚拟屏。
package com.niki914.zafiro.mcp.service

import com.niki914.zafiro.chat.agentic.buildin.BuiltinToolRegistry
import com.niki914.zafiro.chat.agentic.buildin.BuiltinToolRequest
import com.niki914.zafiro.chat.agentic.buildin.TextResultBuiltinTool
import com.niki914.zafiro.chat.agentic.buildin.TextToolResult
import com.niki914.zafiro.chat.util.SilentLoggerRule
import com.niki914.zafiro.settings.model.RuntimeMcpServiceConfig
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import java.net.HttpURLConnection
import java.net.ServerSocket
import java.net.URL

class McpScreenScopeTest {

    @get:Rule
    val silentLogger = SilentLoggerRule()

    @Test
    fun screenOwnerIsStableAndIsolated() = runBlocking {
        val owners = mutableListOf<String?>()
        val tool = object : TextResultBuiltinTool() {
            override val name = "screens"
            override val description = "probe screen ownership"
            override val defaultEnabled = true
            override val inputSchemaJson: String? = null
            override suspend fun invokeText(request: BuiltinToolRequest): TextToolResult {
                owners.add(com.niki914.zafiro.chat.agentic.currentAgentConversationId())
                return TextToolResult.success("ok")
            }
        }
        val port = findFreePort()
        val service = McpServiceImpl(McpToolAdapter(BuiltinToolRegistry(listOf(tool)))) {
            RuntimeMcpServiceConfig(enabled = true, port = port, exposedTools = setOf("screens"))
        }
        service.start()
        try {
            val a = java.util.UUID.randomUUID().toString()
            val b = java.util.UUID.randomUUID().toString()
            for (owner in listOf(a, a, b, null)) {
                postMcp(port, """{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"screens","arguments":{"operation":"list"}}}""", owner)
            }
            for (owner in listOf(null, "invalid")) {
                val response = postMcp(port, """{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"screens","arguments":{"operation":"open","kind":"virtual_display"}}}""", owner)
                assertEquals("true", response["result"]!!.jsonObject["isError"].toString())
            }
            assertEquals(4, owners.size)
            assertTrue(owners.none { it.isNullOrBlank() })
            assertEquals(owners[0], owners[1])
            assertEquals(3, owners.distinct().size)
        } finally {
            service.stop()
        }
    }

    private fun findFreePort(): Int = ServerSocket(0).use { it.localPort }

    private fun postMcp(port: Int, body: String, owner: String?) =
        (URL("http://127.0.0.1:$port/mcp").openConnection() as HttpURLConnection).run {
            requestMethod = "POST"
            doOutput = true
            if (owner != null) setRequestProperty("X-Zafiro-Screen-Session", owner)
            connectTimeout = 5_000
            readTimeout = 5_000
            setRequestProperty("Content-Type", "application/json")
            setRequestProperty("Accept", "application/json, text/event-stream")
            outputStream.use { it.write(body.toByteArray()) }
            val responseText = inputStream.bufferedReader().readText()
            disconnect()
            Json.parseToJsonElement(responseText).jsonObject
        }

}
