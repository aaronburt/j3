package dev.aaronburt.jammy.update

import java.io.File
import java.io.IOException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class UpdateModelTest {
    private class Phone(var release: Release?) : UpdatePlatform {
        var allowed = true
        var checks = 0
        var installed = 0
        var broken = false
        override fun canInstall() = allowed
        override suspend fun latest(): Release? {
            checks++
            return release
        }
        override suspend fun download(release: Release, progress: (Long) -> Unit): File {
            if (broken) throw IOException("cut off")
            progress(release.size)
            return File("update.apk")
        }
        override suspend fun install(apk: File) {
            installed++
        }
    }

    private class Prefs(override var auto: Boolean = true, override var dismissed: String = "") : UpdatePrefs

    private var time = 0L
    private fun release(version: String, vararg commits: String) =
        Release(version, 100, "apk", "sums", commits.map { Change(it, "change $it") })

    private fun model(phone: Phone, prefs: Prefs = Prefs(), commit: String = "b") =
        UpdateModel(CoroutineScope(Dispatchers.Unconfined), phone, prefs, "1.44", commit) { time }

    @Test
    fun versionsCompareByNumber() {
        assertTrue(isNewer("1.10", "1.9"))
        assertTrue(isNewer("v2.0", "1.99"))
        assertFalse(isNewer("1.44", "1.44"))
        assertFalse(isNewer("1.46", "dev"))
    }

    @Test
    fun offersOnlyReleasesThatChangeTheApp() {
        val phone = Phone(release("1.46", "b", "a"))
        val model = model(phone)
        model.check()
        assertEquals(UpdatePhase.CURRENT, model.state.value.phase)

        phone.release = release("1.47", "d", "c", "b", "a")
        model.check()
        assertTrue(model.state.value.offerOnHome)
        assertEquals(listOf("change d", "change c"), model.state.value.changes)
    }

    @Test
    fun laterHidesThatVersionFromHome() {
        val prefs = Prefs()
        val phone = Phone(release("1.46", "c"))
        val model = model(phone, prefs)
        model.check()
        model.later()
        assertFalse(model.state.value.offerOnHome)
        assertEquals("1.46", prefs.dismissed)

        phone.release = release("1.47", "d")
        model.check()
        assertTrue(model.state.value.offerOnHome)
    }

    @Test
    fun checksOnOpeningAtMostEveryFewHours() {
        val phone = Phone(null)
        val model = model(phone)
        model.onForeground()
        model.onForeground()
        assertEquals(1, phone.checks)
        time += 7 * 60 * 60 * 1000L
        model.onForeground()
        assertEquals(2, phone.checks)
        model.setAuto(false)
        time += 7 * 60 * 60 * 1000L
        model.onForeground()
        assertEquals(2, phone.checks)
    }

    @Test
    fun buildsWithoutACommitNeverCheck() {
        val phone = Phone(release("1.46", "c"))
        model(phone, commit = "").onForeground()
        assertEquals(0, phone.checks)
    }

    @Test
    fun asksToBeAllowedThenCarriesOn() {
        val phone = Phone(release("1.46", "c")).apply { allowed = false }
        val model = model(phone)
        model.check()
        model.update()
        assertTrue(model.state.value.needsPermission)
        assertEquals(0, phone.installed)

        phone.allowed = true
        model.onForeground()
        assertEquals(1, phone.installed)
        assertEquals(UpdatePhase.INSTALLING, model.state.value.phase)
    }

    @Test
    fun failuresCanBeTriedAgain() {
        val phone = Phone(release("1.46", "c")).apply { broken = true }
        val model = model(phone)
        model.check()
        model.update()
        assertEquals(UpdatePhase.FAILED, model.state.value.phase)

        phone.broken = false
        model.update()
        assertEquals(1, phone.installed)
        model.installFailed(null)
        assertEquals(UpdatePhase.AVAILABLE, model.state.value.phase)
    }
}
