package dev.aaronburt.jammy.chat

import dev.aaronburt.jammy.net.ApiJson
import dev.aaronburt.jammy.net.Attachment
import dev.aaronburt.jammy.net.Card
import dev.aaronburt.jammy.net.CardAnswer
import dev.aaronburt.jammy.net.Message
import dev.aaronburt.jammy.net.ServerEvent
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull

enum class Decision { PENDING, APPROVED, DENIED, CANCELLED }

sealed interface ChatItem {
    /** [answer] is set when this answered a card, which then shows it in place of a bubble. */
    data class User(val text: String, val attachments: List<Attachment> = emptyList(), val answer: CardAnswer? = null) : ChatItem

    data class Shown(val card: Card) : ChatItem

    /** [saved] is false while the text is still streaming. */
    data class Reply(val text: String, val saved: Boolean = false) : ChatItem

    data class Tool(
        val callId: String,
        val name: String,
        val summary: String,
        val output: String? = null,
        val attachments: List<Attachment> = emptyList(),
    ) : ChatItem

    data class Approval(
        val id: String,
        val tool: String,
        val preview: String,
        val reason: String,
        val decision: Decision = Decision.PENDING,
    ) : ChatItem
}

/** What one chat shows: its history plus whatever its running turn has sent. */
data class Transcript(
    val items: List<ChatItem> = emptyList(),
    val running: Boolean = false,
    val error: String? = null,
    /** Prompts shown before the server echoed them back. */
    val echoes: Int = 0,
) {
    fun sent(text: String, attachments: List<Attachment>): Transcript =
        copy(items = settleCards(items, null) + ChatItem.User(text, attachments), running = true, error = null, echoes = echoes + 1)

    fun answered(answer: CardAnswer): Transcript =
        copy(items = settleCards(items, answer) + ChatItem.User("", answer = answer), running = true, error = null, echoes = echoes + 1)

    fun apply(e: ServerEvent): Transcript = when (e.type) {
        // A session_watch replay starts here and then repeats the partial
        // reply, so drop any half-streamed one first.
        "turn_started" -> copy(running = true, error = null, items = items.dropLastWhile { it is ChatItem.Reply && !it.saved })
        "user_message" -> if (echoes > 0) copy(echoes = echoes - 1) else copy(items = settleCards(items, e.cardAnswer) + ChatItem.User(e.text, answer = e.cardAnswer))
        "token_delta" -> {
            val last = items.lastOrNull()
            if (last is ChatItem.Reply && !last.saved) {
                copy(items = items.dropLast(1) + last.copy(text = last.text + e.text))
            } else {
                copy(items = items + ChatItem.Reply(e.text))
            }
        }
        "cost_update" -> copy(items = items.map { if (it is ChatItem.Reply) it.copy(saved = true) else it })
        "tool_start" ->
            if (items.any { it is ChatItem.Tool && it.callId == e.toolCallId && it.output == null }) this
            else copy(items = items + ChatItem.Tool(e.toolCallId, e.name, toolSummary(e.name, e.arguments)))
        "tool_output" -> {
            val index = items.indexOfLast { it is ChatItem.Tool && it.callId == e.toolCallId }
            if (index < 0) this
            else copy(items = items.toMutableList().also {
                it[index] = e.card?.let { card -> ChatItem.Shown(card) } ?: (it[index] as ChatItem.Tool).withOutput(e.text)
            })
        }
        "approval_required" ->
            if (items.any { it is ChatItem.Approval && it.id == e.toolCallId }) this
            else copy(items = items + ChatItem.Approval(e.toolCallId, e.name, e.text, e.reason))
        "approval_resolved" ->
            if (e.text == "approved") decide(e.toolCallId, Decision.APPROVED).let { it.copy(items = it.items.map(::locked)) }
            else decide(e.toolCallId, Decision.DENIED)
        "turn_done" -> copy(
            running = false,
            echoes = 0,
            items = items.map {
                if (it is ChatItem.Approval && it.decision == Decision.PENDING) it.copy(decision = Decision.CANCELLED) else it
            },
        )
        "error" -> copy(error = e.text.ifEmpty { "Something went wrong." })
        else -> this
    }

    fun decide(id: String, decision: Decision): Transcript = copy(
        items = items.map {
            if (it is ChatItem.Approval && it.id == id && it.decision == Decision.PENDING) it.copy(decision = decision) else it
        },
    )

    companion object {
        fun of(rows: List<Message>): Transcript {
            val items = mutableListOf<ChatItem>()
            val tools = mutableMapOf<String, Int>()
            for (row in rows) {
                val payload = row.payload as? JsonObject
                when (row.role) {
                    "user" -> items += ChatItem.User(displayText(row.text), attachments(payload?.get("attachments")), row.cardAnswer)
                    "assistant" -> {
                        if (row.text.isNotEmpty()) items += ChatItem.Reply(row.text, saved = true)
                        for (call in (payload?.get("tool_calls") as? JsonArray).orEmpty()) {
                            val obj = call as? JsonObject ?: continue
                            val function = obj["function"] as? JsonObject ?: continue
                            val id = obj.string("id")
                            val name = function.string("name")
                            if (id.isNotEmpty()) tools[id] = items.size
                            items += ChatItem.Tool(id, name, toolSummary(name, function.string("arguments")))
                        }
                    }
                    "tool" -> tools[row.toolCallId]?.let { at ->
                        val call = items[at] as? ChatItem.Tool ?: return@let
                        items[at] = row.card?.let { ChatItem.Shown(it) } ?: call.withOutput(row.text)
                    }
                }
            }
            return Transcript(items)
        }

        private val mediaBlock = Regex("<untrusted_media_content[^>]*>[\\s\\S]*?</untrusted_media_content>", RegexOption.IGNORE_CASE)
        private val uploadList = Regex("^Files uploaded to the workspace:\n(?:- .+\n)+\n?", RegexOption.IGNORE_CASE)

        /** Strips what the server adds to a prompt for the model's benefit. */
        fun displayText(text: String): String =
            text.replace(mediaBlock, "").replace(uploadList, "").replace(Regex("\n{3,}"), "\n\n").trim()

        fun toolSummary(name: String, arguments: String): String {
            val args = runCatching { ApiJson.parseToJsonElement(arguments) as? JsonObject }.getOrNull() ?: return arguments.take(200)
            val key = when {
                name == "shell_exec" || name == "ssh_exec" -> "command"
                name == "file_search" -> "pattern"
                name == "web_search" -> "query"
                name == "web_fetch" || name == "web_screenshot" || name == "browser_open" || name == "http_request" -> "url"
                name.startsWith("file_") || name == "attach_file" -> "path"
                else -> null
            }
            return (key?.let { args.string(it) }?.takeIf { it.isNotEmpty() } ?: arguments).take(200)
        }

        private val attached = Regex("^attached (/workspace/uploads/[^\\s/]+) \\(([^,)]+),")

        private fun ChatItem.Tool.withOutput(text: String): ChatItem.Tool {
            val file = if (name == "attach_file") attached.find(text.trim()) else null
            return copy(
                output = text,
                attachments = file?.let {
                    val path = it.groupValues[1]
                    listOf(Attachment(path.substringAfterLast('/'), path, it.groupValues[2]))
                }.orEmpty(),
            )
        }

        private fun attachments(element: JsonElement?): List<Attachment> = runCatching {
            ApiJson.decodeFromJsonElement(ListSerializer(Attachment.serializer()), element!!)
        }.getOrDefault(emptyList())

        private fun JsonObject.string(key: String): String = (this[key] as? JsonPrimitive)?.contentOrNull.orEmpty()
    }
}

fun Card.answeredWith(answer: CardAnswer): Card = copy(state = "answered", answer = answer, canChange = true)

/**
 * Settles the cards of a chat when the user sends something: the card it
 * answers, if any, takes the answer, and any other can no longer be answered.
 */
private fun settleCards(items: List<ChatItem>, answer: CardAnswer?): List<ChatItem> = items.map {
    when {
        it !is ChatItem.Shown -> it
        answer != null && it.card.id == answer.card -> ChatItem.Shown(it.card.answeredWith(answer))
        it.card.state == "open" -> ChatItem.Shown(it.card.copy(state = "chat"))
        else -> locked(it)
    }
}

/** An approved command may already have acted on an answer, so it can no longer be changed. */
private fun locked(item: ChatItem): ChatItem =
    if (item is ChatItem.Shown && item.card.canChange) ChatItem.Shown(item.card.copy(canChange = false)) else item

/** Splits "/goal <task>" into the task and whether it is a goal. */
fun parsePrompt(input: String): Pair<String, Boolean> {
    val match = Regex("^/goal\\s+([\\s\\S]+)$", RegexOption.IGNORE_CASE).find(input.trim())
    return if (match != null) match.groupValues[1].trim() to true else input.trim() to false
}
