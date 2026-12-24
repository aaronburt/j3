package dev.aaronburt.jammy.update

import java.io.File
import java.io.IOException
import java.security.MessageDigest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response

private const val MAX_APK = 200L * 1024 * 1024
private const val MAX_TEXT = 1L * 1024 * 1024

/**
 * Reads the app's releases. It has its own HTTP client, so nothing that signs
 * in to the person's server is ever sent to GitHub.
 */
class GitHubReleases(
    private val latestUrl: String = "https://api.github.com/repos/aaronburt/j3/releases/latest",
    private val assetPrefix: String = "https://github.com/aaronburt/j3/releases/download/",
    private val http: OkHttpClient = OkHttpClient(),
) {
    @Serializable
    private data class Asset(val name: String, val size: Long = 0, @SerialName("browser_download_url") val url: String)

    @Serializable
    private data class Published(@SerialName("tag_name") val tag: String, val assets: List<Asset> = emptyList())

    @Serializable
    private data class Commit(val commit: String, val subject: String = "")

    @Serializable
    private data class AppChanges(val changes: List<Commit> = emptyList())

    private val json = Json { ignoreUnknownKeys = true }

    /** Null if the newest release has no app that could be installed over this one. */
    suspend fun latest(): Release? = withContext(Dispatchers.IO) {
        val published = json.decodeFromString<Published>(text(latestUrl))
        val assets = published.assets.filter { it.url.startsWith(assetPrefix) }.associateBy { it.name }
        val apk = assets["jammy-${published.tag}.apk"] ?: return@withContext null
        val sums = assets["SHA256SUMS"] ?: return@withContext null
        val changes = assets["android.json"] ?: return@withContext null
        Release(
            version = published.tag.removePrefix("v"),
            size = apk.size,
            apkUrl = apk.url,
            sumsUrl = sums.url,
            changes = json.decodeFromString<AppChanges>(text(changes.url)).changes.map { Change(it.commit, it.subject) },
        )
    }

    /** Saves the APK to [into], and keeps it only if it matches the release's checksum. */
    suspend fun download(release: Release, into: File, progress: (Long) -> Unit): File = withContext(Dispatchers.IO) {
        val name = "jammy-v${release.version}.apk"
        val expected = text(release.sumsUrl).lineSequence()
            .map { it.trim().split(Regex("\\s+")) }
            .firstOrNull { it.size == 2 && it[1].removePrefix("*") == name }
            ?.get(0)?.lowercase()
            ?: throw IOException("no checksum for $name")
        val digest = MessageDigest.getInstance("SHA-256")
        var done = 0L
        get(release.apkUrl).use { response ->
            val input = response.body.byteStream()
            into.outputStream().use { output ->
                val buffer = ByteArray(64 * 1024)
                while (true) {
                    ensureActive()
                    val read = input.read(buffer)
                    if (read < 0) break
                    done += read
                    if (done > MAX_APK) throw IOException("the download is too large")
                    digest.update(buffer, 0, read)
                    output.write(buffer, 0, read)
                    progress(done)
                }
            }
        }
        if (digest.digest().joinToString("") { "%02x".format(it) } != expected) {
            into.delete()
            throw IOException("the download does not match its checksum")
        }
        into
    }

    private fun get(url: String): Response {
        val response = http.newCall(Request.Builder().url(url).header("User-Agent", "jammy-android").build()).execute()
        if (!response.isSuccessful) {
            response.close()
            throw IOException("GitHub answered ${response.code}")
        }
        return response
    }

    private fun text(url: String): String = get(url).use { response ->
        val source = response.body.source()
        if (source.request(MAX_TEXT + 1)) throw IOException("the answer is too large")
        source.readUtf8()
    }
}
