package dev.aaronburt.jammy.net

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement

/** The shapes of docs/API.md. Unknown fields are ignored, so the server can grow. */
val ApiJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    coerceInputValues = true
}

@Serializable
data class Session(
    val id: String,
    val title: String = "",
    val provider: String = "",
    val model: String = "",
    @SerialName("parent_id") val parentId: String? = null,
    @SerialName("cost_usd") val costUsd: Double = 0.0,
    @SerialName("updated_at") val updatedAt: String = "",
    /** A goal's own chat, which is listed with the goal and not among the chats. */
    val goal: Boolean = false,
)

/** A card on Home: a chat to go back to, a request for the ask box, or a pinned app. */
@Serializable
data class Suggestion(
    val kind: String = "",
    val title: String = "",
    val why: String = "",
    val prompt: String = "",
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("app_id") val appId: String = "",
)

/** `enabled` is false when Jammy is not set to write suggestions. */
@Serializable
data class Intro(
    val enabled: Boolean = false,
    val suggestions: List<Suggestion> = emptyList(),
)

@Serializable
data class Message(
    val id: Long,
    val role: String,
    val text: String = "",
    val payload: JsonElement? = null,
    @SerialName("tool_call_id") val toolCallId: String? = null,
    /** Set on the result of a call that showed a card. */
    val card: Card? = null,
    /** Set on a user message that answered one. */
    @SerialName("card_answer") val cardAnswer: CardAnswer? = null,
)

@Serializable
data class CardOption(val label: String = "", val detail: String = "")

/** One line of a form card. [value] is Jammy's guess, in the form an answer takes. */
@Serializable
data class CardField(
    val label: String = "",
    /** date, number, slider or pick. */
    val type: String = "",
    val value: String = "",
    val min: Double = 0.0,
    val max: Double = 0.0,
    val step: Double = 1.0,
    val unit: String = "",
    val choices: List<String> = emptyList(),
)

@Serializable
data class CardSection(val heading: String = "", val text: String = "")

/** Holds one of [option] (from 1), [text] the user typed, or a form's [values] in order. */
@Serializable
data class CardAnswer(
    val card: String,
    val option: Int? = null,
    val text: String? = null,
    val values: List<String>? = null,
)

/** A fixed template that Jammy filled in. */
@Serializable
data class Card(
    val id: String,
    /** question, form or summary. */
    val kind: String = "",
    val title: String = "",
    val detail: String = "",
    val options: List<CardOption> = emptyList(),
    val fields: List<CardField> = emptyList(),
    val warning: String = "",
    val sections: List<CardSection> = emptyList(),
    /** Empty for a summary, else open, answered, chat or closed. */
    val state: String = "",
    val answer: CardAnswer? = null,
    @SerialName("can_change") val canChange: Boolean = false,
)

@Serializable
data class SearchHit(
    @SerialName("session_id") val sessionId: String,
    val snippet: String = "",
)

@Serializable
data class Attachment(
    val name: String,
    val path: String,
    @SerialName("content_type") val contentType: String? = null,
) {
    val isImage: Boolean
        get() = contentType?.startsWith("image/") == true ||
            Regex("\\.(png|jpe?g|webp|gif)$", RegexOption.IGNORE_CASE).containsMatchIn(path)

    val isHtml: Boolean
        get() = contentType == "text/html" || path.endsWith(".html", true) || path.endsWith(".htm", true)

    /** The name to ask GET /api/uploads for, or null if the path is not an upload. */
    val uploadName: String?
        get() = path.removePrefix("/workspace/uploads/")
            .takeIf { path.startsWith("/workspace/uploads/") && it.isNotEmpty() && '/' !in it && ".." !in it }
}

@Serializable
data class Approval(
    val id: String,
    @SerialName("session_id") val sessionId: String,
    val title: String = "",
    val tool: String = "",
    val preview: String = "",
    val reason: String? = null,
)

@Serializable
data class Job(
    val id: String,
    val name: String = "",
    val schedule: String = "",
    val prompt: String = "",
    val provider: String = "",
    val model: String = "",
    @SerialName("max_steps") val maxSteps: Int = 0,
    val enabled: Boolean = false,
    @SerialName("last_run_at") val lastRunAt: String? = null,
    @SerialName("last_status") val lastStatus: String = "",
    @SerialName("last_session_id") val lastSessionId: String = "",
    val once: Boolean = false,
)

@Serializable
data class JobInput(
    val name: String,
    val schedule: String,
    val prompt: String,
    val provider: String = "",
    val model: String = "",
    @SerialName("max_steps") val maxSteps: Int? = null,
    val enabled: Boolean = true,
)

/** A mini-app pinned from chat. [rev] changes when its page does. */
@Serializable
data class PinnedApp(
    val id: String,
    val name: String = "",
    val rev: Int = 0,
    val schedule: String = "",
    val paused: Boolean = false,
    @SerialName("updated_at") val updatedAt: String = "",
)

@Serializable
data class Provider(val name: String, val configured: Boolean = false, val models: List<String>? = null)

@Serializable
data class Settings(val providers: List<Provider>? = null)

/** A server-to-client message on /ws. */
@Serializable
data class ServerEvent(
    val type: String,
    @SerialName("session_id") val sessionId: String = "",
    val text: String = "",
    val reason: String = "",
    @SerialName("tool_call_id") val toolCallId: String = "",
    val name: String = "",
    val arguments: String = "",
    val card: Card? = null,
    @SerialName("card_answer") val cardAnswer: CardAnswer? = null,
)

/** A client-to-server message on /ws. */
@Serializable
data class ClientMessage(
    val type: String,
    @SerialName("session_id") val sessionId: String? = null,
    val prompt: String? = null,
    val goal: Boolean? = null,
    val attachments: List<Attachment>? = null,
    @SerialName("tool_call_id") val toolCallId: String? = null,
    val approve: Boolean? = null,
    val answer: CardAnswer? = null,
    val change: Boolean? = null,
)

@Serializable
data class GoalStep(
    val text: String = "",
    val done: Boolean = false,
    /** What showed Jammy that a ticked step is finished. */
    val proof: String = "",
    /** What held an open step up at the last look: user, date or other. */
    @SerialName("waiting_on") val waitingOn: String = "",
    val blocked: String = "",
)

/** An entry in a goal's log. Older servers send only the note. */
@Serializable
data class GoalNote(
    val id: Long = 0,
    val note: String = "",
    /** What the check-in did and now understands, on the entry that ended it. */
    val summary: String = "",
    /** The plan steps finished with this entry. */
    val steps: List<String> = emptyList(),
    /** The same for every entry of one check-in, null outside one. */
    @SerialName("checkin_at") val checkinAt: String? = null,
    @SerialName("created_at") val createdAt: String = "",
)

@Serializable
data class Goal(
    val id: String,
    val title: String = "",
    val objective: String = "",
    val plan: List<GoalStep> = emptyList(),
    val schedule: String = "",
    /** active, paused or done. */
    val status: String = "active",
    /** What Jammy is waiting to be told, or empty. */
    val question: String = "",
    /** Asks [question], when there is a card for it. */
    val card: Card? = null,
    /** A date (2027-05-31), none, or empty while nobody has said. Null from an older server. */
    val deadline: String? = null,
    /** Where the date comes from, in a few words. */
    @SerialName("deadline_why") val deadlineWhy: String = "",
    /** Jammy's best answer so far, in one line, and what it rests on. */
    val answer: String = "",
    @SerialName("answer_detail") val answerDetail: String = "",
    @SerialName("next_check_at") val nextCheckAt: String? = null,
    /** When Jammy may carry on before the next regular check-in, if it will. */
    @SerialName("resume_at") val resumeAt: String? = null,
    @SerialName("last_check_status") val lastCheckStatus: String = "",
    @SerialName("session_id") val sessionId: String = "",
    /** Oldest first. */
    val notes: List<GoalNote> = emptyList(),
)

/** One line of the activity feed: a tool call, a scheduled run or a network request. */
@Serializable
data class ActivityEntry(
    val id: String,
    val type: String = "",
    @SerialName("created_at") val createdAt: String = "",
    @SerialName("session_id") val sessionId: String = "",
    val session: String = "",
    @SerialName("chat_deleted") val chatDeleted: Boolean = false,
    val tool: String = "",
    val summary: String = "",
    /** ok, failed, denied, cancelled, pending, started, allowed or blocked. */
    val status: String = "",
)

@Serializable
data class ActivityPage(val entries: List<ActivityEntry> = emptyList(), val next: String = "")
