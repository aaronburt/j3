package dev.aaronburt.jammy.settings

import dev.aaronburt.jammy.net.JammyClient
import kotlinx.coroutines.runBlocking
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class SettingsApiTest {
    private val server = MockWebServer()
    private lateinit var client: JammyClient

    @Before
    fun start() {
        server.start()
        client = JammyClient(server.url("/"), cookie = "abc")
    }

    @After
    fun stop() = server.close()

    private fun reply(body: String) = server.enqueue(MockResponse.Builder().body(body).build())

    @Test
    fun aNameCannotChangeThePath() = runBlocking {
        reply("""{"secrets":[]}""")
        client.deleteSecret("a/b?c")
        assertEquals("/api/secrets/a%2Fb%3Fc", server.takeRequest().url.encodedPath)
        assertThrows(IllegalArgumentException::class.java) { runBlocking { client.deleteProvider("..") } }
        Unit
    }

    @Test
    fun onlyTheChangedMcpServerCarriesHeaders() = runBlocking {
        reply("""{"servers":[]}""")
        client.putMcpServers(
            listOf(McpServer("old", "https://a.example/mcp"), McpServer("new", "https://b.example/mcp")),
            changed = "new",
            headers = mapOf("Authorization" to "Bearer t"),
        )
        assertEquals(
            """{"servers":[{"name":"old","url":"https://a.example/mcp"},""" +
                """{"name":"new","url":"https://b.example/mcp","headers":{"Authorization":"Bearer t"}}]}""",
            server.takeRequest().body!!.utf8(),
        )
    }

    @Test
    fun aKeyLeftBlankIsNotSent() = runBlocking {
        reply("""{"providers":[]}""")
        client.putProvider("openai", null, "", listOf("m"))
        assertEquals("""{"base_url":"","models":["m"]}""", server.takeRequest().body!!.utf8())
    }

    @Test
    fun theAllowlistMatchesAsTheProxyDoes() {
        val entries = listOf(AllowEntry("*.example.com"), AllowEntry("pypi.org"))
        assertTrue(allowed(entries, "a.example.com."))
        assertTrue(allowed(entries, "PyPI.org"))
        assertFalse(allowed(entries, "example.com"))
        assertFalse(allowed(entries, "badexample.com"))
        assertFalse(allowed(entries, "files.pypi.org"))
    }
}
