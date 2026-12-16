package com.niki914.zafiro.repo

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

// 保护：注册确认前或用户关闭后，迟到的网关请求不能取得设备信息。
class McpGatewayRegistrarTest {
    @Test fun refusesRequestsOutsideRegisteredSession() {
        GatewayState.entries.filter { it != GatewayState.On }.forEach {
            assertFalse(McpGatewayRegistrar.allows("device_status", it))
            assertFalse(McpGatewayRegistrar.allows("identify_device", it))
        }
    }

    @Test fun doesNotForwardArbitraryMethodsToLocalMcp() {
        assertTrue(McpGatewayRegistrar.allows("device_status", GatewayState.On))
        assertFalse(McpGatewayRegistrar.allows("tools/call", GatewayState.On))
        assertFalse(McpGatewayRegistrar.allows("device_status extra", GatewayState.On))
    }
}
