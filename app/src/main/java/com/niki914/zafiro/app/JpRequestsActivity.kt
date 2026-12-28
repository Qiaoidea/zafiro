package com.niki914.zafiro.app

import android.app.KeyguardManager
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.viewModelScope
import com.niki914.uikit.base.BaseTheme
import com.niki914.uikit.button.ZafiroButton
import com.niki914.zafiro.repo.GatewayState
import com.niki914.zafiro.repo.McpGatewayRegistrar
import java.text.DateFormat
import java.util.Date
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import com.niki914.uikit.control.ZafiroSwitch
import androidx.compose.ui.Alignment
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

@Serializable
internal data class JpGrant(val id: String, val agent: String, val purpose: String,
    val tools: List<String>, val state: String, val until: Long, val canApprove: Boolean)

@Serializable
internal data class JpInbox(val device: String, val requests: List<JpGrant>)

internal class JpRequestsModel : ViewModel() {
    var inbox by mutableStateOf<JpInbox?>(null)
        private set
    var busy by mutableStateOf(false)
        private set
    var notice by mutableIntStateOf(0)
    var confirming: JpGrant? = null

    fun register(enabled: Boolean) {
        notice = 0
        inbox = null
        McpGatewayRegistrar.toggle(enabled, "")
    }

    fun load(row: JpGrant? = null, action: String? = null) {
        if (busy || confirming != null) return
        if (McpGatewayRegistrar.status.value != GatewayState.On) {
            inbox = null
            return
        }
        busy = true
        viewModelScope.launch {
            try {
                val raw = McpGatewayRegistrar.requests(row?.id, action)
                inbox = Json.decodeFromString<JpInbox>(raw)
                if (action != null) notice = R.string.jp_owner_done
                else if (notice == R.string.jp_owner_error) notice = 0
            } catch (_: Exception) {
                inbox = null
                notice = R.string.jp_owner_error
            } finally {
                busy = false
            }
        }
    }
}

class JpRequestsActivity : ComponentActivity() {
    private val model by viewModels<JpRequestsModel>()
    private val verify = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        val row = model.confirming
        model.confirming = null
        if (it.resultCode == RESULT_OK && row != null) model.load(row, "approve")
    }

    @Suppress("DEPRECATION")
    private fun approve(row: JpGrant) {
        val intent = getSystemService(KeyguardManager::class.java)
            .createConfirmDeviceCredentialIntent(getString(R.string.jp_owner_approve),
                "${row.agent} · ${row.id}\n${row.tools.joinToString()}")
        if (intent == null) {
            model.notice = R.string.jp_owner_lock
            return
        }
        model.confirming = row
        verify.launch(intent)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.RESUMED) {
                McpGatewayRegistrar.status.collectLatest { state ->
                    model.load()
                    while (state == GatewayState.On) {
                        delay(8000)
                        model.load()
                    }
                }
            }
        }
        setContent {
            BaseTheme {
                val state by McpGatewayRegistrar.status.collectAsState()
                val tools by McpGatewayRegistrar.controls.collectAsState()
                val inbox = model.inbox
                val full = Modifier.fillMaxWidth()
                LazyColumn(Modifier.fillMaxSize().safeDrawingPadding().padding(18.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    item {
                        Text(stringResource(R.string.jp_owner_title), style = MaterialTheme.typography.headlineSmall)
                    }
                    item {
                        Row(full, verticalAlignment = Alignment.CenterVertically) {
                            Text(stringResource(R.string.mcp_gateway_toggle), Modifier.weight(1f))
                            ZafiroSwitch(state == GatewayState.On || state == GatewayState.Disconnecting,
                                model::register, enabled = state != GatewayState.Connecting &&
                                    state != GatewayState.Disconnecting)
                        }
                        if (tools.isNotEmpty()) Text(tools.joinToString())
                    }
                    if (state != GatewayState.On) {
                        item {
                            Text(stringResource(when (state) {
                                GatewayState.Failed -> R.string.mcp_gateway_failed
                                GatewayState.Off -> R.string.jp_owner_off
                                else -> R.string.mcp_gateway_busy
                            }))
                            ZafiroButton("← " + stringResource(R.string.ui_settings_mcp_service),
                                { finish() }, full)
                        }
                    } else {
                        item {
                            ZafiroButton(stringResource(R.string.jp_owner_refresh), { model.load() }, full,
                                enabled = !model.busy)
                            if (model.notice != 0) Text(stringResource(model.notice))
                        }
                        if (inbox != null) {
                            item {
                                Text(inbox.device + " · " + stringResource(R.string.jp_owner_info))
                                if (inbox.requests.isEmpty()) Text(stringResource(R.string.jp_owner_empty))
                            }
                            items(inbox.requests, key = { it.id }) { row ->
                                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    val pending = row.state == "pending"
                                    Text(row.agent + " · " + stringResource(if (pending)
                                        R.string.jp_owner_pending else R.string.jp_owner_active),
                                        style = MaterialTheme.typography.titleMedium)
                                    Text(row.id + " · " + DateFormat.getDateTimeInstance().format(Date(row.until * 1000)))
                                    Text(row.purpose)
                                    row.tools.forEach { name ->
                                        val label = McpGatewayRegistrar.controlLabels[name]
                                        Text(if (label == null) name else stringResource(label) + " · " + name)
                                    }
                                    if (pending) {
                                        ZafiroButton(stringResource(R.string.jp_owner_approve),
                                            { approve(row) }, full, enabled = row.canApprove && !model.busy)
                                    }
                                    ZafiroButton(stringResource(if (pending) R.string.jp_owner_deny else R.string.jp_owner_revoke),
                                        { model.load(row, if (pending) "deny" else "withdraw") }, full,
                                        enabled = !model.busy, containerColor = MaterialTheme.colorScheme.errorContainer,
                                        contentColor = MaterialTheme.colorScheme.onErrorContainer)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
