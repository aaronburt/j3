package dev.aaronburt.jammy

import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.Transcript
import dev.aaronburt.jammy.net.ActivityEntry
import dev.aaronburt.jammy.net.Approval
import dev.aaronburt.jammy.net.Attachment
import dev.aaronburt.jammy.net.CardAnswer
import dev.aaronburt.jammy.net.Goal
import dev.aaronburt.jammy.net.Intro
import dev.aaronburt.jammy.net.Job
import dev.aaronburt.jammy.net.JobInput
import dev.aaronburt.jammy.net.PinnedApp
import dev.aaronburt.jammy.net.Provider
import dev.aaronburt.jammy.net.SearchHit
import dev.aaronburt.jammy.net.Session
import dev.aaronburt.jammy.settings.SettingsModel
import dev.aaronburt.jammy.update.UpdateModel

enum class Phase { STARTING, SIGNED_OUT, READY }

/** The bottom tabs, and [MORE], which the gear on Home opens. */
enum class Tab { HOME, CHATS, GOALS, ACTIVITY, MORE }

data class ChatState(
    val id: String,
    val transcript: Transcript = Transcript(),
    /** History is being fetched: live events are ignored and sending waits. */
    val syncing: Boolean = true,
    val attachments: List<Attachment> = emptyList(),
    val uploading: Int = 0,
    /** Created by this app and still empty, so leaving it deletes it. */
    val fresh: Boolean = false,
)

/** An HTML file, or a pinned app, open on screen. [html] is null while it loads. */
data class PageState(
    val title: String,
    /** Set for a pinned app, the only kind of page that may save data. */
    val appId: String? = null,
    val rev: Int = 0,
    val html: String? = null,
    val error: String? = null,
)

data class AppState(
    val phase: Phase = Phase.STARTING,
    val tab: Tab = Tab.HOME,
    val address: String = "",
    val connected: Boolean = false,
    val outdatedServer: Boolean = false,
    val busy: Boolean = false,
    val signInError: String? = null,
    val username: String = "",
    /** The server asked for an authenticator or recovery code. */
    val codeRequired: Boolean = false,
    val certificate: String? = null,
    val headers: String = "",
    val sessions: List<Session> = emptyList(),
    val query: String = "",
    val hits: List<SearchHit> = emptyList(),
    val chat: ChatState? = null,
    val approvals: List<Approval> = emptyList(),
    val jobs: List<Job> = emptyList(),
    val apps: List<PinnedApp> = emptyList(),
    val page: PageState? = null,
    val goals: List<Goal> = emptyList(),
    /** What the server suggests on Home, and whether other suggestions are being written. */
    val intro: Intro = Intro(),
    val suggesting: Boolean = false,
    val activity: List<ActivityEntry> = emptyList(),
    /** The cursor for older activity, or empty at the end. */
    val activityNext: String = "",
    /** What is typed in Home's ask box, and whether its chat is being made. */
    val ask: String = "",
    val starting: Boolean = false,
    val providers: List<Provider> = emptyList(),
    val notice: String? = null,
)

/** Everything the screens can ask for. */
interface Actions {
    /** The settings screens' own model. */
    val settings: SettingsModel? get() = null
    /** The app's own updates. */
    val updates: UpdateModel? get() = null
    /** With a [username], [secret] is its password; without one it is the access key. */
    fun signIn(address: String, secret: String, headers: String, username: String = "", code: String = "") {}
    fun pickCertificate() {}
    fun clearCertificate() {}
    fun signOut() {}
    fun openWeb() {}
    fun selectTab(tab: Tab) {}
    fun dismissNotice() {}
    fun search(query: String) {}
    fun newChat() {}
    fun setAsk(text: String) {}
    fun moreSuggestions() {}
    /** Opens a new chat and sends it what is in the ask box. */
    fun startChat() {}
    fun checkGoal(id: String) {}
    fun olderActivity() {}
    fun openChat(id: String) {}
    fun closeChat() {}
    fun renameChat(id: String, title: String) {}
    fun deleteChat(id: String) {}
    fun setModel(provider: String, model: String) {}
    /** False if the message could not be sent, so the draft is kept. */
    fun send(text: String): Boolean = false
    fun stop() {}
    fun answer(item: ChatItem.Approval, approve: Boolean) {}
    fun answerInbox(id: String, approve: Boolean) {}
    /** False if the answer could not be sent, so the card stays open. */
    fun answerCard(sessionId: String, answer: CardAnswer, change: Boolean): Boolean = false
    fun attach() {}
    fun removeAttachment(attachment: Attachment) {}
    fun saveFile(attachment: Attachment) {}
    suspend fun imageBytes(attachment: Attachment): ByteArray? = null
    fun openFile(attachment: Attachment) {}
    fun openApp(id: String) {}
    fun closePage() {}
    /** [json] is what the open app's page asked to keep. */
    fun savePage(appId: String, json: String) {}
    fun refresh() {}
    fun saveJob(id: String?, input: JobInput) {}
    fun runJob(id: String) {}
    fun deleteJob(id: String) {}
}
