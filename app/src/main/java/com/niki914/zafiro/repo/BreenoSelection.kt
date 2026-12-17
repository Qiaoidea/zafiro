package com.niki914.zafiro.repo

import android.util.AtomicFile
import com.niki914.zafiro.mcp.service.SelectedMemoryTools
import java.io.File
import java.util.UUID
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.*

@Serializable
internal data class BreenoRecord(val id: String, val title: String, val category: String, val body: String)

internal object BreenoSelection : SelectedMemoryTools {
    private lateinit var file: AtomicFile
    private var readable = true
    private var items = emptyList<BreenoRecord>()
    private var session = ""
    private var loopback = false

    @Synchronized fun init(dir: File) {
        if (::file.isInitialized) return
        file = AtomicFile(File(dir, "breeno-selected.json"))
        if (file.baseFile.exists()) {
            runCatching {
                items = Json.decodeFromString(file.readFully().decodeToString())
            }.onFailure { readable = false }
        }
    }

    @Synchronized fun records() = items.toList()
    @Synchronized fun scope() = session
    @Synchronized fun sharing() = session.isNotEmpty()
    @Synchronized fun local() = loopback
    override fun enabled() = local()

    @Synchronized fun setLocal(enabled: Boolean) {
        loopback = enabled && items.isNotEmpty()
    }

    @Synchronized fun setSharing(enabled: Boolean) {
        if (enabled == sharing()) return
        session = if (enabled && items.isNotEmpty()) UUID.randomUUID().toString() else ""
        McpGatewayRegistrar.toggle(false, "")
    }

    private fun save(records: List<BreenoRecord>): Boolean {
        if (!readable) return false
        setSharing(false)
        setLocal(false)
        return runCatching {
            val out = file.startWrite()
            try {
                out.write(Json.encodeToString(records).encodeToByteArray())
                file.finishWrite(out)
            } catch (e: Exception) {
                file.failWrite(out)
                throw e
            }
            items = records
        }.isSuccess
    }

    @Synchronized fun add(title: String, category: String, body: String): Boolean {
        if (items.size >= 100 || title.length > 120 || category.length > 48 ||
            body.isBlank() || body.length > 16000) return false
        val record = BreenoRecord(UUID.randomUUID().toString(), title.trim().ifEmpty {
            body.trim().lineSequence().first().take(60)
        }, category.trim(), body)
        return save(listOf(record) + items)
    }

    @Synchronized fun remove(id: String) = save(items.filterNot { it.id == id })
    @Synchronized fun clear() = save(emptyList())

    @Synchronized override fun call(name: String, arguments: JsonObject): JsonObject? =
        if (loopback) selectedResult(items, name, arguments) else null

    @Synchronized fun remote(epoch: String, message: String): String {
        val result = runCatching {
            require(epoch.isNotEmpty() && session == epoch)
            val request = Json.parseToJsonElement(message).jsonObject
            selectedResult(items, request.getValue("tool").jsonPrimitive.content,
                request.getValue("arguments").jsonObject)
        }.getOrNull()
        return buildJsonObject { put("selected", result ?: JsonNull) }.toString()
    }
}

internal fun selectedResult(items: List<BreenoRecord>, name: String, args: JsonObject): JsonObject? {
    fun metadata(rows: List<BreenoRecord>) = buildJsonObject {
        putJsonArray("items") {
            rows.forEach { row -> addJsonObject {
                put("id", row.id)
                put("title", row.title)
                put("category", row.category)
            } }
        }
    }
    fun text(v: JsonElement?) = (v as? JsonPrimitive)?.takeIf { it.isString }?.content
    val operation = name.removePrefix(SelectedMemoryTools.PREFIX)
    if (name !in SelectedMemoryTools.descriptions) return null
    if (operation in listOf("status", "list", "categories") && args.isNotEmpty()) return null
    return when (operation) {
        "status" -> buildJsonObject { put("selectedCount", items.size); put("source", "user_selected") }
        "list" -> metadata(items)
        "categories" -> buildJsonObject {
            put("categories", Json.encodeToJsonElement(items.groupingBy { it.category }.eachCount()))
        }
        "search" -> {
            val q = text(args["query"])?.trim() ?: return null
            if (args.size != 1 || q.length !in 1..128) return null
            metadata(items.filter { listOf(it.title, it.category, it.body).any { value -> value.contains(q, true) } })
        }
        "detail" -> {
            if (args.size != 1) return null
            val row = items.find { it.id == text(args["id"]) } ?: return null
            Json.encodeToJsonElement(row).jsonObject
        }
        "export" -> {
            val ids = args["ids"] as? JsonArray ?: return null
            if (args.size != 1 || ids.size !in 1..5 || ids.distinct().size != ids.size) return null
            val rows = ids.map { id -> items.find { it.id == text(id) } ?: return null }
            buildJsonObject { put("items", Json.encodeToJsonElement(rows)) }
        }
        else -> null
    }
}
