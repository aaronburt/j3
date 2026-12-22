package dev.aaronburt.jammy

import android.app.Application
import android.content.Context
import android.os.Looper
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onRoot
import androidx.test.core.app.ApplicationProvider
import com.github.takahirom.roborazzi.captureRoboImage
import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.ChatRow
import dev.aaronburt.jammy.chat.chatRows
import dev.aaronburt.jammy.chat.Decision
import dev.aaronburt.jammy.net.ApiJson
import dev.aaronburt.jammy.net.JammyClient
import dev.aaronburt.jammy.net.JobInput
import dev.aaronburt.jammy.ui.App
import dev.aaronburt.jammy.ui.JammyTheme
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.fail
import org.junit.Assume.assumeTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.util.concurrent.TimeUnit

/** Robolectric has no Android Keystore, so this stores values as they are. */
private class PlainCredentials(context: Context) : Credentials(context) {
    override fun seal(value: String?) = value
    override fun open(sealed: String?) = sealed
}

/**
 * Drives the app's model against a running Jammy server that has a working
 * model key and asks before shell_exec. Skipped unless JAMMY_E2E_URL and
 * JAMMY_E2E_TOKEN are set.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [36], qualifiers = "w393dp-h852dp-xhdpi")
class LiveServerTest {
    @get:Rule
    val compose = createComposeRule()

    private val url = System.getenv("JAMMY_E2E_URL")
    private val token = System.getenv("JAMMY_E2E_TOKEN")
    private val shots = mutableListOf<Pair<String, AppState>>()

    private fun await(what: String, condition: () -> Boolean) {
        repeat(900) {
            shadowOf(Looper.getMainLooper()).idleFor(100, TimeUnit.MILLISECONDS)
            if (condition()) return
            Thread.sleep(100)
        }
        fail("timed out waiting for $what")
    }

    private fun api(method: String, path: String, json: String?, cookie: String): String {
        val request = Request.Builder().url(url!!.toHttpUrl().resolve(path)!!)
            .header("Cookie", "jammy_session=$cookie")
            .method(method, json?.toRequestBody("application/json".toMediaType()))
            .build()
        return OkHttpClient().newCall(request).execute().use {
            assertEquals("$method $path", true, it.isSuccessful)
            it.body.string()
        }
    }

    @Test
    fun chatApprovalsAndJobs() {
        assumeTrue(url != null && token != null)
        val app = ApplicationProvider.getApplicationContext<Application>()
        val credentials = PlainCredentials(app)
        val model = AppViewModel(app, credentials)
        fun state() = model.state.value
        fun items() = state().chat?.transcript?.items.orEmpty()

        await("the sign-in screen") { state().phase == Phase.SIGNED_OUT }
        model.setVisible(true)
        model.signIn(url!!, "wrong token", "")
        await("a refusal") { state().signInError != null }
        model.signIn(url, token!!, "")
        await("a connection") { state().phase == Phase.READY && state().connected }
        assertEquals(false, state().outdatedServer)

        model.newChat()
        await("a new chat") { state().chat != null }
        model.send("Reply with exactly the word pong and nothing else.")
        await("pong") { state().chat?.transcript?.running == false && items().any { it is ChatItem.Reply && "pong" in it.text.lowercase() } }
        val chatId = state().chat!!.id
        await("a title") { state().sessions.any { it.id == chatId && it.title.startsWith("Reply with") } }

        model.send("Use the shell_exec tool to run `echo jammy-e2e`, then tell me what it printed.")
        await("an approval") { items().any { it is ChatItem.Approval && it.decision == Decision.PENDING } }
        shots += "live-approval-in-chat" to state()

        // The app goes to the background mid-turn: the turn must survive.
        model.setVisible(false)
        await("the socket to close") { !state().connected }
        model.closeChat()
        model.setVisible(true)
        await("a reconnect") { state().connected }
        model.selectTab(Tab.HOME)
        await("the inbox") { state().approvals.size == 1 }
        shots += "live-inbox" to state()

        model.openChat(chatId)
        await("the replayed approval") { items().any { it is ChatItem.Approval && it.decision == Decision.PENDING } }
        model.answer(items().filterIsInstance<ChatItem.Approval>().last(), true)
        await("the command's output") {
            items().any { it is ChatItem.Tool && it.output?.contains("jammy-e2e") == true } && state().chat?.transcript?.running == false
        }
        await("an empty inbox") { state().approvals.isEmpty() }
        // The answer shows on the command's own step, not as a line of its own.
        assertEquals(emptyList<Any>(), chatRows(items()).filterIsInstance<ChatRow.Answered>())
        shots += "live-chat" to state()
        model.closeChat()

        model.saveJob(null, JobInput("E2E job", "0 9 * * *", "Say hello"))
        await("the job") { state().jobs.any { it.name == "E2E job" } }
        model.selectTab(Tab.GOALS)
        shots += "live-jobs" to state()
        model.deleteJob(state().jobs.first { it.name == "E2E job" }.id)
        await("the job to go") { state().jobs.none { it.name == "E2E job" } }

        // Home's ask box opens a chat and sends what was typed.
        model.selectTab(Tab.HOME)
        model.setAsk("Reply with exactly the word ping and nothing else.")
        model.startChat()
        await("the asked chat") { state().chat?.transcript?.running == false && items().any { it is ChatItem.Reply && "ping" in it.text.lowercase() } }
        assertEquals("", state().ask)
        model.closeChat()

        // Goals and activity come from the server's own shapes.
        val goal = api("POST", "api/goals", """{"title":"E2E goal","objective":"Say hello","plan":[{"text":"one","done":true},{"text":"two","done":false}]}""", credentials.cookie!!)
        val goalId = ApiJson.parseToJsonElement(goal).jsonObject["id"]!!.jsonPrimitive.content
        model.selectTab(Tab.GOALS)
        await("the goal") { state().goals.any { it.id == goalId && it.plan.size == 2 } }
        shots += "live-goals" to state()
        model.selectTab(Tab.ACTIVITY)
        await("the activity") { state().activity.any { it.tool == "shell_exec" && it.status == "ok" } }
        shots += "live-activity" to state()
        model.selectTab(Tab.HOME)
        shots += "live-home" to state()
        api("DELETE", "api/goals/$goalId", null, credentials.cookie!!)

        // An HTML file opens from the server, and pins as an app that keeps its data.
        val page = "<!DOCTYPE html><title>Pin</title><p>e2e page</p>"
        val client = JammyClient(url.toHttpUrl(), cookie = credentials.cookie)
        val file = runBlocking { client.upload("pin.html", "text/html", page.encodeToByteArray()) }
        model.openFile(file)
        await("the file") { state().page?.html?.contains("e2e page") == true }
        model.closePage()
        val pinned = api("POST", "api/apps", """{"name":"E2E app","path":"${file.path}"}""", credentials.cookie!!)
        val appId = ApiJson.parseToJsonElement(pinned).jsonObject["id"]!!.jsonPrimitive.content
        model.selectTab(Tab.HOME)
        await("the pinned app") { state().apps.any { it.id == appId } }
        shots += "live-apps" to state()
        model.openApp(appId)
        await("its page") { state().page?.html?.contains("window.jammy") == true }
        model.savePage(appId, """{"done":true}""")
        await("the saved data") { state().page?.html?.contains(""""done":true""") == true }
        api("DELETE", "api/apps/$appId", null, credentials.cookie!!)
        await("an unpinned app to close") { state().page == null }

        // A second launch needs no token.
        model.setVisible(false)
        val relaunched = AppViewModel(app, credentials)
        await("the saved session") { relaunched.state.value.phase == Phase.READY }
        relaunched.signOut()
        await("sign out") { relaunched.state.value.phase == Phase.SIGNED_OUT }
        assertNull(credentials.cookie)

        val shown = mutableStateOf(shots.first().second)
        compose.setContent { JammyTheme { App(shown.value, object : Actions {}) } }
        for ((name, snapshot) in shots) {
            shown.value = snapshot
            compose.waitForIdle()
            // Markdown is parsed off the main thread.
            Thread.sleep(500)
            compose.waitForIdle()
            compose.onRoot().captureRoboImage("build/screenshots/$name.png")
        }
    }
}
