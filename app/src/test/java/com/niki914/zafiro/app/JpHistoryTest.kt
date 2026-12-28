package com.niki914.zafiro.app

import org.junit.Assert.assertEquals
import org.junit.Test

class JpHistoryTest {
    @Test fun combinesGrantsWithoutLosingRepeatedCallsOrMixingAgents() {
        fun grant(id: String, name: String, vararg times: Long) =
            JpGrant(id, name, "", emptyList(), "revoked", 0, false,
                history = times.map { JpEvent(it, "device_status", "", "ok") })
        val history = callsByAgent(listOf(grant("a", "one", 1, 1), grant("b", "one", 2),
            grant("c", "One", 3), grant("d", "empty")))
        assertEquals(setOf("one", "One"), history.keys)
        assertEquals(listOf("b", "a", "a"), history.getValue("one").map { it.grantId })
    }
}
