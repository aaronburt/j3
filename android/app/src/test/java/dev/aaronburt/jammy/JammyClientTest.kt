package dev.aaronburt.jammy

import dev.aaronburt.jammy.net.ApiException
import dev.aaronburt.jammy.net.ApiJson
import dev.aaronburt.jammy.net.JammyClient
import kotlinx.coroutines.runBlocking
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.assertThrows
import org.junit.Before
import org.junit.Test

class JammyClientTest {
    private val server = MockWebServer()
    private lateinit var client: JammyClient

    @Before
    fun start() {
        server.start()
        client = JammyClient(server.url("/"), listOf("X-Proxy" to "1"))
    }

    @After
    fun stop() = server.close()

    private fun reply(code: Int, body: String = "", vararg headers: Pair<String, String>) {
        val response = MockResponse.Builder().code(code).body(body)
        for ((k, v) in headers) response.addHeader(k, v)
        server.enqueue(response.build())
    }

    @Test
    fun loginKeepsTheCookieAndSendsItWithTheExtraHeaders() = runBlocking {
        reply(204, "", "Set-Cookie" to "jammy_session=abc; Path=/; HttpOnly")
        client.login("secret")
        assertEquals("abc", client.cookie)
        val login = server.takeRequest()
        assertEquals("""{"token":"secret"}""", login.body!!.utf8())

        reply(200, "[]")
        client.sessions()
        val list = server.takeRequest()
        assertEquals("jammy_session=abc", list.headers["Cookie"])
        assertEquals("1", list.headers["X-Proxy"])
        assertNull(list.headers["Authorization"])
    }

    @Test
    fun passwordSignInSendsTheCodeAndSaysWhenOneIsNeeded() = runBlocking {
        reply(401, """{"error":"enter the code from your authenticator app","code_required":true}""")
        val error = assertThrows(ApiException::class.java) { runBlocking { client.login("aaron", "correct horse", "") } }
        assertTrue(error.codeRequired)
        server.takeRequest()

        reply(204, "", "Set-Cookie" to "jammy_session=abc; Path=/; HttpOnly")
        client.login("aaron", "correct horse", "123456")
        val sent = server.takeRequest()
        assertEquals("""{"username":"aaron","password":"correct horse","code":"123456"}""", sent.body!!.utf8())
        assertTrue(sent.headers["User-Agent"]!!.startsWith("JammyAndroid"))
    }

    @Test
    fun serversWithoutAccountsSaySo() = runBlocking {
        reply(200, """{"account":true,"passkey":false}""")
        assertTrue(client.hasAccount())
        reply(401, """{"error":"unauthorized"}""")
        assertFalse(client.hasAccount())
    }

    @Test
    fun refreshOnAnOlderServerFallsBackToCheckingTheSession() = runBlocking {
        reply(404, """{"error":"not found"}""")
        reply(204)
        assertFalse(client.refresh())
        assertEquals("/api/auth/refresh", server.takeRequest().url.encodedPath)
        assertEquals("/api/auth/me", server.takeRequest().url.encodedPath)
    }

    @Test
    fun errorsCarryTheServersMessage() {
        reply(401, """{"error":"unauthorized"}""")
        val error = assertThrows(ApiException::class.java) { runBlocking { client.sessions() } }
        assertEquals(401, error.status)
        assertEquals("unauthorized", error.message)
    }

    @Test
    fun redirectsAreNotFollowed() {
        reply(302, "", "Location" to "https://elsewhere.example/")
        assertThrows(ApiException::class.java) { runBlocking { client.sessions() } }
        assertEquals(1, server.requestCount)
    }

    @Test
    fun pinnedAppsAreListedOpenedAndSaved() = runBlocking {
        reply(200, """[{"id":"a1","name":"Tracker","rev":3,"schedule":"","paused":false}]""")
        assertEquals(3, client.apps().single().rev)
        assertEquals("/api/apps", server.takeRequest().url.encodedPath)

        reply(200, "<!DOCTYPE html><p>hi</p>")
        assertEquals("<!DOCTYPE html><p>hi</p>", client.appPage("a1").decodeToString())
        assertEquals("/api/apps/a1/page", server.takeRequest().url.encodedPath)

        reply(204)
        client.saveAppState("a1", ApiJson.parseToJsonElement("""{"done":[1]}"""))
        val save = server.takeRequest()
        assertEquals("PUT", save.method)
        assertEquals("""{"state":{"done":[1]}}""", save.body!!.utf8())
    }

    @Test
    fun goalsAndActivityAreRead() = runBlocking {
        reply(200, """[{"id":"g1","title":"Water","plan":[{"text":"a","done":true}],"question":"When?","session_id":"s1","next_check_at":null}]""")
        val goal = client.goals().single()
        assertEquals("When?", goal.question)
        assertEquals(true, goal.plan.single().done)
        assertEquals("/api/goals", server.takeRequest().url.encodedPath)

        reply(200, """{"entries":[{"id":"m1.0","type":"tool","tool":"shell_exec","status":"ok","summary":"ls"}],"next":"4.0"}""")
        assertEquals("4.0", client.activity().next)
        assertEquals(null, server.takeRequest().url.query)
        reply(200, """{"entries":[]}""")
        client.activity("4.0")
        assertEquals("before=4.0", server.takeRequest().url.query)
    }

    @Test
    fun idsCannotChangeThePath() {
        assertThrows(IllegalArgumentException::class.java) { runBlocking { client.messages("../settings") } }
        assertEquals(0, server.requestCount)
    }
}
