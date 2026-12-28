package com.niki914.zafiro.app

import android.app.KeyguardManager
import android.os.Bundle
import androidx.compose.material3.TextButton
import com.niki914.uikit.textfield.ZafiroOutlinedTextField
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
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.material3.Surface
import androidx.compose.material3.HorizontalDivider
import com.niki914.uikit.infra.component.SettingToggleItem
import com.niki914.uikit.infra.component.SettingsConnectedGroup
import com.niki914.uikit.infra.component.settings.item.SettingCardItem
import com.niki914.uikit.infra.component.settings.item.SettingExpandableSlot
import com.niki914.uikit.infra.component.settings.item.SettingTrailingSlot
import androidx.compose.ui.Alignment
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

@Serializable
internal data class JpEvent(val at: Long, val tool: String, val op: String, val result: String)

@Serializable
internal data class JpGrant(val id: String, val agent: String, val purpose: String,
    val tools: List<String>, val state: String, val until: Long, val canApprove: Boolean,
    val approvedBy: String = "", val changedBy: String = "", val history: List<JpEvent>? = null)

@Serializable
internal data class JpInbox(val device: String, val requests: List<JpGrant>)

internal data class JpCall(val grantId: String, val event: JpEvent)

internal fun callsByAgent(grants: List<JpGrant>) = grants.groupBy { it.agent }
    .mapValues { (_, rows) ->
        rows.flatMap { row -> row.history.orEmpty().map { JpCall(row.id, it) } }
            .sortedByDescending { it.event.at }
    }.filterValues { it.isNotEmpty() }

internal class JpRequestsModel : ViewModel() {
    var inbox by mutableStateOf<JpInbox?>(null)
        private set
    var busy by mutableStateOf(false)
        private set
    var notice by mutableIntStateOf(0)
    var confirming: JpGrant? = null

    var seconds by mutableStateOf(McpGatewayRegistrar.windowSeconds.toString())
        private set

    fun changeWindow(value: String) {
        if (value.length > 3 || value.any { !it.isDigit() }) return
        seconds = value
        value.toIntOrNull()?.takeIf { it in 5..300 }?.let { McpGatewayRegistrar.windowSeconds = it }
    }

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

    override fun onStart() {
        super.onStart()
        McpGatewayRegistrar.managingAccess = true
    }

    override fun onStop() {
        McpGatewayRegistrar.managingAccess = false
        super.onStop()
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
                var agent by rememberSaveable { mutableStateOf("") }
                val rows = remember(inbox, agent) {
                    inbox?.requests.orEmpty().filter { it.agent.contains(agent.trim(), ignoreCase = true) }
                }
                val calls = remember(rows) { callsByAgent(rows) }
                val editable = state == GatewayState.Off || state == GatewayState.Failed
                val full = Modifier.fillMaxWidth()
                Surface(Modifier.fillMaxSize()) {
                    LazyColumn(Modifier.safeDrawingPadding().imePadding(),
                        contentPadding = PaddingValues(16.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        item {
                            Row(full, verticalAlignment = Alignment.CenterVertically) {
                                TextButton(onClick = { finish() }) { Text("← " + stringResource(R.string.ui_settings_mcp_service)) }
                                Spacer(Modifier.weight(1f))
                                if (state == GatewayState.On) TextButton(onClick = { model.load() }, enabled = !model.busy) {
                                    Text(stringResource(R.string.jp_owner_refresh))
                                }
                            }
                            Text(stringResource(R.string.jp_owner_title), style = MaterialTheme.typography.headlineMedium)
                        }
                        item {
                            SettingsConnectedGroup(title = stringResource(R.string.mcp_gateway_title)) {
                                item { shape, standalone, _ ->
                                    SettingToggleItem(
                                        title = stringResource(R.string.mcp_gateway_toggle),
                                        description = tools.joinToString().ifBlank { null },
                                        checked = !editable,
                                        onCheckedChange = model::register,
                                        enabled = state != GatewayState.Disconnecting &&
                                            (!editable || model.seconds.toIntOrNull() in 5..300),
                                        shape = shape, isStandaloneCard = standalone,
                                    )
                                }
                            }
                        }
                        if (state != GatewayState.On) {
                            item {
                                Text(stringResource(R.string.jp_window))
                                if (editable) {
                                    ZafiroOutlinedTextField(model.seconds, model::changeWindow, full, singleLine = true)
                                } else Text(model.seconds + " s")
                                if (state == GatewayState.Retrying) {
                                    ZafiroButton(stringResource(R.string.jp_now), McpGatewayRegistrar::retry, full)
                                }
                                Text(stringResource(when (state) {
                                    GatewayState.Retrying -> R.string.jp_retrying
                                    GatewayState.Failed -> R.string.mcp_gateway_failed
                                    GatewayState.Off -> R.string.jp_owner_off
                                    else -> R.string.mcp_gateway_busy
                                }))
                            }
                        } else {
                            if (model.notice != 0) item { Text(stringResource(model.notice)) }
                            if (inbox != null) {
                                item {
                                    Text(inbox.device + " · " + stringResource(R.string.jp_owner_info),
                                        style = MaterialTheme.typography.bodySmall)
                                    Spacer(Modifier.height(8.dp))
                                    ZafiroOutlinedTextField(agent, { agent = it }, full, singleLine = true,
                                        placeholder = stringResource(R.string.jp_filter))
                                }
                                if (rows.isEmpty()) item { Text(stringResource(R.string.jp_owner_empty)) }
                                val (pending, decided) = rows.partition { it.state == "pending" }
                                items(pending, key = { it.id }) { GrantCard(it) }
                                if (calls.isNotEmpty()) {
                                    item { Text(stringResource(R.string.jp_history, calls.values.sumOf { it.size }),
                                        style = MaterialTheme.typography.titleMedium) }
                                    items(calls.keys.toList(), key = { "calls:" + it }) { name ->
                                        CallHistory(name, calls.getValue(name))
                                    }
                                }
                                if (decided.isNotEmpty()) {
                                    item { Text(stringResource(R.string.jp_grants), style = MaterialTheme.typography.titleMedium) }
                                    items(decided, key = { it.id }) { GrantCard(it) }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    @Composable
    private fun GrantCard(row: JpGrant) {
        val full = Modifier.fillMaxWidth()
        var expanded by rememberSaveable { mutableStateOf(false) }
        val pending = row.state == "pending"
        val active = row.state == "active" || row.state == "approved"
        val label = when (row.state) {
            "pending" -> R.string.jp_owner_pending
            "approved" -> R.string.jp_approved
            "active" -> R.string.jp_owner_active
            "denied" -> R.string.jp_denied
            "revoked" -> R.string.jp_revoked
            else -> R.string.jp_expired
        }
        SettingCardItem(
            title = row.agent + " · " + stringResource(label),
            summary = row.id + " · " + formatTime(row.until),
            isStandaloneCard = true,
            isExpanded = expanded,
            onExpandedChange = { expanded = it },
            trailingSlot = SettingTrailingSlot.Chevron(if (expanded) 90f else 0f),
            expandableSlot = SettingExpandableSlot.Custom {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (row.approvedBy.isNotEmpty() || row.changedBy.isNotEmpty()) {
                        Text(stringResource(R.string.jp_origin, row.approvedBy.ifEmpty { "—" },
                            row.changedBy.ifEmpty { "—" }))
                    }
                    Text(row.purpose)
                    row.tools.forEach { name ->
                        val label = McpGatewayRegistrar.controlLabels[name]
                        Text(if (label == null) name else stringResource(label) + " · " + name)
                    }
                    if (pending) {
                        ZafiroButton(stringResource(R.string.jp_owner_approve),
                            { approve(row) }, full, enabled = row.canApprove && !model.busy)
                    }
                    if (pending || active) ZafiroButton(stringResource(if (pending) R.string.jp_owner_deny else R.string.jp_owner_revoke),
                        { model.load(row, if (pending) "deny" else "withdraw") }, full,
                        enabled = !model.busy, containerColor = MaterialTheme.colorScheme.errorContainer,
                        contentColor = MaterialTheme.colorScheme.onErrorContainer)
                }
            },
        )
    }
}

private fun formatTime(seconds: Long): String =
    DateFormat.getDateTimeInstance().format(Date(seconds * 1000))

@Composable
private fun CallHistory(agent: String, calls: List<JpCall>) {
    var expanded by rememberSaveable { mutableStateOf(false) }
    SettingCardItem(
        title = agent,
        summary = stringResource(R.string.jp_history, calls.size) + " · " + formatTime(calls.first().event.at),
        isStandaloneCard = true,
        isExpanded = expanded,
        onExpandedChange = { expanded = it },
        trailingSlot = SettingTrailingSlot.Chevron(if (expanded) 90f else 0f),
        expandableSlot = SettingExpandableSlot.Custom {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                calls.forEachIndexed { index, (grantId, event) ->
                    if (index > 0) HorizontalDivider()
                    Text(listOf(event.tool, event.op, event.result).filter { it.isNotBlank() }.joinToString(" · "),
                        style = MaterialTheme.typography.titleSmall)
                    Text(formatTime(event.at) + " · " + grantId,
                        style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        },
    )
}
