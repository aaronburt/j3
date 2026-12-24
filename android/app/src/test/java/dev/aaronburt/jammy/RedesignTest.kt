package dev.aaronburt.jammy

import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.ChatRow
import dev.aaronburt.jammy.chat.Decision
import dev.aaronburt.jammy.chat.chatRows
import dev.aaronburt.jammy.chat.pendingApprovals
import dev.aaronburt.jammy.net.ActivityEntry
import dev.aaronburt.jammy.net.GoalNote
import dev.aaronburt.jammy.ui.approvalDetail
import dev.aaronburt.jammy.ui.checkins
import dev.aaronburt.jammy.ui.describeSchedule
import dev.aaronburt.jammy.ui.foldNetwork
import dev.aaronburt.jammy.ui.stepFailed
import dev.aaronburt.jammy.ui.stepsSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.util.Locale

class RedesignTest {
    @Before
    fun english() = Locale.setDefault(Locale.UK)

    @Test
    fun stepsInARowShareALineAndWaitingApprovalsLeaveTheList() {
        val first = ChatItem.Tool("a", "shell_exec", "du", "ok")
        val second = ChatItem.Tool("b", "file_read", "x", null)
        val items = listOf(
            ChatItem.User("hi"),
            first,
            // The server's approval ids are not the call ids.
            ChatItem.Approval("approval_1", "shell_exec", "du", "", Decision.APPROVED),
            second,
            ChatItem.Approval("approval_2", "file_read", "x", ""),
            ChatItem.Reply("done"),
        )
        val rows = chatRows(items)
        assertEquals(listOf(first, second), (rows[1] as ChatRow.Steps).tools)
        assertEquals(listOf(0, 1, 5), rows.map { it.at })
        assertTrue((rows[1] as ChatRow.Steps).waiting)
        assertEquals(listOf("approval_2"), pendingApprovals(items).map { it.id })
    }

    @Test
    fun aCheckinIsOneItemLedByItsSummary() {
        val out = checkins(
            listOf(
                GoalNote(1, "one", steps = listOf("a"), checkinAt = "x"),
                GoalNote(2, "two", "Both found.", listOf("b"), "x"),
                GoalNote(3, "alone"),
                GoalNote(4, "four", checkinAt = "y"),
                GoalNote(5, "five", checkinAt = "y"),
            ),
        )
        assertEquals(listOf("five", "alone", "two"), out.map { it.headline })
        assertEquals(listOf("four"), out[0].earlier)
        assertFalse(out[1].opens)
        assertEquals(listOf("a", "b"), out[2].steps)
        assertEquals("Both found.", out[2].summary)
    }

    @Test
    fun anAnswerWithNoStepOfItsOwnIsStillShown() {
        val rows = chatRows(listOf(ChatItem.Approval("z", "shell_exec", "rm x", "", Decision.DENIED)))
        assertTrue(rows.single() is ChatRow.Answered)
    }

    @Test
    fun stepsReadAsPlainEnglish() {
        assertEquals("Ran a command", stepsSummary(listOf("shell_exec")))
        assertEquals("Ran a command 2 times", stepsSummary(listOf("shell_exec", "shell_exec")))
        assertEquals("Ran a command and read a file", stepsSummary(listOf("shell_exec", "file_read")))
        assertEquals("Did 3 steps", stepsSummary(listOf("shell_exec", "file_read", "web_search")))
        assertEquals("Used my_tool", stepsSummary(listOf("my_tool")))
        assertTrue(stepFailed("error: no such file"))
        assertFalse(stepFailed("0 errors"))
    }

    @Test
    fun anApprovalShowsEveryArgument() {
        assertEquals("ls" to emptyList<String>(), approvalDetail("shell_exec", """{"command":"ls"}"""))
        assertEquals("ls" to listOf("cwd: /etc", "timeout: 5"), approvalDetail("shell_exec", """{"command":"ls","cwd":"/etc","timeout":5}"""))
        assertEquals("/a" to listOf("content: secret"), approvalDetail("file_write", """{"path":"/a","content":"secret"}"""))
        assertEquals("web1$ uptime" to emptyList<String>(), approvalDetail("ssh_exec", "web1$ uptime"))
        val unknown = """{"a":1}"""
        assertEquals(unknown to emptyList<String>(), approvalDetail("mcp_tool", unknown))
    }

    @Test
    fun schedulesReadAsWords() {
        val zone = "Europe/London"
        fun words(cron: String, once: Boolean = false) = describeSchedule("CRON_TZ=$zone $cron", once, zone)
        assertEquals("Every day at 09:00", words("0 9 * * *"))
        assertEquals("Weekdays at 08:30", words("30 8 * * 1-5"))
        assertEquals("Sundays at 23:05", words("5 23 * * 0"))
        assertEquals("Mondays at 03:00", words("0 3 * * 1"))
        assertEquals("Once, 22 Dec at 14:30", words("30 14 22 12 *", once = true))
        assertEquals("*/5 * * * *", words("*/5 * * * *"))
        assertEquals("Every day at 09:00 (UTC)", describeSchedule("0 9 * * *", zone = zone))
        assertEquals("No regular check-ins", describeSchedule(""))
    }

    @Test
    fun networkRequestsThatSitTogetherFold() {
        fun net(id: String, status: String) = ActivityEntry(id, "network", status = status)
        val rows = foldNetwork(listOf(net("1", "allowed"), net("2", "allowed"), net("3", "blocked"), ActivityEntry("4", "tool"), net("5", "blocked")))
        assertEquals(listOf(2, 1, 1, 1), rows.map { it.size })
    }
}
