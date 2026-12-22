package dev.aaronburt.jammy

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.Transcript
import dev.aaronburt.jammy.settings.LocalToolCalls
import dev.aaronburt.jammy.settings.ToolCalls
import dev.aaronburt.jammy.ui.App
import dev.aaronburt.jammy.ui.JammyTheme
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** The "tool calls in chats" setting. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], qualifiers = "w393dp-h852dp-xhdpi")
class ToolCallsTest {
    @get:Rule
    val compose = createComposeRule()

    private val state = AppState(
        phase = Phase.READY,
        connected = true,
        chat = ChatState(
            "1",
            Transcript(listOf(ChatItem.User("How full is the disk?"), ChatItem.Tool("c1", "shell_exec", "df -h", "30% used"))),
            syncing = false,
        ),
    )

    private fun show(choice: ToolCalls) = compose.setContent {
        JammyTheme {
            CompositionLocalProvider(LocalToolCalls provides choice) { App(state, object : Actions {}) }
        }
    }

    @Test
    fun hiddenShowsNoSteps() {
        show(ToolCalls.HIDDEN)
        compose.onNodeWithText("df -h").assertDoesNotExist()
        compose.onNodeWithText("30% used").assertDoesNotExist()
        compose.onNodeWithText("How full is the disk?").assertExists()
    }

    @Test
    fun collapsedKeepsTheOutputClosed() {
        show(ToolCalls.COLLAPSED)
        compose.onNodeWithText("df -h").assertDoesNotExist()
    }

    @Test
    fun expandedShowsTheOutput() {
        show(ToolCalls.EXPANDED)
        compose.onNodeWithText("30% used").assertExists()
    }
}
