package dev.aaronburt.jammy.settings

import dev.aaronburt.jammy.net.JammyClient
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.newSingleThreadContext
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Test
import java.util.concurrent.TimeUnit

class SettingsModelTest {
    private val server = MockWebServer()
    @OptIn(kotlinx.coroutines.DelicateCoroutinesApi::class, kotlinx.coroutines.ExperimentalCoroutinesApi::class)
    private val main = newSingleThreadContext("main")
    private val scope = CoroutineScope(Job() + main)
    private lateinit var model: SettingsModel

    @Before
    fun start() {
        server.start()
        val client = JammyClient(server.url("/"), cookie = "abc")
        model = SettingsModel(scope, { client })
    }

    @After
    fun stop() {
        scope.cancel()
        main.close()
        server.close()
    }

    private fun reply(body: String, delayMs: Long = 0) =
        server.enqueue(MockResponse.Builder().body(body).headersDelay(delayMs, TimeUnit.MILLISECONDS).build())

    private suspend fun await(done: (SettingsState) -> Boolean) = withTimeout(5_000) {
        while (!done(model.state.value)) delay(10)
    }

    @Test
    fun aSlowLoadDoesNotUndoALaterChange() = runBlocking {
        reply("""{"secrets":[]}""", delayMs = 300)
        reply("""{"secrets":[{"name":"KEY"}]}""")
        model.open(Page.SECRETS)
        model.saveSecret("KEY", listOf("a.example.com"), "value-123") {}
        await { it.secrets != null && !it.saving && !it.loading }
        assertEquals(listOf("KEY"), model.state.value.secrets?.map { it.name })
    }

    private val account = """{"account":true,"username":"sam","devices":[{"id":"d1","name":"Jammy app","current":true}]}"""

    /** A model that records what it asks of the app. */
    private fun hosted(events: MutableList<String>): SettingsModel {
        val client = JammyClient(server.url("/"), cookie = "abc")
        return SettingsModel(
            scope,
            { client },
            host = object : AccountHost {
                override suspend fun renewingSession(change: suspend () -> Unit) {
                    events += "renewing"
                    change()
                    events += "cookie ${client.cookie}"
                }

                override fun usernameChanged(username: String) {
                    events += "username $username"
                }

                override fun leftAccount() {
                    events += "left"
                }
            },
        )
    }

    @Test
    fun aNewPasswordKeepsTheCookieTheServerSendsBack() = runBlocking {
        val events = mutableListOf<String>()
        model = hosted(events)
        server.enqueue(MockResponse.Builder().code(204).addHeader("Set-Cookie", "jammy_session=new; Path=/").build())
        reply(account)
        var done = false
        model.saveSignIn(" sam ", "a new long password", "the old password") { done = true }
        await { it.account != null && !it.saving }
        assertEquals(listOf("renewing", "cookie new", "username sam"), events)
        assertEquals(true, done)
        assertEquals(
            """{"current":"the old password","username":"sam","password":"a new long password"}""",
            server.takeRequest().body!!.utf8(),
        )
    }

    @Test
    fun aWrongPasswordIsShownAndNothingCloses() = runBlocking {
        server.enqueue(MockResponse.Builder().code(403).body("""{"error":"wrong password"}""").build())
        var done = false
        model.disableTotp("nope") { done = true }
        await { it.error != null && !it.saving }
        assertEquals("wrong password", model.state.value.error)
        assertEquals(false, done)
    }

    @Test
    fun aNewKeyIsShownEvenIfTheListCannotBeReloaded() = runBlocking {
        reply("""{"id":"k1","name":"script","key":"jmy_secret"}""")
        server.enqueue(MockResponse.Builder().code(500).body("""{"error":"could not load the account"}""").build())
        model.createKey("script", "read", 90, "the password")
        await { it.reveal != null && it.error != null }
        assertEquals("jmy_secret", model.state.value.reveal?.value)
        model.dismissReveal()
        assertEquals(null, model.state.value.reveal)
    }

    @Test
    fun signingThisPhoneOutLeavesTheAccount() = runBlocking {
        val events = mutableListOf<String>()
        model = hosted(events)
        server.enqueue(MockResponse.Builder().code(204).addHeader("Set-Cookie", "jammy_session=; Path=/; Max-Age=0").build())
        model.signOutDevice(Device("d1", current = true))
        withTimeout(5_000) { while ("left" !in events) delay(10) }
        assertEquals(listOf("renewing", "cookie null", "left"), events)
        assertEquals("/api/account/devices/d1", server.takeRequest().url.encodedPath)
    }

    @Test
    fun loadingStillEndsAfterAReset() = runBlocking {
        reply("""{"secrets":[]}""", delayMs = 300)
        model.open(Page.SECRETS)
        await { it.loading }
        model.reset()
        delay(100)
        reply("""{"secrets":[]}""")
        model.open(Page.SECRETS)
        await { it.secrets != null && !it.loading }
    }
}
