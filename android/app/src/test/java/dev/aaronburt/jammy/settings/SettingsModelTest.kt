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
