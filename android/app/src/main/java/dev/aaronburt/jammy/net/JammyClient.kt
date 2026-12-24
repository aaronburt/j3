package dev.aaronburt.jammy.net

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import okhttp3.Cookie
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.io.IOException
import java.util.concurrent.TimeUnit

/** [codeRequired] is a password sign-in that also needs an authenticator or recovery code. */
class ApiException(val status: Int, message: String, val codeRequired: Boolean = false) : IOException(message)

private const val SESSION_COOKIE = "jammy_session"
private const val MAX_DOWNLOAD = 12L * 1024 * 1024
private val userAgent: String =
    "JammyAndroid (${android.os.Build.MODEL.orEmpty().filter { it in ' '..'~' && it != '(' && it != ')' }})"

/**
 * The client for one Jammy server. Every request goes to [origin] and
 * redirects are not followed, so the cookie and any extra headers are never
 * sent anywhere else.
 */
class JammyClient(
    val origin: HttpUrl,
    private val headers: List<Pair<String, String>> = emptyList(),
    base: OkHttpClient = OkHttpClient(),
    cookie: String? = null,
) {
    /** The session cookie's value. Passwords and keys are never kept. */
    @Volatile
    var cookie: String? = cookie
        private set

    private val http = base.newBuilder()
        .followRedirects(false)
        .followSslRedirects(false)
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .build()

    private val socketHttp = http.newBuilder().pingInterval(25, TimeUnit.SECONDS).readTimeout(0, TimeUnit.SECONDS).build()

    private fun request(path: String, query: Map<String, String> = emptyMap()): Request.Builder {
        val url = origin.newBuilder().addPathSegments(path.removePrefix("/"))
        for ((k, v) in query) url.addQueryParameter(k, v)
        val builder = Request.Builder().url(url.build())
        // Names this phone in the server's list of signed-in devices.
        builder.header("User-Agent", userAgent)
        for ((name, value) in headers) builder.header(name, value)
        cookie?.let { builder.header("Cookie", "$SESSION_COOKIE=$it") }
        return builder
    }

    private suspend fun <T> execute(request: Request, read: (Response) -> T): T = withContext(Dispatchers.IO) {
        http.newCall(request).execute().use { response ->
            if (!response.isSuccessful) {
                val error = runCatching { ApiJson.parseToJsonElement(response.peekBody(8192).string()).jsonObject }.getOrNull()
                val message = runCatching { error!!["error"]!!.jsonPrimitive.content }.getOrNull()
                throw ApiException(
                    response.code,
                    message ?: if (response.isRedirect) "The server redirected. Check the address." else "The server answered ${response.code}.",
                    codeRequired = error?.get("code_required")?.toString() == "true",
                )
            }
            for (c in Cookie.parseAll(origin, response.headers)) {
                if (c.name == SESSION_COOKIE) cookie = c.value.ifEmpty { null }
            }
            read(response)
        }
    }

    /**
     * One request by path segments, for the screens outside the chat. Segments
     * are encoded, so a name with a slash in it cannot change the path.
     */
    internal suspend fun call(
        method: String,
        path: List<String>,
        json: JsonElement? = null,
        query: Map<String, String> = emptyMap(),
    ): String {
        require(path.all { it.isNotEmpty() && it != "." && it != ".." }) { "invalid name" }
        val url = origin.newBuilder()
        path.forEach { url.addPathSegment(it) }
        query.forEach { (k, v) -> url.addQueryParameter(k, v) }
        val body = json?.toString()?.toRequestBody("application/json".toMediaType())
            ?: if (method == "POST" || method == "PUT") empty else null
        return execute(request(path.first()).url(url.build()).method(method, body).build()) { it.body.string() }
    }

    private fun body(json: JsonObject): RequestBody = json.toString().toRequestBody("application/json".toMediaType())

    private val empty: RequestBody get() = ByteArray(0).toRequestBody(null)

    private fun segment(value: String): String {
        require(value.isNotEmpty() && value != "." && value != ".." && value.all { it.isLetterOrDigit() || it in "._-" }) { "invalid id" }
        return value
    }

    private suspend fun <T> get(path: String, serializer: kotlinx.serialization.KSerializer<T>, query: Map<String, String> = emptyMap()): T =
        execute(request(path, query).build()) { ApiJson.decodeFromString(serializer, it.body.string()) }

    /** Signs in with the access key, which works until the server has a username and password. */
    suspend fun login(token: String) = signIn(buildJsonObject { put("token", token) })

    /** [code] is only needed when the account uses authenticator codes. */
    suspend fun login(username: String, password: String, code: String) = signIn(
        buildJsonObject {
            put("username", username)
            put("password", password)
            put("code", code)
        },
    )

    /** False if this server has no username and password, or is too old to have them. */
    suspend fun hasAccount(): Boolean = try {
        execute(request("api/auth/methods").build()) {
            ApiJson.parseToJsonElement(it.body.string()).jsonObject["account"]?.jsonPrimitive?.content == "true"
        }
    } catch (e: ApiException) {
        if (e.status != 401 && e.status != 404) throw e
        false
    }

    private suspend fun signIn(credentials: JsonObject) {
        cookie = null
        execute(request("api/auth/login").post(body(credentials)).build()) {}
        if (cookie == null) throw ApiException(0, "The server did not sign this app in.")
    }

    /** Extends the session. Returns false if the server is too old to do that. */
    suspend fun refresh(): Boolean = try {
        execute(request("api/auth/refresh").post(empty).build()) { true }
    } catch (e: ApiException) {
        if (e.status != 404) throw e
        me()
        false
    }

    suspend fun me() = execute(request("api/auth/me").build()) {}

    suspend fun logout() = execute(request("api/auth/logout").post(empty).build()) {}

    /** Tells the server this phone's time zone, which it reads schedules in. */
    suspend fun reportTimeZone(zone: String) =
        execute(request("api/timezone").put(body(buildJsonObject { put("detected", zone) })).build()) {}

    suspend fun sessions(): List<Session> = get("api/sessions", ListSerializer(Session.serializer()))

    suspend fun createSession(): Session =
        execute(request("api/sessions").post(empty).build()) { ApiJson.decodeFromString(Session.serializer(), it.body.string()) }

    suspend fun updateSession(id: String, title: String? = null, provider: String? = null, model: String? = null) {
        val json = buildJsonObject {
            title?.let { put("title", it) }
            provider?.let { put("provider", it) }
            model?.let { put("model", it) }
        }
        execute(request("api/sessions/${segment(id)}").patch(body(json)).build()) {}
    }

    suspend fun deleteSession(id: String) = execute(request("api/sessions/${segment(id)}").delete().build()) {}

    suspend fun messages(id: String): List<Message> = get("api/sessions/${segment(id)}/messages", ListSerializer(Message.serializer()))

    suspend fun search(query: String): List<SearchHit> = get("api/search", ListSerializer(SearchHit.serializer()), mapOf("q" to query))

    suspend fun approvals(): List<Approval> = get("api/approvals", ListSerializer(Approval.serializer()))

    suspend fun answer(approvalId: String, approve: Boolean) = execute(
        request("api/approvals/${segment(approvalId)}").post(body(buildJsonObject { put("approve", approve) })).build(),
    ) {}

    suspend fun jobs(): List<Job> = get("api/crons", ListSerializer(Job.serializer()))

    suspend fun saveJob(id: String?, input: JobInput) {
        val json = ApiJson.encodeToString(JobInput.serializer(), input).toRequestBody("application/json".toMediaType())
        val builder = if (id == null) request("api/crons").post(json) else request("api/crons/${segment(id)}").put(json)
        execute(builder.build()) {}
    }

    suspend fun runJob(id: String) = execute(request("api/crons/${segment(id)}/run").post(empty).build()) {}

    suspend fun deleteJob(id: String) = execute(request("api/crons/${segment(id)}").delete().build()) {}

    suspend fun goals(): List<Goal> = get("api/goals", ListSerializer(Goal.serializer()))

    suspend fun checkGoal(id: String) = execute(request("api/goals/${segment(id)}/check").post(empty).build()) {}

    /** The newest activity, or what came before the cursor [before]. */
    suspend fun activity(before: String = ""): ActivityPage =
        get("api/activity", ActivityPage.serializer(), if (before.isEmpty()) emptyMap() else mapOf("before" to before))

    suspend fun intro(): Intro = get("api/intro", Intro.serializer())

    /** Has other suggestions written now. */
    suspend fun refreshIntro(): Intro =
        execute(request("api/intro").post(empty).build()) { ApiJson.decodeFromString(Intro.serializer(), it.body.string()) }

    suspend fun apps(): List<PinnedApp> = get("api/apps", ListSerializer(PinnedApp.serializer()))

    /** An app's page, with its saved data in it. */
    suspend fun appPage(id: String): ByteArray = bytes(request("api/apps/${segment(id)}/page").build())

    /** Keeps the one JSON value an app's page asked to save. */
    suspend fun saveAppState(id: String, state: JsonElement) = execute(
        request("api/apps/${segment(id)}/state").put(body(buildJsonObject { put("state", state) })).build(),
    ) {}

    suspend fun settings(): Settings = get("api/settings", Settings.serializer())

    suspend fun upload(name: String, contentType: String?, bytes: ByteArray): Attachment {
        val type = runCatching { contentType?.toMediaType() }.getOrNull() ?: "application/octet-stream".toMediaType()
        val form = MultipartBody.Builder().setType(MultipartBody.FORM)
            .addFormDataPart("file", name, bytes.toRequestBody(type))
            .build()
        return execute(request("api/uploads").post(form).build()) { ApiJson.decodeFromString(Attachment.serializer(), it.body.string()) }
    }

    suspend fun download(uploadName: String): ByteArray = bytes(request("api/uploads/${segment(uploadName)}").build())

    private suspend fun bytes(request: Request): ByteArray = execute(request) {
        if (it.body.source().request(MAX_DOWNLOAD + 1)) throw ApiException(0, "That file is too large.")
        it.body.bytes()
    }

    /** Opens /ws. No Origin header is sent: the server expects one only from browsers. */
    fun socket(listener: WebSocketListener): WebSocket = socketHttp.newWebSocket(request("ws").build(), listener)

    fun send(socket: WebSocket, message: ClientMessage): Boolean =
        socket.send(ApiJson.encodeToString(ClientMessage.serializer(), message))
}
