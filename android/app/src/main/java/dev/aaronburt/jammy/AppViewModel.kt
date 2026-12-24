package dev.aaronburt.jammy

import android.app.Application
import android.net.Uri
import android.provider.OpenableColumns
import android.util.LruCache
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import dev.aaronburt.jammy.update.AndroidUpdates
import dev.aaronburt.jammy.update.PreferenceUpdatePrefs
import dev.aaronburt.jammy.update.UpdateModel
import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.Decision
import dev.aaronburt.jammy.chat.Transcript
import dev.aaronburt.jammy.chat.parsePrompt
import dev.aaronburt.jammy.net.ApiException
import dev.aaronburt.jammy.net.ApiJson
import dev.aaronburt.jammy.net.Attachment
import dev.aaronburt.jammy.net.CardAnswer
import dev.aaronburt.jammy.chat.answeredWith
import dev.aaronburt.jammy.net.ClientMessage
import dev.aaronburt.jammy.net.JammyClient
import dev.aaronburt.jammy.net.JobInput
import dev.aaronburt.jammy.net.ServerAddress
import dev.aaronburt.jammy.net.ServerEvent
import dev.aaronburt.jammy.settings.AccountHost
import dev.aaronburt.jammy.settings.PreferenceDisplayStore
import dev.aaronburt.jammy.settings.SettingsModel
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.time.ZoneId

private const val MAX_UPLOAD = 10 * 1024 * 1024
private const val MAX_ATTACHMENTS = 10

private sealed interface Signal {
    data object Open : Signal
    data class Event(val event: ServerEvent) : Signal
    data object Closed : Signal
}

private const val MAX_APP_STATE = 64 * 1024

class AppViewModel @JvmOverloads constructor(
    application: Application,
    private val credentials: Credentials = Credentials(application),
) : AndroidViewModel(application), Actions {
    private val _state = MutableStateFlow(
        AppState(
            address = credentials.address,
            certificate = credentials.certificate,
            headers = credentials.headers,
            username = credentials.username,
        ),
    )
    val state: StateFlow<AppState> = _state.asStateFlow()

    private var client: JammyClient? = null
    override val settings = SettingsModel(
        viewModelScope,
        { client },
        PreferenceDisplayStore(application),
        onSignedOut = { signedOut("Your session ended. Sign in again.") },
        onProviders = { list -> _state.update { it.copy(providers = list) } },
        host = object : AccountHost {
            override suspend fun renewingSession(change: suspend () -> Unit) {
                // A change like this closes the live connection, and reconnecting
                // before the new cookie arrives would look like being signed out.
                live?.cancel()
                try {
                    change()
                } finally {
                    credentials.cookie = client?.cookie
                    if (visible && client?.cookie != null) startLive()
                }
            }

            override fun usernameChanged(username: String) {
                credentials.username = username
                _state.update { it.copy(username = username) }
            }

            override fun leftAccount() = signedOut(null)
        },
    )
    override val updates = UpdateModel(
        viewModelScope,
        AndroidUpdates(application),
        PreferenceUpdatePrefs(application),
        BuildConfig.VERSION_NAME,
        BuildConfig.ANDROID_COMMIT,
    )
    private var socket: WebSocket? = null
    private var live: Job? = null
    private var searching: Job? = null
    private var visible = false
    private var pageLoad: kotlinx.coroutines.Job? = null
    private val unsaved = LinkedHashMap<String, String>()
    private var saving = false
    private val images = object : LruCache<String, ByteArray>(24 * 1024 * 1024) {
        override fun sizeOf(key: String, value: ByteArray) = value.size
    }

    init {
        viewModelScope.launch { resume() }
    }

    private suspend fun connect(address: String, headers: String, cookie: String?): JammyClient {
        val origin = ServerAddress.parse(address).getOrThrow()
        val extra = ServerAddress.parseHeaders(headers).getOrThrow()
        val base = withContext(Dispatchers.IO) { httpClient(getApplication(), credentials.certificate) }
        return JammyClient(origin, extra, base, cookie)
    }

    private suspend fun resume() {
        val cookie = credentials.cookie
        if (cookie == null || credentials.address.isEmpty()) {
            _state.update { it.copy(phase = Phase.SIGNED_OUT) }
            return
        }
        try {
            val next = connect(credentials.address, credentials.headers, cookie)
            client = next
            try {
                val current = next.refresh()
                credentials.cookie = next.cookie
                _state.update { it.copy(outdatedServer = !current) }
            } catch (e: ApiException) {
                if (e.status == 401) return signedOut("Your session ended. Sign in again.")
                notice(e.message)
            } catch (e: java.io.IOException) {
                notice("Can't reach your Jammy server yet.")
            }
            _state.update { it.copy(phase = Phase.READY) }
            if (visible) startLive()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            signedOut(e.message)
        }
    }

    override fun signIn(address: String, secret: String, headers: String, username: String, code: String) {
        val name = username.trim()
        _state.update { it.copy(busy = true, signInError = null, address = address, headers = headers, username = name) }
        viewModelScope.launch {
            var next: JammyClient? = null
            try {
                next = connect(address, headers, null)
                if (name.isEmpty()) next.login(secret.trim()) else next.login(name, secret, code.trim())
                // Tells an old server apart, and leaves a fresh cookie.
                val current = next.refresh()
                client = next
                credentials.address = next.origin.toString()
                credentials.headers = headers
                credentials.cookie = next.cookie
                credentials.username = name
                _state.update {
                    AppState(
                        username = name,
                        phase = Phase.READY,
                        address = next.origin.toString(),
                        certificate = it.certificate,
                        headers = headers,
                        outdatedServer = !current,
                    )
                }
                if (visible) startLive()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                val refused = e is ApiException && e.status == 401
                val asksForCode = e is ApiException && e.codeRequired
                val message = when {
                    // The first answer that asks for a code is a next step, not a mistake.
                    asksForCode && code.isBlank() -> null
                    refused && name.isEmpty() -> "That access key is not right."
                    refused && !asksForCode && runCatching { next?.hasAccount() == false }.getOrDefault(false) ->
                        "This server has no username and password yet. Use the access key."
                    else -> e.message ?: "Could not sign in."
                }
                _state.update { it.copy(busy = false, signInError = message, codeRequired = asksForCode) }
            }
        }
    }

    fun certificateChosen(alias: String?) {
        credentials.certificate = alias
        _state.update { it.copy(certificate = alias) }
    }

    override fun clearCertificate() = certificateChosen(null)

    override fun signOut() {
        val old = client
        viewModelScope.launch { runCatching { old?.logout() } }
        signedOut(null)
    }

    private fun signedOut(reason: String?) {
        live?.cancel()
        client = null
        settings.reset()
        pageLoad?.cancel()
        unsaved.clear()
        credentials.cookie = null
        images.evictAll()
        _state.update {
            AppState(
                phase = Phase.SIGNED_OUT,
                address = credentials.address,
                certificate = credentials.certificate,
                headers = credentials.headers,
                username = credentials.username,
                signInError = reason,
            )
        }
    }

    /** Runs one request, turning failures into a notice. */
    private fun act(block: suspend (JammyClient) -> Unit) {
        val current = client ?: return
        viewModelScope.launch {
            try {
                block(current)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                failed(e)
            }
        }
    }

    private fun failed(e: Exception) {
        if (e is ApiException && e.status == 401) signedOut("Your session ended. Sign in again.")
        else notice(e.message ?: "Something went wrong.")
    }

    private fun notice(text: String?) = _state.update { it.copy(notice = text) }

    override fun dismissNotice() = notice(null)

    /** The socket is only held while the app is on screen. */
    fun setVisible(on: Boolean) {
        visible = on
        if (on) updates.onForeground()
        // A rotation reports visible again: keep the socket it already has.
        if (on && state.value.phase == Phase.READY && live?.isActive != true) startLive()
        if (!on) live?.cancel()
    }

    private fun startLive() {
        val current = client ?: return
        live?.cancel()
        live = viewModelScope.launch {
            var attempt = 0
            while (isActive) {
                val signals = Channel<Signal>(Channel.UNLIMITED)
                val ws = current.socket(object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        signals.trySend(Signal.Open)
                    }

                    override fun onMessage(webSocket: WebSocket, text: String) {
                        runCatching { ApiJson.decodeFromString(ServerEvent.serializer(), text) }
                            .onSuccess { signals.trySend(Signal.Event(it)) }
                    }

                    override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                        signals.trySend(Signal.Closed)
                    }

                    override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                        signals.trySend(Signal.Closed)
                    }
                })
                try {
                    for (signal in signals) {
                        when (signal) {
                            Signal.Open -> {
                                attempt = 0
                                socket = ws
                                _state.update { it.copy(connected = true) }
                                reportTimeZone()
                                refresh()
                                syncChat()
                            }
                            is Signal.Event -> onEvent(signal.event)
                            Signal.Closed -> break
                        }
                    }
                } finally {
                    ws.cancel()
                    if (socket === ws) socket = null
                    _state.update { it.copy(connected = false, chat = it.chat?.let { c -> c.copy(transcript = c.transcript.copy(running = false)) }) }
                }
                try {
                    current.me()
                } catch (e: ApiException) {
                    if (e.status == 401) signedOut("Your session ended. Sign in again.")
                } catch (_: java.io.IOException) {
                }
                delay(minOf(1000L shl minOf(attempt++, 5), 30_000L))
            }
        }
    }

    /** Best effort: an older server has no such endpoint, and nothing depends on the answer. */
    private fun reportTimeZone() {
        val current = client ?: return
        viewModelScope.launch {
            try {
                current.reportTimeZone(ZoneId.systemDefault().id)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
            }
        }
    }

    private fun onEvent(e: ServerEvent) {
        if (e.type == "turn_done" || e.type == "goal_checkin" || e.cardAnswer != null) loadGoals()
        if ((e.type == "turn_done" || e.type == "cron_completed") && state.value.tab == Tab.ACTIVITY) loadActivity()
        when (e.type) {
            "session_updated", "turn_done" -> loadSessions()
            "approvals_changed" -> loadApprovals()
            "apps_changed" -> loadApps()
            "cron_completed" -> {
                loadJobs()
                loadSessions()
            }
        }
        val chat = state.value.chat ?: return
        if (e.sessionId != chat.id || chat.syncing) return
        updateChat(chat.id) { it.copy(transcript = it.transcript.apply(e)) }
        when (e.type) {
            // Reload so history is exact, including turns another device drove.
            "turn_done" -> settleChat(chat.id)
            "messages_deleted" -> syncChat()
        }
    }

    private fun updateChat(id: String, change: (ChatState) -> ChatState) =
        _state.update { s -> if (s.chat?.id == id) s.copy(chat = change(s.chat)) else s }

    /** Fetches history, then asks the server to replay any turn still running. */
    private fun syncChat() {
        val id = state.value.chat?.id ?: return
        updateChat(id) { it.copy(syncing = true) }
        val current = client ?: return
        viewModelScope.launch {
            try {
                val history = Transcript.of(current.messages(id))
                updateChat(id) { it.copy(syncing = false, transcript = history.copy(error = it.transcript.error)) }
                socket?.let { ws -> current.send(ws, ClientMessage("session_watch", sessionId = id)) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                updateChat(id) { it.copy(syncing = false) }
                failed(e)
            }
        }
    }

    private fun settleChat(id: String) = act { current ->
        val history = Transcript.of(current.messages(id))
        updateChat(id) {
            if (it.transcript.running) it else it.copy(transcript = history.copy(error = it.transcript.error))
        }
    }

    override fun refresh() {
        loadSessions()
        loadApprovals()
        loadJobs()
        loadApps()
        loadGoals()
        loadIntro()
        if (state.value.tab == Tab.ACTIVITY) loadActivity()
        act { current -> current.settings().let { s -> _state.update { it.copy(providers = s.providers.orEmpty()) } } }
    }

    private fun loadSessions() = act { current ->
        val list = current.sessions()
        _state.update { it.copy(sessions = list) }
    }

    private fun loadApprovals() = act { current ->
        val list = current.approvals()
        _state.update { it.copy(approvals = list) }
    }

    private fun loadApps() = act { current ->
        val list = current.apps()
        _state.update { it.copy(apps = list) }
        // The open app may have been refreshed or unpinned meanwhile.
        val page = state.value.page ?: return@act
        val id = page.appId ?: return@act
        val app = list.firstOrNull { it.id == id }
        if (app == null) closePage() else if (app.rev != page.rev) openApp(id)
    }

    override fun openFile(attachment: Attachment) {
        val name = attachment.uploadName ?: return
        showPage(PageState(attachment.name)) { it.download(name) }
    }

    override fun openApp(id: String) {
        val app = state.value.apps.firstOrNull { it.id == id } ?: return
        showPage(PageState(app.name, app.id, app.rev)) { it.appPage(app.id) }
    }

    override fun closePage() {
        pageLoad?.cancel()
        _state.update { it.copy(page = null) }
    }

    private fun showPage(page: PageState, load: suspend (JammyClient) -> ByteArray) {
        val current = client ?: return
        pageLoad?.cancel()
        _state.update { it.copy(page = page) }
        pageLoad = viewModelScope.launch {
            try {
                val html = load(current).decodeToString()
                _state.update { it.copy(page = page.copy(html = html)) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (e is ApiException && e.status == 401) failed(e)
                else _state.update { it.copy(page = page.copy(error = e.message ?: "Could not open this page.")) }
            }
        }
    }

    /**
     * One save is sent at a time and only the newest waiting value of each app,
     * so a chatty page cannot queue requests or have an older value land last.
     */
    override fun savePage(appId: String, json: String) {
        // Called on the web view's own thread; the scope moves it to the main one.
        viewModelScope.launch {
            if (json.encodeToByteArray().size > MAX_APP_STATE) return@launch notice("This app has too much data to save (over 64 KB).")
            unsaved[appId] = json
            if (saving) return@launch
            saving = true
            try {
                while (unsaved.isNotEmpty()) {
                    val id = unsaved.keys.first()
                    save(id, unsaved.remove(id)!!)
                }
            } finally {
                saving = false
            }
        }
    }

    private suspend fun save(appId: String, json: String) {
        val current = client ?: return
        try {
            val value = runCatching { ApiJson.parseToJsonElement(json) }.getOrNull()
                ?: return notice("This app tried to save something that is not JSON.")
            current.saveAppState(appId, value)
            // The page carries its data, so fetch it again for when the view is rebuilt.
            val page = state.value.page
            if (page?.appId != appId || page.html == null) return
            val html = current.appPage(appId).decodeToString()
            _state.update { s -> if (s.page?.appId == appId && s.page.rev == page.rev) s.copy(page = s.page.copy(html = html)) else s }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failed(e)
        }
    }

    private fun loadJobs() = act { current ->
        val list = current.jobs()
        _state.update { it.copy(jobs = list) }
    }

    override fun selectTab(tab: Tab) {
        _state.update { it.copy(tab = tab) }
        when (tab) {
            Tab.HOME -> {
                loadApprovals()
                loadGoals()
                loadApps()
                loadIntro()
            }
            Tab.CHATS -> loadSessions()
            Tab.GOALS -> {
                loadGoals()
                loadJobs()
            }
            Tab.ACTIVITY -> loadActivity()
            Tab.MORE -> {}
        }
    }

    /** For a screen an older server does not have, which is then simply empty. */
    private fun optional(block: suspend (JammyClient) -> Unit) = act {
        try {
            block(it)
        } catch (e: ApiException) {
            if (e.status != 404) throw e
        }
    }

    private fun loadIntro() = optional { current ->
        val intro = current.intro()
        _state.update { it.copy(intro = intro) }
    }

    override fun moreSuggestions() {
        if (state.value.suggesting) return
        _state.update { it.copy(suggesting = true) }
        act { current ->
            try {
                val intro = current.refreshIntro()
                _state.update { it.copy(intro = intro) }
            } finally {
                _state.update { it.copy(suggesting = false) }
            }
        }
    }

    private fun loadGoals() = optional { current ->
        val list = current.goals()
        _state.update { it.copy(goals = list) }
    }

    private fun loadActivity() = optional { current ->
        val page = current.activity()
        _state.update { it.copy(activity = page.entries, activityNext = page.next) }
    }

    override fun olderActivity() = optional { current ->
        val cursor = state.value.activityNext
        if (cursor.isEmpty()) return@optional
        val page = current.activity(cursor)
        // Dropped if the list was reloaded or already extended meanwhile.
        _state.update { if (it.activityNext == cursor) it.copy(activity = it.activity + page.entries, activityNext = page.next) else it }
    }

    override fun checkGoal(id: String) = act {
        it.checkGoal(id)
        notice("Checking in on that goal.")
    }

    override fun setAsk(text: String) = _state.update { it.copy(ask = text) }

    override fun startChat() {
        val text = state.value.ask.trim()
        if (text.isEmpty() || state.value.starting) return
        if (socket == null) return notice("Not connected yet. Try again in a moment.")
        _state.update { it.copy(starting = true) }
        act { current ->
            try {
                val session = current.createSession()
                // Never takes over a chat opened while this one was being made.
                if (state.value.chat != null) return@act
                _state.update { it.copy(sessions = listOf(session) + it.sessions, chat = ChatState(session.id, syncing = false, fresh = true)) }
                if (send(text)) _state.update { it.copy(ask = "") }
            } finally {
                _state.update { it.copy(starting = false) }
            }
        }
    }

    override fun search(query: String) {
        _state.update { it.copy(query = query, hits = if (query.isBlank()) emptyList() else it.hits) }
        searching?.cancel()
        if (query.isBlank()) return
        val current = client ?: return
        searching = viewModelScope.launch {
            delay(250)
            try {
                val hits = current.search(query.trim())
                _state.update { it.copy(hits = hits) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                failed(e)
            }
        }
    }

    override fun newChat() = act { current ->
        val session = current.createSession()
        _state.update { it.copy(sessions = listOf(session) + it.sessions, chat = ChatState(session.id, syncing = false, fresh = true)) }
    }

    override fun openChat(id: String) {
        _state.update { it.copy(chat = ChatState(id), query = "", hits = emptyList()) }
        syncChat()
    }

    override fun closeChat() {
        val chat = state.value.chat ?: return
        _state.update { it.copy(chat = null) }
        if (chat.fresh && chat.transcript.items.isEmpty()) deleteChat(chat.id) else loadSessions()
    }

    override fun renameChat(id: String, title: String) = act {
        it.updateSession(id, title = title.trim())
        loadSessions()
    }

    override fun deleteChat(id: String) = act {
        it.deleteSession(id)
        _state.update { s -> s.copy(chat = s.chat?.takeIf { c -> c.id != id }) }
        loadSessions()
    }

    override fun setModel(provider: String, model: String) {
        val id = state.value.chat?.id ?: return
        act {
            it.updateSession(id, provider = provider, model = model)
            loadSessions()
        }
    }

    override fun send(text: String): Boolean {
        val chat = state.value.chat ?: return false
        val (prompt, goal) = parsePrompt(text)
        if (prompt.isEmpty() && chat.attachments.isEmpty()) return false
        val current = client
        val ws = socket
        if (current == null || ws == null || chat.syncing) return refused("Not connected yet. Try again in a moment.")
        val message = ClientMessage(
            "prompt_send",
            sessionId = chat.id,
            prompt = prompt,
            goal = goal.takeIf { it },
            attachments = chat.attachments.ifEmpty { null },
        )
        if (!current.send(ws, message)) return refused("That message could not be sent.")
        updateChat(chat.id) { it.copy(transcript = it.transcript.sent(prompt, it.attachments), attachments = emptyList(), fresh = false) }
        return true
    }

    private fun refused(why: String): Boolean {
        notice(why)
        return false
    }

    override fun stop() {
        val id = state.value.chat?.id ?: return
        socket?.let { client?.send(it, ClientMessage("turn_cancel", sessionId = id)) }
    }

    override fun answer(item: ChatItem.Approval, approve: Boolean) {
        val id = state.value.chat?.id ?: return
        val ws = socket
        val sent = ws != null && client?.send(ws, ClientMessage("approval_reply", toolCallId = item.id, approve = approve)) == true
        if (!sent) return notice("Not connected yet. Try again in a moment.")
        updateChat(id) { it.copy(transcript = it.transcript.decide(item.id, if (approve) Decision.APPROVED else Decision.DENIED)) }
    }

    override fun answerCard(sessionId: String, answer: CardAnswer, change: Boolean): Boolean {
        val current = client
        val ws = socket
        val open = state.value.chat?.takeIf { it.id == sessionId }
        if (current == null || ws == null || open?.syncing == true) return refused("Not connected yet. Try again in a moment.")
        val message = ClientMessage("card_answer", sessionId = sessionId, answer = answer, change = change.takeIf { it })
        if (!current.send(ws, message)) return refused("That answer could not be sent.")
        updateChat(sessionId) { it.copy(transcript = it.transcript.answered(answer), fresh = false) }
        _state.update { s ->
            s.copy(goals = s.goals.map { g ->
                val card = g.card
                if (g.sessionId == sessionId && card != null && card.id == answer.card) g.copy(question = "", card = card.answeredWith(answer)) else g
            })
        }
        return true
    }

    override fun answerInbox(id: String, approve: Boolean) = act {
        _state.update { s -> s.copy(approvals = s.approvals.filterNot { a -> a.id == id }) }
        try {
            it.answer(id, approve)
        } finally {
            loadApprovals()
        }
    }

    /** Uploads the files the user picked into the open chat. */
    fun upload(uris: List<Uri>) {
        val chat = state.value.chat ?: return
        val room = MAX_ATTACHMENTS - chat.attachments.size - chat.uploading
        if (uris.size > room) notice("A message takes at most $MAX_ATTACHMENTS files.")
        for (uri in uris.take(maxOf(room, 0))) {
            updateChat(chat.id) { it.copy(uploading = it.uploading + 1) }
            act { current ->
                try {
                    val (name, type, bytes) = withContext(Dispatchers.IO) { readFile(uri) }
                    val attachment = current.upload(name, type, bytes)
                    updateChat(chat.id) { it.copy(attachments = it.attachments + attachment) }
                } finally {
                    updateChat(chat.id) { it.copy(uploading = it.uploading - 1) }
                }
            }
        }
    }

    private fun readFile(uri: Uri): Triple<String, String?, ByteArray> {
        val resolver = getApplication<Application>().contentResolver
        val name = resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
            if (it.moveToFirst()) it.getString(0) else null
        } ?: "file"
        val bytes = resolver.openInputStream(uri)!!.use { input ->
            val out = java.io.ByteArrayOutputStream()
            val buffer = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(buffer)
                if (n < 0) break
                out.write(buffer, 0, n)
                if (out.size() > MAX_UPLOAD) throw java.io.IOException("$name is larger than 10 MB.")
            }
            out.toByteArray()
        }
        return Triple(name, resolver.getType(uri), bytes)
    }

    override fun removeAttachment(attachment: Attachment) {
        val id = state.value.chat?.id ?: return
        updateChat(id) { it.copy(attachments = it.attachments - attachment) }
    }

    /** Writes a chat's file to the place the user picked. */
    fun download(attachment: Attachment, target: Uri) = act { current ->
        val name = attachment.uploadName ?: return@act
        val bytes = current.download(name)
        withContext(Dispatchers.IO) {
            getApplication<Application>().contentResolver.openOutputStream(target)!!.use { it.write(bytes) }
        }
        notice("Saved ${attachment.name}.")
    }

    override suspend fun imageBytes(attachment: Attachment): ByteArray? {
        val name = attachment.uploadName ?: return null
        images.get(name)?.let { return it }
        return try {
            client?.download(name)?.also { images.put(name, it) }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            null
        }
    }

    override fun saveJob(id: String?, input: JobInput) = act {
        it.saveJob(id, input)
        loadJobs()
    }

    override fun runJob(id: String) = act {
        it.runJob(id)
        notice("Job started.")
        loadJobs()
    }

    override fun deleteJob(id: String) = act {
        it.deleteJob(id)
        loadJobs()
    }
}
