package com.niki914.zafiro.repo

import android.os.SystemClock
import android.net.ConnectivityManager
import android.net.Network
import android.content.Context
import android.content.SharedPreferences
import com.niki914.xposed.api.util.LockState
import com.niki914.zafiro.chat.agentic.ToolExecutionPreflight
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.currentCoroutineContext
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

enum class GatewayState { Off, Connecting, On, Retrying, Disconnecting, Failed }

internal object McpGatewayRegistrar {
    private const val HOST = "zafiro.qiaoidea.site"
    private val state = MutableStateFlow(GatewayState.Off)
    val status = state.asStateFlow()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val stop = Channel<Unit>(Channel.CONFLATED)

    private val wake = Channel<Unit>(Channel.CONFLATED)
    private lateinit var preferences: SharedPreferences
    fun init(context: Context) {
        preferences = context.getSharedPreferences("jp-connection", Context.MODE_PRIVATE)
        selected.value = preferences.getStringSet("tools", emptySet()).orEmpty().intersect(controlLabels.keys)
    }
    var windowSeconds: Int
        get() = preferences.getInt("seconds", 30).coerceIn(5, 300)
        set(value) {
            require(value in 5..300)
            preferences.edit().putInt("seconds", value).apply()
        }

    fun needsBall(enabled: Boolean, state: GatewayState) = enabled ||
        state == GatewayState.Connecting || state == GatewayState.On || state == GatewayState.Retrying

    private val retrySeconds = MutableStateFlow(0)
    val countdown = retrySeconds.asStateFlow()
    private val lastFailure = MutableStateFlow(0)
    val failure = lastFailure.asStateFlow()

    fun retry() {
        if (state.value == GatewayState.Retrying) wake.trySend(Unit)
    }

    val controlLabels = mapOf(
        "find_installed_apps" to R.string.mcp_service_tool_find_installed_apps_title,
        "open" to R.string.mcp_service_tool_open_title,
        "screens" to R.string.mcp_service_tool_screens_title,
        "screenshot" to R.string.mcp_service_tool_screenshot_title,
        "screen_operation" to R.string.mcp_service_tool_screen_operation_title,
    )
    private val selected = MutableStateFlow(emptySet<String>())
    val controls = selected.asStateFlow()

    fun selectTool(name: String, enabled: Boolean, disconnect: Boolean = false) {
        if (name !in controlLabels || (name in selected.value) == enabled) return
        if (state.value !in setOf(GatewayState.Off, GatewayState.Failed)) {
            if (!disconnect) return
            toggle(false, "")
        }
        val tools = if (enabled) selected.value + name else selected.value - name
        preferences.edit().remove("resume").putStringSet("tools", tools).apply()
        selected.value = tools
    }

    @Volatile var managingAccess = false
    private val preflight by lazy { ToolExecutionPreflight() }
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
            val allowed = withTimeoutOrNull(9000) {
                !managingAccess && LockState.isUnlocked() &&
                    preflight.evaluate("$tool $args", "JP · $grant · $tool").allowed &&
                    checkGrant?.invoke(grant, tool) == true && LockState.isUnlocked()
            } == true
            if (!allowed || managingAccess || state.value != GatewayState.On) {
                """{"isError":true,"content":[{"type":"text","text":"Locked, managing permissions, denied, expired or confirmation unavailable"}]}"""
            } else adapter.gatewayCall(tool, args, "$session:$grant")
        }.getOrNull()?.takeIf { it.toByteArray().size <= 4 * 1024 * 1024 } ?: failure
        return """{"control":$result}"""
    }

    @Volatile private var checkGrant: ((String, String) -> Boolean)? = null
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
            if (::preferences.isInitialized) preferences.edit().remove("resume").apply()
            if (before == GatewayState.Off || before == GatewayState.Failed) return
            state.update { if (it == GatewayState.Off || it == GatewayState.Failed) it else GatewayState.Disconnecting }
            stop.trySend(Unit)
            wake.trySend(Unit)
        } else if (before == GatewayState.Off || before == GatewayState.Failed) {
            if (state.compareAndSet(before, GatewayState.Connecting)) {
                stop.tryReceive()
                wake.tryReceive()
                lastFailure.value = 0
                scope.launch { maintain(pairing.trim()) }
            }
        }
    }

    private suspend fun maintain(input: String) {
        val epoch = BreenoSelection.scope()
        val binding = epoch + ":" + selected.value.sorted().joinToString(",") + ":"
        // Only remember a continuity ID. A manual restart must reselect the same tools.
        val saved = preferences.getString("resume", null)
        val session = if (input.isBlank() && saved != null && saved.startsWith(binding)) {
            saved.removePrefix(binding)
        } else UUID.randomUUID().toString()
        val seconds = windowSeconds
        var connected = false
        var firstRetry = true
        val network = XRepo.context().getSystemService(ConnectivityManager::class.java)
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) = retry()
            override fun onBlockedStatusChanged(network: Network, blocked: Boolean) {
                if (!blocked) retry()
            }
        }
        val watching = runCatching { network?.registerDefaultNetworkCallback(callback) }.isSuccess
        try {
            while (currentCoroutineContext().isActive && state.value != GatewayState.Disconnecting) {
                if (epoch != BreenoSelection.scope()) break
                val lastAttempt = SystemClock.elapsedRealtime()
                runSession(if (connected) "" else input, session, epoch, seconds)
                if (state.value == GatewayState.On) {
                    connected = true
                    firstRetry = true
                }
                if (!connected || state.value == GatewayState.Disconnecting) break
                if (!state.compareAndSet(GatewayState.On, GatewayState.Retrying) &&
                    !state.compareAndSet(GatewayState.Connecting, GatewayState.Retrying)) break
                // One prompt retry keeps a recent grant inside its window after a short drop.
                val deadline = SystemClock.elapsedRealtime() + if (firstRetry) 1000L else seconds * 1000L
                while (state.value == GatewayState.Retrying) {
                    val left = deadline - SystemClock.elapsedRealtime()
                    if (left <= 0) break
                    retrySeconds.value = ((left + 999) / 1000).toInt()
                    if (withTimeoutOrNull(minOf(left, 1000L)) { wake.receive() } != null) {
                        val cooldown = 1000L - (SystemClock.elapsedRealtime() - lastAttempt)
                        if (cooldown > 0) kotlinx.coroutines.delay(cooldown)
                        wake.tryReceive()
                        break
                    }
                }
                retrySeconds.value = 0
                firstRetry = false
                if (!state.compareAndSet(GatewayState.Retrying, GatewayState.Connecting)) break
            }
        } finally {
            if (watching) runCatching { network?.unregisterNetworkCallback(callback) }
            retrySeconds.value = 0
            state.update { if (it == GatewayState.Disconnecting) GatewayState.Off else GatewayState.Failed }
        }
    }

    internal fun allows(message: String, status: GatewayState) =
        status == GatewayState.On && (message == "device_status" || message == "identify_device")

    private suspend fun runSession(input: String, session: String, epoch: String, seconds: Int) {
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
            val permissions = selected.value
            val tools = mutableListOf("device_status", "identify_device")
            tools.addAll(permissions)
            if (epoch.isNotEmpty()) tools.addAll(com.niki914.zafiro.mcp.service.SelectedMemoryTools.descriptions.keys)
            val owner = UUID.randomUUID().toString()
            val request = Request.Builder().url("wss://$HOST/devices/register/$id")
                .header("X-Zafiro-Owner", owner)
                .header("X-Zafiro-Tools", tools.joinToString(","))
                .header("X-Zafiro-Selection", session)
                .header("X-Zafiro-Window", seconds.toString())
                .header("Authorization", "Bearer $key").build()
            socket = client.newWebSocket(request, object : WebSocketListener() {
                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (!events.trySend(text).isSuccess) webSocket.cancel()
                }
                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    events.close(if (response != null) java.net.ProtocolException() else t)
                }
                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(code, null)
                    events.close()
                }
            })
            check(withTimeoutOrNull(18000) { events.receive() } == "registered")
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
                fun ownerCall(grant: String?, action: String?, tool: String? = null): String {
                    val builder = Request.Builder().url("https://$HOST/devices/register/$id/requests")
                        .header("X-Zafiro-Owner", owner)
                        .header("Authorization", "Bearer $key")
                    if (grant != null && action != null) {
                        val body = buildJsonObject { put("id", grant); put("action", action); if (tool != null) put("tool", tool) }
                        builder.post(body.toString().toRequestBody("application/json".toMediaType()))
                    }
                    return client.newCall(builder.build()).apply { timeout().timeout(4, TimeUnit.SECONDS) }.execute().use { response ->
                        check(response.isSuccessful)
                        checkNotNull(response.body).string()
                    }
                }
                ownerRequest = { grant, action -> ownerCall(grant, action) }
                checkGrant = { grant, tool -> Json.parseToJsonElement(ownerCall(grant, "check", tool))
                    .jsonObject["allowed"]?.jsonPrimitive?.content == "true" }
                check(state.compareAndSet(GatewayState.Connecting, GatewayState.On))
                preferences.edit().putString("resume", epoch + ":" + permissions.sorted().joinToString(",") + ":" + session).apply()
                if (state.value != GatewayState.On) preferences.edit().remove("resume").apply()
            }
            while (state.value == GatewayState.On) {
                val message = select<String?> {
                    stop.onReceive { null }
                    events.onReceiveCatching { it.getOrThrow() }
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
        } catch (e: Exception) {
            if (e is kotlinx.coroutines.CancellationException) throw e
            if (state.value != GatewayState.Disconnecting) lastFailure.value = when (e) {
                is java.net.ProtocolException, is javax.net.ssl.SSLException -> R.string.mcp_gateway_failed
                is java.io.IOException -> R.string.jp_network_lost
                is kotlinx.coroutines.channels.ClosedReceiveChannelException -> R.string.jp_peer_closed
                else -> R.string.mcp_gateway_failed
            }
            // Never log a URL, pairing credential or server-provided error.
        } finally {
            ownerRequest = null
            checkGrant = null
            if (state.value == GatewayState.Disconnecting) socket?.close(4001, "stop")
            else socket?.cancel()
        }
    }
}
