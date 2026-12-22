package dev.aaronburt.jammy

import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.Transcript
import dev.aaronburt.jammy.net.Approval
import dev.aaronburt.jammy.net.Attachment
import dev.aaronburt.jammy.net.Job
import dev.aaronburt.jammy.net.JobInput
import dev.aaronburt.jammy.net.Provider
import dev.aaronburt.jammy.net.SearchHit
import dev.aaronburt.jammy.net.Session

enum class Phase { STARTING, SIGNED_OUT, READY }

enum class Tab { CHATS, APPROVALS, JOBS, MORE }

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

data class AppState(
    val phase: Phase = Phase.STARTING,
    val tab: Tab = Tab.CHATS,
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
    val providers: List<Provider> = emptyList(),
    val notice: String? = null,
)

/** Everything the screens can ask for. */
interface Actions {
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
    fun attach() {}
    fun removeAttachment(attachment: Attachment) {}
    fun saveFile(attachment: Attachment) {}
    suspend fun imageBytes(attachment: Attachment): ByteArray? = null
    fun refresh() {}
    fun saveJob(id: String?, input: JobInput) {}
    fun runJob(id: String) {}
    fun deleteJob(id: String) {}
}
