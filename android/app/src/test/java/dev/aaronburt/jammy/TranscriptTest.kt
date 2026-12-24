package dev.aaronburt.jammy

import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.Decision
import dev.aaronburt.jammy.chat.Transcript
import dev.aaronburt.jammy.chat.chatRows
import dev.aaronburt.jammy.chat.parsePrompt
import dev.aaronburt.jammy.net.CardAnswer
import dev.aaronburt.jammy.net.CardField
import dev.aaronburt.jammy.ui.fieldText
import dev.aaronburt.jammy.net.ApiJson
import dev.aaronburt.jammy.net.Message
import dev.aaronburt.jammy.net.ServerEvent
import kotlinx.serialization.builtins.ListSerializer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class TranscriptTest {
    private fun Transcript.feed(vararg events: ServerEvent) = events.fold(this) { t, e -> t.apply(e) }

    private fun event(type: String, text: String = "", call: String = "", name: String = "", arguments: String = "") =
        ServerEvent(type, "s", text, toolCallId = call, name = name, arguments = arguments)

    @Test
    fun aCardTakesThePlaceOfItsCallAndIsSettledByAnAnswer() {
        val rows = ApiJson.decodeFromString(
            ListSerializer(Message.serializer()),
            """[
              {"id":1,"role":"assistant","text":"","payload":{"tool_calls":[{"id":"c1","function":{"name":"show_card","arguments":"{}"}}]}},
              {"id":2,"role":"tool","text":"card shown","tool_call_id":"c1","payload":null,
               "card":{"id":"c1","kind":"question","title":"Tea or coffee?","options":[{"label":"Tea"},{"label":"Coffee"}],"state":"open"}}
            ]""",
        )
        val history = Transcript.of(rows)
        assertEquals("open", (history.items.single() as ChatItem.Shown).card.state)

        val answered = history.answered(CardAnswer("c1", option = 2))
        val card = (answered.items[0] as ChatItem.Shown).card
        assertEquals("answered", card.state)
        assertTrue(card.canChange)
        // The answer shows on the card, not as a bubble.
        assertEquals(1, chatRows(answered.items).size)
        // The server's echo does not add a second one.
        assertEquals(answered.items.size, answered.apply(ServerEvent("user_message", "s", cardAnswer = CardAnswer("c1", option = 2))).items.size)

        val approved = answered.feed(
            event("approval_required", call = "a1", name = "shell_exec"),
            event("approval_resolved", "approved", call = "a1"),
        )
        assertEquals(false, (approved.items[0] as ChatItem.Shown).card.canChange)

        val typed = history.sent("never mind", emptyList())
        assertEquals("chat", (typed.items[0] as ChatItem.Shown).card.state)
    }

    @Test
    fun aNumberReadsWithItsUnit() {
        assertEquals("£3", fieldText(CardField(type = "slider", unit = "£"), "3"))
        assertEquals("3 miles", fieldText(CardField(type = "number", unit = "miles"), "3"))
        assertEquals("Morning", fieldText(CardField(type = "pick"), "Morning"))
    }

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
    fun goalCommand() {
        assertEquals("tidy up" to true, parsePrompt("/goal tidy up"))
        assertEquals("/goals are nice" to false, parsePrompt(" /goals are nice "))
    }
}
