// 保护：检索结果不泄露正文，导出只允许明确指定且仍在选区的记录。
package com.niki914.zafiro.repo

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.*
import org.junit.Test

class BreenoSelectionTest {
    private val records = listOf(BreenoRecord("one", "A", "work", "秘密" + "x".repeat(90)),
        BreenoRecord("two", "B", "work", "another"))
    private fun runTool(op: String, args: String = "{}") =
        selectedResult(records, "breeno_memory_$op", Json.parseToJsonElement(args).jsonObject)?.toString()

    @Test fun searchDoesNotReturnBodies() {
        val hits = runTool("search", """{"query":"秘密"}""")!!
        assertTrue("one" in hits && "two" !in hits && "秘密" !in hits)
        assertFalse("body" in runTool("list")!!)
        assertTrue("x".repeat(90) in runTool("detail", """{"id":"one"}""")!!)
        assertTrue("another" !in runTool("export", """{"ids":["one"]}""")!!)
        assertTrue("work" in runTool("categories")!!)
        assertTrue("selectedCount" in runTool("status")!!)
    }

    @Test fun invalidSelectionsFailClosed() {
        for (ids in listOf("[]", """["one","one"]""", """["one","missing"]""")) {
            assertNull(runTool("export", """{"ids":$ids}"""))
        }
        assertNull(runTool("detail", """{"id":"two","extra":true}"""))
        assertNull(runTool("search", """{"query":" "}"""))
        assertNull(runTool("delete"))
    }
}
