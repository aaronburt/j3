package dev.aaronburt.jammy

import android.app.Application
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36])
class LockTest {
    private val app = ApplicationProvider.getApplicationContext<Application>()
    private var clock = 0L
    private fun model() = LockViewModel(app) { clock }

    private fun LockViewModel.awayFor(millis: Long) {
        onBackground()
        clock += millis
        onForeground()
    }

    @Test
    fun offUntilTurnedOn() {
        val lock = model()
        lock.awayFor(3_600_000)
        assertEquals(LockState(), lock.state.value)
    }

    @Test
    fun locksAfterTimeAwayAndOnANewStart() {
        val lock = model()
        lock.setEnabled(true)
        lock.awayFor(5_000)
        assertEquals(false, lock.state.value.locked)
        lock.awayFor(31_000)
        assertEquals(true, lock.state.value.locked)
        lock.unlocked()
        assertEquals(false, lock.state.value.locked)
        assertEquals(LockState(enabled = true, locked = true), model().state.value)
    }
}
