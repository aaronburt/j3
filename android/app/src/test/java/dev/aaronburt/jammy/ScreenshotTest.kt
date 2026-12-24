package dev.aaronburt.jammy

import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import com.github.takahirom.roborazzi.captureRoboImage
import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.net.Card
import dev.aaronburt.jammy.net.CardAnswer
import dev.aaronburt.jammy.net.CardField
import dev.aaronburt.jammy.net.CardOption
import dev.aaronburt.jammy.net.CardSection
import dev.aaronburt.jammy.net.GoalNote
import dev.aaronburt.jammy.net.GoalStep
import dev.aaronburt.jammy.net.Goal
import dev.aaronburt.jammy.net.ActivityEntry
import com.github.takahirom.roborazzi.captureScreenRoboImage
import com.github.takahirom.roborazzi.ExperimentalRoborazziApi
import androidx.compose.ui.test.performClick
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

    private val question = Card(
        "c1", "question", "Which backups should go?",
        options = listOf(CardOption("Keep them all"), CardOption("Delete the old ones", "Frees 40 GB")),
        state = "open",
    )
    private val form = Card(
        "c2", "form", "A few details for the quotes",
        fields = listOf(
            CardField("When", "date", "2027-01-12"),
            CardField("Rooms", "number", "3", 1.0, 9.0, 1.0),
            CardField("Budget", "slider", "1200", 500.0, 3000.0, 100.0, "£"),
            CardField("Time", "pick", "Morning", choices = listOf("Morning", "Afternoon", "Evening")),
        ),
        state = "open",
    )
    private val summary = Card(
        "c3", "summary", "The mid-range paint is the one to buy",
        "It covers in two coats and washes well.",
        warning = "Prices were read today and may change.",
        sections = listOf(CardSection("Why", "Reviews say it marks less than the cheap one.")),
    )

    @Test
    fun cardQuestionAndSummary() = capture("cards-question", chatOf(ChatItem.User("Sort out my backups"), ChatItem.Shown(summary), ChatItem.Shown(question)))

    @Test
    fun cardForm() = capture("cards-form", chatOf(ChatItem.User("Get quotes for painting"), ChatItem.Shown(form)), dark = true)

    @Test
    fun cardsAnswered() = capture(
        "cards-answered",
        chatOf(
            ChatItem.Shown(question.copy(state = "answered", answer = CardAnswer("c1", option = 1), canChange = true)),
            ChatItem.Shown(form.copy(state = "answered", answer = CardAnswer("c2", values = listOf("2027-01-12", "3", "1200", "Morning")))),
        ),
    )

    @Test
    fun cardOnAGoal() = capture("cards-goal", ready.copy(tab = Tab.GOALS, goals = listOf(goals[0].copy(question = "Which backups should go?", card = question))))

    @Test
    fun signIn() = capture("sign-in", AppState(phase = Phase.SIGNED_OUT))

    @Test
    fun chats() {
        capture("chats", ready.copy(tab = Tab.CHATS))
        // Screen readers, and the emulator test, find the button by this.
        compose.onNodeWithContentDescription("New chat").assertExists()
    }

    private val approvals = listOf(Approval("a1", "1", "Tidy up the workspace", "shell_exec", """{"command":"rm -rf /workspace/build/cache"}"""))
    private val goals = listOf(
        Goal(
            "g1", "Plan the garden watering", "Keep the beds watered without wasting water.",
            listOf(GoalStep("Check the forecast", true), GoalStep("List the beds", true), GoalStep("Pick the days"), GoalStep("Set reminders")),
            "CRON_TZ=UTC 0 9 * * *", question = "Which days can you water by hand?", sessionId = "1",
        ),
    )
    private val apps = listOf(PinnedApp("a1", "Rain chart", schedule = "0 7 * * *"), PinnedApp("a2", "Shopping list"))
    private val home = ready.copy(approvals = approvals, goals = goals, apps = apps)

    private fun chatOf(vararg items: ChatItem, running: Boolean = false) =
        ready.copy(chat = ChatState("1", Transcript(items.toList(), running = running), syncing = false))

    private val asked = arrayOf(
        ChatItem.User("How full is the workspace disk?"),
        ChatItem.Tool("c1", "shell_exec", "df -h /workspace", "Filesystem Size Used\n/dev/sda1 40G 12G\n[exit 0]"),
        ChatItem.Tool("c2", "file_read", "build.sh", "make"),
        ChatItem.Reply("The workspace is **30% full**:\n\n- 12 GB used\n- 28 GB free\n\n```\ndu -sh /workspace/*\n```", saved = true),
        ChatItem.User("Clear the cache too"),
    )

    @Test
    fun home() {
        capture("home", home)
        compose.onNodeWithText("Jammy wants to run a command").assertExists()
        compose.onNodeWithContentDescription("Settings").assertExists()
    }

    @Test
    fun homeDark() = capture("home-dark", home, dark = true)

    @Test
    fun homeEmpty() = capture("home-empty", ready)

    @OptIn(ExperimentalRoborazziApi::class)
    @Test
    fun review() {
        compose.setContent { JammyTheme(false) { App(home, object : Actions {}) } }
        compose.onNodeWithText("Review").performClick()
        compose.onNodeWithText("Allow once").assertExists()
        compose.onNodeWithText("rm -rf /workspace/build/cache").assertExists()
        captureScreenRoboImage("build/screenshots/review.png")
    }

    /** Markdown is parsed off the main thread, so wait for it before drawing. */
    private fun show(state: AppState, text: String) {
        compose.setContent { JammyTheme(false) { App(state, object : Actions {}) } }
        compose.waitUntil(5000) { compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty() }
    }

    @Test
    fun chat() {
        show(chatOf(*asked, ChatItem.Reply("Done. That freed **1.2 GB**.", saved = true)), "That freed 1.2 GB")
        compose.onNodeWithText("Ran a command and read a file").assertExists()
        compose.onRoot().captureRoboImage("build/screenshots/chat.png")
    }

    @Test
    fun chatAsking() {
        val approval = ChatItem.Approval("a1", "shell_exec", """{"command":"rm -rf /workspace/.cache"}""", "")
        show(chatOf(*asked, ChatItem.Tool("a1", "shell_exec", "rm -rf /workspace/.cache"), approval, running = true), "30% full")
        compose.onNodeWithText("Run a command?").assertExists()
        compose.onNodeWithText("Waiting for you").assertExists()
        compose.onNodeWithText("Message Jammy").assertDoesNotExist()
        compose.onRoot().captureRoboImage("build/screenshots/chat-asking.png")
    }

    @Test
    fun chatStepsOpen() {
        show(chatOf(*asked), "30% full")
        compose.onNodeWithText("Ran a command and read a file").performClick()
        compose.onNodeWithText("build.sh").assertExists()
        compose.onRoot().captureRoboImage("build/screenshots/chat-steps-open.png")
    }

    @Test
    fun goalCheckinOpen() {
        val began = "2026-12-20T09:00:00Z"
        val notes = listOf(
            GoalNote(1, "Read the week's forecast.", steps = listOf("Check the forecast"), checkinAt = "2026-12-19T09:00:00Z", createdAt = "2026-12-19T09:01:00Z"),
            GoalNote(2, "Listed the beds.", steps = listOf("List the beds"), checkinAt = began, createdAt = "2026-12-20T09:01:00Z"),
            GoalNote(3, "Four beds need water twice a week.", "**Dry week ahead.** The two south beds dry out first.\n\nNext I need to know which days suit you.", checkinAt = began, createdAt = "2026-12-20T09:02:00Z"),
        )
        show(ready.copy(tab = Tab.GOALS, goals = listOf(goals[0].copy(notes = notes))), "Four beds need water")
        compose.onNodeWithText("Read the week's forecast.").assertDoesNotExist()
        compose.onNodeWithText("Four beds need water twice a week.").performClick()
        compose.waitUntil(5000) { compose.onAllNodesWithText("Dry week ahead", substring = true).fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("Earlier check-ins (1)").assertExists()
        compose.onRoot().captureRoboImage("build/screenshots/goal-checkin.png")
    }

    @Test
    fun goalWaiting() = capture(
        "goal-waiting",
        ready.copy(
            tab = Tab.GOALS,
            goals = listOf(
                Goal(
                    "g1", "Buy a quiet fan", "Find a quiet fan and buy it at a good price.",
                    listOf(
                        GoalStep("Ask for the room size and budget", true, proof = "20 m², up to £150"),
                        GoalStep("Recommend one fan", true, proof = "MeacoFan 1056: the quietest, and it suits the room"),
                        GoalStep("Keep watching for a price drop", waitingOn = "date", blocked = "the January sales"),
                    ),
                    "CRON_TZ=UTC 0 9 * * 1", deadline = "2099-05-31", deadlineWhy = "before summer",
                    answer = "Get the MeacoFan 1056, but wait for the January sales",
                    answerDetail = "It is the quietest at 20 dB. It costs £129.99 now and was £99 in last January's sale.",
                    nextCheckAt = "2099-01-04T09:00:00Z", resumeAt = "2099-01-01T09:00:00Z", sessionId = "1",
                    notes = listOf(GoalNote(1, "Compared two quiet fans.", createdAt = "2026-12-20T09:01:00Z")),
                ),
            ),
        ),
    )

    @Test
    fun goalsAndJobs() = capture(
        "goals",
        ready.copy(
            tab = Tab.GOALS,
            goals = goals,
            jobs = listOf(
                Job("j1", "Morning news", "CRON_TZ=UTC 0 8 * * *", "Summarise the news", enabled = true, lastRunAt = "2026-12-19T08:00:00Z", lastStatus = "ok"),
                Job("j2", "Check the backups", "0 3 * * 1", "Check", enabled = false),
            ),
        ),
    )

    @Test
    fun activity() = capture(
        "activity",
        ready.copy(
            tab = Tab.ACTIVITY,
            activity = listOf(
                ActivityEntry("1", "tool", "2026-12-20T09:30:00Z", "1", "Tidy up the workspace", tool = "shell_exec", summary = "du -sh /workspace/*", status = "ok"),
                ActivityEntry("2", "tool", "2026-12-20T09:29:00Z", "1", "Tidy up the workspace", tool = "web_fetch", summary = "https://example.com", status = "denied"),
                ActivityEntry("3", "network", "2026-12-20T09:28:00Z", status = "blocked"),
                ActivityEntry("4", "network", "2026-12-20T09:27:00Z", status = "blocked"),
                ActivityEntry("5", "run", "2026-12-19T08:00:00Z", "2", "Morning news", summary = "Summarise the news", status = "started"),
            ),
            activityNext = "1.0",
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
