package dev.aaronburt.jammy.update

import java.io.File
import java.io.IOException
import java.security.MessageDigest
import kotlinx.coroutines.runBlocking
import mockwebserver3.Dispatcher
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import mockwebserver3.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Before
import org.junit.Test

class GitHubReleasesTest {
    private val server = MockWebServer()
    private val files = mutableMapOf<String, String>()
    private val apk = "not really an apk"

    @Before
    fun start() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val body = files[request.url.encodedPath] ?: return MockResponse.Builder().code(404).build()
                return MockResponse.Builder().body(body).build()
            }
        }
        server.start()
        files["/dl/jammy-v1.46.apk"] = apk
        files["/dl/android.json"] = """{"changes":[{"commit":"c","subject":"Add updates"}]}"""
        val sum = MessageDigest.getInstance("SHA-256").digest(apk.toByteArray()).joinToString("") { "%02x".format(it) }
        files["/dl/SHA256SUMS"] = "$sum  jammy-v1.46.apk\n"
        publish("jammy-v1.46.apk", "SHA256SUMS", "android.json")
    }

    @After
    fun stop() = server.close()

    private fun url(path: String) = server.url(path).toString()

    private fun publish(vararg names: String) {
        val assets = names.joinToString(",") { """{"name":"$it","size":17,"browser_download_url":"${url("/dl/$it")}"}""" }
        files["/latest"] = """{"tag_name":"v1.46","body":"notes","assets":[$assets]}"""
    }

    private fun releases(prefix: String = url("/dl/")) = GitHubReleases(url("/latest"), prefix)

    @Test
    fun readsAReleaseAndChecksTheDownload() = runBlocking {
        val release = releases().latest()!!
        assertEquals("1.46", release.version)
        assertEquals(listOf(Change("c", "Add updates")), release.changes)
        val into = File.createTempFile("update", ".apk")
        assertEquals(apk, releases().download(release, into) {}.readText())

        files["/dl/jammy-v1.46.apk"] = "something else"
        assertThrows(IOException::class.java) { runBlocking { releases().download(release, into) {} } }
        assertFalse(into.exists())
    }

    @Test
    fun ignoresReleasesItCannotTrustOrJudge() = runBlocking {
        assertNull(releases(prefix = "https://github.com/aaronburt/j3/releases/download/").latest())
        publish("jammy-debug.apk", "SHA256SUMS", "android.json")
        assertNull(releases().latest())
        publish("jammy-v1.46.apk", "SHA256SUMS")
        assertNull(releases().latest())
    }
}
