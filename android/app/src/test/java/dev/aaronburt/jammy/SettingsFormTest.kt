package dev.aaronburt.jammy

import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import dev.aaronburt.jammy.settings.Notifications
import dev.aaronburt.jammy.settings.Page
import dev.aaronburt.jammy.settings.SettingsModel
import dev.aaronburt.jammy.settings.SettingsScreen
import dev.aaronburt.jammy.settings.SettingsState
import dev.aaronburt.jammy.settings.Skill
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * The pages with forms on them compose. Their pop-up forms are not opened here:
 * a text field in a dialog never goes idle under Robolectric, so e2e/run.sh
 * opens one on an emulator instead.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [36], qualifiers = "w393dp-h852dp-xhdpi")
class SettingsFormTest {
    @get:Rule
    val compose = createComposeRule()

    private fun show(state: SettingsState, expect: String) {
        val model = SettingsModel(CoroutineScope(Job()), { null }, initial = state)
        compose.setContent { SettingsScreen(state, model) }
        compose.onNodeWithText(expect).assertExists()
    }

    @Test
    fun notifications() =
        show(SettingsState(page = Page.NOTIFICATIONS, notifications = Notifications("https://ntfy.sh/t")), "Send test")

    @Test
    fun aSkill() =
        show(SettingsState(page = Page.SKILL, skill = Skill("notes", "Takes notes", "Write it down.")), "Delete skill")
}
