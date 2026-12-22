package dev.aaronburt.jammy

import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import com.github.takahirom.roborazzi.captureRoboImage
import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.Transcript
import dev.aaronburt.jammy.net.Approval
import dev.aaronburt.jammy.net.Attachment
import dev.aaronburt.jammy.net.PinnedApp
import dev.aaronburt.jammy.net.Job
import dev.aaronburt.jammy.net.Session
import dev.aaronburt.jammy.ui.App
import dev.aaronburt.jammy.ui.JammyTheme
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/** Draws each screen with sample data into build/screenshots, no emulator needed. */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [36], qualifiers = "w393dp-h852dp-xhdpi")
class ScreenshotTest {
    @get:Rule
    val compose = createComposeRule()

    private val sessions = listOf(
        Session("1", "Plan the garden watering", "opencode", "deepseek-v4.1-flash", updatedAt = "2026-12-20T09:30:00Z"),
        Session("2", "[cron] Morning news", "opencode", "deepseek-v4.1-flash", updatedAt = "2026-12-19T08:00:00Z"),
        Session("3", "Why is my build slow?", "opencode", "deepseek-v4.1-flash", updatedAt = "2026-12-18T17:12:00Z"),
    )
    private val ready = AppState(phase = Phase.READY, connected = true, sessions = sessions, address = "https://jammy.example.com/")

    private fun capture(name: String, state: AppState, dark: Boolean = false) {
        compose.setContent { JammyTheme(dark) { App(state, object : Actions {}) } }
        compose.onRoot().captureRoboImage("build/screenshots/$name.png")
    }

    @Test
    fun signIn() = capture("sign-in", AppState(phase = Phase.SIGNED_OUT))

    @Test
    fun chats() {
        capture("chats", ready)
        // Screen readers, and the emulator test, find the button by this.
        compose.onNodeWithContentDescription("New chat").assertExists()
    }

    @Test
    fun chat() = capture(
        "chat",
        ready.copy(
            chat = ChatState(
                "1",
                Transcript(
                    listOf(
                        ChatItem.User("How full is the workspace disk?"),
                        ChatItem.Reply("I'll check.", saved = true),
                        ChatItem.Tool("c1", "shell_exec", "df -h /workspace", "Filesystem Size Used\n/dev/sda1 40G 12G\n[exit 0]"),
                        ChatItem.Reply("The workspace is **30% full**:\n\n- 12 GB used\n- 28 GB free\n\n```\ndu -sh /workspace/*\n```", saved = true),
                        ChatItem.User("Clear the cache too"),
                        ChatItem.Approval("a1", "shell_exec", "rm -rf /workspace/.cache", "Deletes files."),
                    ),
                    running = true,
                ),
                syncing = false,
            ),
        ),
    )

    @Test
    fun approvals() = capture(
        "approvals",
        ready.copy(tab = Tab.APPROVALS, approvals = listOf(Approval("a1", "2", "Morning news", "web_fetch", "https://example.com/today"))),
        dark = true,
    )

    @Test
    fun jobs() = capture(
        "jobs",
        ready.copy(
            tab = Tab.JOBS,
            jobs = listOf(
                Job("j1", "Morning news", "CRON_TZ=Europe/London 0 8 * * *", "Summarise the news", enabled = true, lastRunAt = "2026-12-19T08:00:00Z", lastStatus = "ok"),
                Job("j2", "Check the backups", "0 3 * * 1", "Check", enabled = false),
            ),
        ),
    )

    @Test
    fun apps() = capture(
        "apps",
        ready.copy(
            tab = Tab.APPS,
            apps = listOf(PinnedApp("a1", "Garden tracker", schedule = "0 7 * * *"), PinnedApp("a2", "Reading list")),
        ),
    )

    @Test
    fun htmlInAReply() {
        val reply = "## This week\n\nSome <b>bold</b> words.\n\n<div class=\"note\">\nA block of HTML\n</div>\n\nAfter it."
        capture(
            "html-in-reply",
            ready.copy(
                chat = ChatState(
                    "1",
                    Transcript(
                        listOf(
                            ChatItem.Reply(reply, saved = true),
                            ChatItem.Tool("c1", "attach_file", "report.html", "attached", listOf(Attachment("report.html", "/workspace/uploads/a-report.html", "text/html"))),
                        ),
                    ),
                    syncing = false,
                ),
            ),
        )
        // Shown as written, not dropped and not rendered. Markdown is parsed off the main thread.
        compose.waitUntil(5000) { compose.onAllNodesWithText("A block of HTML", substring = true).fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("Some <b>bold</b> words.").assertExists()
        compose.onNodeWithText("<div class=\"note\">", substring = true).assertExists()
        compose.onNodeWithText("After it.").assertExists()
        compose.onNodeWithText("Open report.html").assertExists()
        compose.onRoot().captureRoboImage("build/screenshots/html-in-reply.png")
    }

    @Test
    fun more() = capture("more", ready.copy(tab = Tab.MORE))
}
