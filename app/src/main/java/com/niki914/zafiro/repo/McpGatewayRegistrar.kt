package com.niki914.zafiro.repo

import android.os.SystemClock
import com.niki914.zafiro.mcp.service.McpToolAdapter
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.util.UUID
import android.widget.Toast
import com.niki914.zafiro.app.R
import kotlinx.coroutines.withContext
import android.util.AtomicFile
import android.os.Build
import java.io.File
import java.net.InetAddress
import java.net.Proxy
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.selects.select
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Dns
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener

enum class GatewayState { Off, Connecting, On, Disconnecting, Failed }

internal object McpGatewayRegistrar {
    private const val HOST = "zafiro.qiaoidea.site"
    private val state = MutableStateFlow(GatewayState.Off)
    val status = state.asStateFlow()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val stop = Channel<Unit>(Channel.CONFLATED)

    val controlLabels = mapOf(
        "find_installed_apps" to R.string.mcp_service_tool_find_installed_apps_title,
        "open" to R.string.mcp_service_tool_open_title,
        "screens" to R.string.mcp_service_tool_screens_title,
        "screenshot" to R.string.mcp_service_tool_screenshot_title,
        "screen_operation" to R.string.mcp_service_tool_screen_operation_title,
    )
    private val selected = MutableStateFlow(emptySet<String>())
    val controls = selected.asStateFlow()

    fun selectTool(name: String, enabled: Boolean) {
        if (name !in controlLabels || state.value !in setOf(GatewayState.Off, GatewayState.Failed)) return
        selected.value = if (enabled) selected.value + name else selected.value - name
    }

    private val adapter by lazy { McpToolAdapter() }
    private suspend fun control(message: String, tools: Set<String>, session: String): String? {
        val request = Json.parseToJsonElement(message).jsonObject
        val tool = request["tool"]?.jsonPrimitive?.content ?: return null
        if (tool !in tools) return null
        val grant = request.getValue("grant").jsonPrimitive.content
        require(grant.matches(Regex("[a-zA-Z0-9_-]{16}")))
        val args = request.getValue("arguments").jsonObject
        val failure = """{"isError":true,"content":[{"type":"text","text":"Tool unavailable or response too large"}]}"""
        val result = runCatching {
            check(state.value == GatewayState.On)
            if (tool == "open") require(args.keys == setOf("screen", "kind", "package_name") &&
                args.getValue("kind").jsonPrimitive.content == "global")
            if (tool == "screens" && args["operation"]?.jsonPrimitive?.content == "open") {
                require(args["kind"]?.jsonPrimitive?.content == "virtual_display")
            }
            if (tool == "screen_operation") require(args["operation"]?.jsonPrimitive?.content in
                setOf("read", "tap", "long_click", "swipe", "set_text", "key"))
            adapter.gatewayCall(tool, args, "$session:$grant")
        }.getOrNull()?.takeIf { it.toByteArray().size <= 4 * 1024 * 1024 } ?: failure
        return """{"control":$result}"""
    }

    @Volatile private var ownerRequest: ((String?, String?) -> String)? = null

    suspend fun requests(id: String?, action: String?) = withContext(Dispatchers.IO) {
        val handler = checkNotNull(ownerRequest)
        check(state.value == GatewayState.On)
        val result = handler(id, action)
        check(ownerRequest === handler)
        result
    }

    fun toggle(enable: Boolean, pairing: String) {
        val before = state.value
        if (!enable) {
            if (state.compareAndSet(GatewayState.On, GatewayState.Disconnecting)) stop.trySend(Unit)
        } else if (before == GatewayState.Off || before == GatewayState.Failed) {
            if (state.compareAndSet(before, GatewayState.Connecting)) scope.launch { runSession(pairing.trim()) }
        }
    }

    internal fun allows(message: String, status: GatewayState) =
        status == GatewayState.On && (message == "device_status" || message == "identify_device")

    private suspend fun runSession(input: String) {
        var socket: WebSocket? = null
        val events = Channel<String>(8)
        try {
            val file = AtomicFile(File(XRepo.context().noBackupFilesDir, "jp-pairing"))
            val profile = input.ifBlank { file.readFully().decodeToString().trim() }
            val parts = profile.split(':')
            require(parts.size == 3)
            val (ip, id, key) = parts
            val octets = ip.split('.')
            require(octets.size == 4 && octets.all { (it.toIntOrNull() ?: -1) in 0..255 })
            require(Regex("[a-z0-9_]{1,24}").matches(id))
            require(Regex("[A-Za-z0-9_-]{43}").matches(key))
            // Connect to the paired IP, retaining SNI and platform certificate verification.
            val address = InetAddress.getByAddress(octets.map { it.toInt().toByte() }.toByteArray())
            val client = SharedHttp.client.newBuilder().proxy(Proxy.NO_PROXY)
                .dns(object : Dns {
                    override fun lookup(hostname: String): List<InetAddress> {
                        require(hostname == HOST)
                        return listOf(address)
                    }
                }).followRedirects(false).pingInterval(12, TimeUnit.SECONDS).build()
            val epoch = BreenoSelection.scope()
            val permissions = selected.value
            val session = if (permissions.isEmpty()) epoch else UUID.randomUUID().toString()
            val tools = mutableListOf("device_status", "identify_device")
            tools.addAll(permissions)
            if (epoch.isNotEmpty()) tools.addAll(com.niki914.zafiro.mcp.service.SelectedMemoryTools.descriptions.keys)
            val owner = UUID.randomUUID().toString()
            val request = Request.Builder().url("wss://$HOST/devices/register/$id")
                .header("X-Zafiro-Owner", owner)
                .header("X-Zafiro-Tools", tools.joinToString(","))
                .header("X-Zafiro-Selection", session)
                .header("Authorization", "Bearer $key").build()
            socket = client.newWebSocket(request, object : WebSocketListener() {
                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (!events.trySend(text).isSuccess) webSocket.cancel()
                }
                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    events.close()
                }
                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(code, null)
                    events.close()
                }
            })
            check(withTimeoutOrNull(18000) { events.receiveCatching().getOrNull() } == "registered")
            if (input.isNotBlank()) {
                val output = file.startWrite()
                try {
                    output.write(profile.encodeToByteArray())
                    file.finishWrite(output)
                } catch (e: Exception) {
                    file.failWrite(output)
                    throw e
                }
            }
            synchronized(BreenoSelection) {
                check(epoch == BreenoSelection.scope())
                ownerRequest = { grant, action ->
                    val builder = Request.Builder().url("https://$HOST/devices/register/$id/requests")
                        .header("X-Zafiro-Owner", owner)
                        .header("Authorization", "Bearer $key")
                    if (grant != null && action != null) {
                        val body = buildJsonObject { put("id", grant); put("action", action) }
                        builder.post(body.toString().toRequestBody("application/json".toMediaType()))
                    }
                    client.newCall(builder.build()).execute().use { response ->
                        check(response.isSuccessful)
                        checkNotNull(response.body).string()
                    }
                }
                state.value = GatewayState.On
            }
            while (state.value == GatewayState.On) {
                val message = select<String?> {
                    stop.onReceive { null }
                    events.onReceiveCatching { it.getOrNull() }
                } ?: break
                if (state.value == GatewayState.On && permissions.isNotEmpty() &&
                    message.startsWith("{") && message.length <= 32768) {
                    val reply = control(message, permissions, session)
                    if (reply != null) {
                        if (state.value == GatewayState.On) socket.send(reply)
                        continue
                    }
                }
                if (state.value == GatewayState.On && epoch.isNotEmpty() && message.startsWith("{") && message.length <= 4096) {
                    synchronized(BreenoSelection) {
                        if (state.value == GatewayState.On) socket.send(BreenoSelection.remote(epoch, message))
                    }
                    continue
                }
                if (allows(message, state.value)) {
                    if (message == "identify_device") {
                        withContext(Dispatchers.Main) {
                            if (state.value == GatewayState.On) {
                                Toast.makeText(XRepo.context(), R.string.mcp_gateway_identify, Toast.LENGTH_LONG).show()
                                socket.send("""{"identified":true}""")
                            }
                        }
                        continue
                    }
                    socket.send(buildJsonObject {
                        put("model", Build.MODEL)
                        put("sdk", Build.VERSION.SDK_INT)
                        put("uptimeMs", SystemClock.elapsedRealtime())
                    }.toString())
                }
            }
        } catch (_: Exception) {
            // Never log a URL, pairing credential or server-provided error.
        } finally {
            ownerRequest = null
            socket?.cancel()
            stop.tryReceive()
            selected.value = emptySet()
            state.value = if (state.value == GatewayState.Disconnecting) GatewayState.Off else GatewayState.Failed
        }
    }
}
