package com.niki914.zafiro.app.ui.model

import com.niki914.zafiro.app.ui.nav.ZafiroSettingsGroup
import com.niki914.zafiro.app.util.SilentLoggerRule
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

// 保护：隐藏整个扩展分组后不应留下空标题，也不能误删其他分组的可见项目。
class SettingsViewModelTest {

    @get:Rule
    val silentLoggerRule = SilentLoggerRule()

    @Test
    fun buildSettingsUiState_excludesHiddenGroupsAndDropsEmptySections() {
        val state = buildSettingsUiState(
            hiddenGroups = setOf(
                ZafiroSettingsGroup.Memory,
                ZafiroSettingsGroup.Mcp,
                ZafiroSettingsGroup.McpService,
                ZafiroSettingsGroup.QuickPrompts,
                ZafiroSettingsGroup.Actions,
                ZafiroSettingsGroup.About,
            )
        )

        assertEquals(5, state.sections.size)
        assertEquals(
            listOf(
                ZafiroSettingsGroup.ModelConfig,
                ZafiroSettingsGroup.ContextInjection,
                ZafiroSettingsGroup.RuntimeControl,
            ),
            state.sections[0].groups,
        )
        assertEquals(
            listOf(
                ZafiroSettingsGroup.Theme,
                ZafiroSettingsGroup.Backup,
                ZafiroSettingsGroup.GeneralSettings,
            ),
            state.sections[1].groups,
        )
        assertEquals(
            listOf(
                ZafiroSettingsGroup.Tools,
                ZafiroSettingsGroup.Skills,
                ZafiroSettingsGroup.Hook,
            ),
            state.sections[2].groups,
        )
        assertEquals(
            listOf(
                ZafiroSettingsGroup.Takeover,
                ZafiroSettingsGroup.ExecutionRules,
                ZafiroSettingsGroup.MaskingRules,
            ),
            state.sections[3].groups,
        )
        assertEquals(
            listOf(ZafiroSettingsGroup.Storage),
            state.sections[4].groups,
        )
    }
}
