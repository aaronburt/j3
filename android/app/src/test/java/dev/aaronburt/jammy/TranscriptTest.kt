package dev.aaronburt.jammy

import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.Decision
import dev.aaronburt.jammy.chat.Transcript
import dev.aaronburt.jammy.chat.parsePrompt
import dev.aaronburt.jammy.net.ApiJson
import dev.aaronburt.jammy.net.Message
import dev.aaronburt.jammy.net.ServerEvent
import dev.aaronburt.jammy.ui.scheduleLabel
import kotlinx.serialization.builtins.ListSerializer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class TranscriptTest {
    private fun Transcript.feed(vararg events: ServerEvent) = events.fold(this) { t, e -> t.apply(e) }

    private fun event(type: String, text: String = "", call: String = "", name: String = "", arguments: String = "") =
        ServerEvent(type, "s", text, toolCallId = call, name = name, arguments = arguments)

    @Test
    fun historyPairsToolCallsWithTheirOutput() {
        val rows = ApiJson.decodeFromString(
            ListSerializer(Message.serializer()),
            """[
              {"id":1,"role":"user","text":"Files uploaded to the workspace:\n- /workspace/uploads/a.txt\n\nlist it",
               "payload":{"attachments":[{"name":"a.txt","path":"/workspace/uploads/a.txt"}]}},
              {"id":2,"role":"assistant","text":"Looking.","payload":{"tool_calls":[{"id":"c1","function":{"name":"shell_exec","arguments":"{\"command\":\"ls\"}"}}]}},
              {"id":3,"role":"tool","text":"a.txt\n[exit 0]","tool_call_id":"c1","payload":null}
            ]""",
        )
        val items = Transcript.of(rows).items
        val user = items[0] as ChatItem.User
        assertEquals("list it", user.text)
        assertEquals("a.txt", user.attachments.single().name)
        assertEquals("Looking.", (items[1] as ChatItem.Reply).text)
        val tool = items[2] as ChatItem.Tool
        assertEquals("ls", tool.summary)
        assertEquals("a.txt\n[exit 0]", tool.output)
    }

    @Test
    fun streamedReplyAndToolResultBuildUp() {
        val t = Transcript().sent("hi", emptyList()).feed(
            event("turn_started"),
            event("user_message", "hi"),
            event("token_delta", "Hel"),
            event("token_delta", "lo"),
            event("cost_update"),
            event("tool_start", call = "c1", name = "web_search", arguments = """{"query":"jam"}"""),
            event("tool_output", "results", call = "c1"),
            event("token_delta", "Done"),
        )
        assertEquals(4, t.items.size)
        assertEquals("Hello", (t.items[1] as ChatItem.Reply).text)
        assertEquals("results", (t.items[2] as ChatItem.Tool).output)
        assertTrue(t.running)
        assertEquals(false, t.apply(event("turn_done")).running)
    }

    @Test
    fun aPromptFromAnotherDeviceIsShown() {
        val t = Transcript().apply(event("user_message", "from the web"))
        assertEquals("from the web", (t.items.single() as ChatItem.User).text)
    }

    @Test
    fun rejoiningATurnDoesNotRepeatWhatIsShown() {
        val approval = event("approval_required", "rm -rf /tmp/x", call = "approval_1", name = "shell_exec")
        val before = Transcript().feed(event("turn_started"), event("token_delta", "partial"))
        val after = before.feed(event("turn_started"), event("token_delta", "partial"), approval, approval)
        assertEquals("partial", (after.items[0] as ChatItem.Reply).text)
        assertEquals(2, after.items.size)
    }

    @Test
    fun anApprovalLeftOpenIsCancelledWhenTheTurnEnds() {
        val asked = Transcript().apply(event("approval_required", call = "a", name = "shell_exec"))
        val done = asked.apply(event("turn_done"))
        assertEquals(Decision.CANCELLED, (done.items.single() as ChatItem.Approval).decision)
        val answered = asked.apply(event("approval_resolved", "approved", call = "a")).apply(event("turn_done"))
        assertEquals(Decision.APPROVED, (answered.items.single() as ChatItem.Approval).decision)
    }

    @Test
    fun aScheduleShowsItsZoneAfterTheTimes() {
        assertEquals("0 9 * * * (Europe/London)", scheduleLabel("CRON_TZ=Europe/London 0 9 * * *"))
        assertEquals("@daily", scheduleLabel("@daily"))
    }

    @Test
    fun goalCommand() {
        assertEquals("tidy up" to true, parsePrompt("/goal tidy up"))
        assertEquals("/goals are nice" to false, parsePrompt(" /goals are nice "))
    }
}
