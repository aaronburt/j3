package dev.aaronburt.jammy

import android.app.Activity
import android.app.Application
import android.content.Context
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricManager.Authenticators.BIOMETRIC_WEAK
import android.hardware.biometrics.BiometricManager.Authenticators.DEVICE_CREDENTIAL
import android.hardware.biometrics.BiometricPrompt
import android.os.Build
import android.os.CancellationSignal
import android.os.SystemClock
import androidx.lifecycle.AndroidViewModel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update

/** How long the app may be away before it asks again, so that picking a file does not. */
private const val GRACE_MILLIS = 30_000L

// The phone's PIN or pattern is the way in when the sensor will not read.
private const val AUTHENTICATORS = BIOMETRIC_WEAK or DEVICE_CREDENTIAL

data class LockState(val enabled: Boolean = false, val locked: Boolean = false)

/**
 * The optional fingerprint lock. It is off until turned on, and only covers the
 * screen: the server's session is what signs the app in.
 */
class LockViewModel @JvmOverloads constructor(
    application: Application,
    private val now: () -> Long = SystemClock::elapsedRealtime,
) : AndroidViewModel(application) {
    private val prefs = application.getSharedPreferences("jammy-lock", Context.MODE_PRIVATE)
    private var leftAt: Long? = null

    // A new process starts locked.
    private val _state = MutableStateFlow(prefs.getBoolean("enabled", false).let { LockState(enabled = it, locked = it) })
    val state: StateFlow<LockState> = _state.asStateFlow()

    fun setEnabled(on: Boolean) {
        prefs.edit().putBoolean("enabled", on).apply()
        _state.value = LockState(enabled = on, locked = false)
    }

    fun unlocked() {
        leftAt = null
        _state.update { it.copy(locked = false) }
    }

    fun onBackground() {
        leftAt = now()
    }

    fun onForeground() {
        val away = leftAt?.let { now() - it } ?: return
        leftAt = null
        if (away >= GRACE_MILLIS) _state.update { it.copy(locked = it.enabled) }
    }
}

/** Whether this phone can verify its owner: Android 11 or later with a screen lock. */
fun Context.canAuthenticate(): Boolean =
    Build.VERSION.SDK_INT >= Build.VERSION_CODES.R &&
        getSystemService(BiometricManager::class.java)?.canAuthenticate(AUTHENTICATORS) == BiometricManager.BIOMETRIC_SUCCESS

/** Shows the system's fingerprint prompt. [onSuccess] runs only if the owner is verified. */
fun Activity.authenticate(title: String, onSuccess: () -> Unit) {
    // Without a screen lock there is nothing to ask for, so do not shut the owner out.
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R || !canAuthenticate()) return onSuccess()
    BiometricPrompt.Builder(this)
        .setTitle(title)
        .setAllowedAuthenticators(AUTHENTICATORS)
        .build()
        .authenticate(
            CancellationSignal(),
            mainExecutor,
            object : BiometricPrompt.AuthenticationCallback() {
                override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult?) = onSuccess()
            },
        )
}
