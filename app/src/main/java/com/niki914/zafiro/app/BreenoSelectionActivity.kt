package com.niki914.zafiro.app

import android.content.Intent
import android.provider.Settings
import androidx.lifecycle.viewModelScope
import com.niki914.zafiro.repo.BreenoCapture
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.viewModels
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import com.niki914.uikit.base.BaseTheme
import com.niki914.uikit.button.ZafiroButton
import com.niki914.uikit.control.ZafiroSwitch
import com.niki914.uikit.textfield.ZafiroOutlinedTextField
import com.niki914.zafiro.repo.BreenoRecord
import com.niki914.zafiro.repo.BreenoSelection

class BreenoSelectionActivity : ComponentActivity() {
    private val model by viewModels<BreenoSelectionModel>()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(android.view.WindowManager.LayoutParams.FLAG_SECURE)
        if (savedInstanceState == null && intent.action == Intent.ACTION_SEND && intent.type == "text/plain") {
            // Strip spans and never follow URIs or accept sharing flags from the sender.
            runCatching {
                model.body = intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString().orEmpty()
                model.heading = intent.getStringExtra(Intent.EXTRA_SUBJECT).orEmpty()
            }
        }
        setContent {
            BaseTheme {
                val full = Modifier.fillMaxWidth()
                Column(
                    full.safeDrawingPadding().imePadding().verticalScroll(rememberScrollState()).padding(20.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp)
                ) {
                    Text(stringResource(R.string.breeno_title), style = MaterialTheme.typography.headlineSmall)
                    Text(stringResource(R.string.breeno_help), color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Row(full, verticalAlignment = Alignment.CenterVertically) {
                        Text(stringResource(R.string.breeno_share), Modifier.weight(1f))
                        ZafiroSwitch(model.sharing, model::share)
                    }
                    Row(full, verticalAlignment = Alignment.CenterVertically) {
                        Text(stringResource(R.string.breeno_local), Modifier.weight(1f))
                        ZafiroSwitch(model.local, model::shareLocal)
                    }
                    Text(stringResource(R.string.breeno_scan_help))
                    val connected by model.connected.collectAsState()
                    if (!connected && model.candidates == null) {
                        ZafiroButton(stringResource(R.string.breeno_access), {
                            startActivity(Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS))
                        }, full)
                    } else if (model.scanning || model.candidates != null) {
                        ZafiroButton(stringResource(R.string.breeno_discard), model::discard, full)
                    } else {
                        ZafiroButton(stringResource(R.string.breeno_scan), {
                            model.startScan()
                            startActivity(Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME))
                        }, full)
                    }
                    model.candidates?.let { cards ->
                        Text(stringResource(R.string.breeno_count, cards.size))
                        cards.forEach { card ->
                            Text(card.title, style = MaterialTheme.typography.titleMedium)
                            Text(card.body)
                            ZafiroButton(stringResource(R.string.breeno_add), { model.select(card) }, full)
                        }
                    }
                    ZafiroOutlinedTextField(model.heading, { model.heading = it }, full,
                        placeholder = stringResource(R.string.breeno_heading), singleLine = true)
                    ZafiroOutlinedTextField(model.category, { model.category = it }, full,
                        placeholder = stringResource(R.string.breeno_category), singleLine = true)
                    ZafiroOutlinedTextField(model.body, { model.body = it }, full,
                        placeholder = stringResource(R.string.breeno_body), minLines = 4, maxLines = 10)
                    if (model.failed) {
                        Text(stringResource(R.string.breeno_error), color = MaterialTheme.colorScheme.error)
                    }
                    ZafiroButton(stringResource(R.string.breeno_add), model::add, full,
                        enabled = model.body.isNotBlank())
                    Text(stringResource(R.string.breeno_selected, model.records.size),
                        style = MaterialTheme.typography.titleMedium)
                    model.records.forEach { record ->
                        Row(full, verticalAlignment = Alignment.CenterVertically) {
                            Text(record.title, Modifier.weight(1f).padding(end = 8.dp))
                            ZafiroButton(stringResource(R.string.breeno_remove), { model.remove(record.id) },
                                modifier = Modifier.weight(0.7f), buttonHeight = 48.dp,
                                containerColor = MaterialTheme.colorScheme.errorContainer,
                                contentColor = MaterialTheme.colorScheme.onErrorContainer)
                        }
                    }
                    if (model.records.isNotEmpty()) {
                        ZafiroButton(stringResource(if (model.confirmClear) R.string.breeno_confirm else R.string.breeno_clear),
                            model::clear, full, containerColor = MaterialTheme.colorScheme.error,
                            contentColor = MaterialTheme.colorScheme.onError)
                    }
                }
            }
        }
    }

    override fun onResume() {
        super.onResume()
        model.resume()
    }
}

internal class BreenoSelectionModel : ViewModel() {
    var heading by mutableStateOf("")
    var category by mutableStateOf("")
    var body by mutableStateOf("")
    var records by mutableStateOf(emptyList<BreenoRecord>())
        private set
    var sharing by mutableStateOf(false)
        private set
    var local by mutableStateOf(false)
        private set
    var failed by mutableStateOf(false)
        private set
    var confirmClear by mutableStateOf(false)
        private set

    val connected = BreenoCapture.connected
    var scanning by mutableStateOf(false)
        private set
    var candidates by mutableStateOf<List<BreenoCapture.Card>?>(null)
        private set
    private var expiry: Job? = null

    fun startScan() {
        discard()
        scanning = true
        BreenoCapture.start()
    }

    fun resume() {
        if (scanning) {
            scanning = false
            candidates = BreenoCapture.finish().filterNot { card ->
                BreenoSelection.records().any { it.body == card.body && it.title == card.title }
            }
            expiry = viewModelScope.launch {
                delay(300_000)
                discard()
            }
        }
        refresh()
    }

    fun select(card: BreenoCapture.Card) {
        if (candidates?.contains(card) != true) return
        failed = !BreenoSelection.add(card.title, "Breeno UI", card.body)
        if (!failed) candidates = candidates?.minus(card)
        refresh()
    }

    fun discard() {
        expiry?.cancel()
        if (scanning) BreenoCapture.cancel()
        scanning = false
        candidates = null
    }

    override fun onCleared() = discard()

    private fun refresh() {
        confirmClear = false
        records = BreenoSelection.records()
        sharing = BreenoSelection.sharing()
        local = BreenoSelection.local()
    }

    fun share(enabled: Boolean) {
        BreenoSelection.setSharing(enabled)
        refresh()
    }

    fun shareLocal(enabled: Boolean) {
        BreenoSelection.setLocal(enabled)
        refresh()
    }

    fun add() {
        failed = !BreenoSelection.add(heading, category, body)
        if (failed) return
        heading = ""
        category = ""
        body = ""
        refresh()
    }

    fun remove(id: String) {
        failed = !BreenoSelection.remove(id)
        refresh()
    }

    fun clear() {
        if (!confirmClear) {
            confirmClear = true
            return
        }
        failed = !BreenoSelection.clear()
        refresh()
    }
}
