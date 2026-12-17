package com.niki914.zafiro.repo

import android.accessibilityservice.AccessibilityService
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow

/** Main-thread only. No IPC, persisted permission or remote start path. */
internal object BreenoCapture {
    private const val PKG = "com.oplus.aimemory"
    private const val PREFIX = "$PKG:id/"
    private val handler = Handler(Looper.getMainLooper())
    private var deadline = 0L
    private val cards = linkedSetOf<Card>()
    private val expire = Runnable { cancel() }
    private var pending: Runnable? = null
    private val connectionState = MutableStateFlow(false)
    val connected = connectionState.asStateFlow()

    data class Card(val title: String, val body: String)

    fun connection(active: Boolean) {
        connectionState.value = active
        if (!active) cancel()
    }

    fun start() {
        cancel()
        if (!connected.value) return
        deadline = SystemClock.elapsedRealtime() + 60_000
        handler.postDelayed(expire, 60_000)
    }

    fun event(service: AccessibilityService, pkg: CharSequence?) {
        if (deadline == 0L || pkg?.toString() != PKG || pending != null || cards.size >= 20) return
        val task = Runnable {
            pending = null
            if (SystemClock.elapsedRealtime() >= deadline) return@Runnable
            runCatching {
                val root = service.rootInActiveWindow ?: return@runCatching
                if (root.packageName?.toString() != PKG) return@runCatching
                val list = root.findAccessibilityNodeInfosByViewId(PREFIX + "card_recycler_view")
                    .singleOrNull() ?: return@runCatching
                if (!list.isVisibleToUser) return@runCatching
                for (card in list.findAccessibilityNodeInfosByViewId(PREFIX + "analyzing_container")) {
                    if (cards.size >= 20) break
                    if (!card.isVisibleToUser) continue
                    val title = card.field("tv_title") ?: continue
                    val body = card.field("content_text") ?: continue
                    if (title.length <= 120 && body.isNotBlank() && body.length <= 16000) {
                        cards.add(Card(title, body))
                    }
                }
            }
        }
        pending = task
        handler.postDelayed(task, 250)
    }

    private fun AccessibilityNodeInfo.field(name: String): String? =
        findAccessibilityNodeInfosByViewId(PREFIX + name).singleOrNull()
            ?.takeIf { it.packageName?.toString() == PKG && !it.isPassword }?.text?.toString()

    fun finish(): List<Card> {
        val result = if (SystemClock.elapsedRealtime() < deadline) cards.toList() else emptyList()
        cancel()
        return result
    }

    fun cancel() {
        pending?.let { handler.removeCallbacks(it) }
        pending = null
        handler.removeCallbacks(expire)
        deadline = 0L
        cards.clear()
    }
}
