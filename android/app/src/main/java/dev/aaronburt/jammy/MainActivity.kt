package dev.aaronburt.jammy

import android.content.ActivityNotFoundException
import android.content.Intent
import android.os.Bundle
import android.security.KeyChain
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.core.net.toUri
import androidx.core.view.WindowCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.aaronburt.jammy.net.Attachment
import dev.aaronburt.jammy.settings.LocalToolCalls
import dev.aaronburt.jammy.settings.ThemeChoice
import dev.aaronburt.jammy.ui.App
import dev.aaronburt.jammy.ui.FingerprintLock
import dev.aaronburt.jammy.ui.JammyTheme
import dev.aaronburt.jammy.ui.LocalFingerprintLock
import dev.aaronburt.jammy.ui.LockScreen
import dev.aaronburt.jammy.update.InstallEvent
import dev.aaronburt.jammy.update.installEvents
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    private val model: AppViewModel by viewModels()
    private val lock: LockViewModel by viewModels()
    private var saving: Attachment? = null

    private val picker = registerForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { model.upload(it) }

    private val saver = registerForActivityResult(ActivityResultContracts.CreateDocument("application/octet-stream")) { uri ->
        val attachment = saving
        saving = null
        if (uri != null && attachment != null) model.download(attachment, uri)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        // Actions that need an Activity are handled here; the rest go to the model.
        val actions = object : Actions by model {
            // Delegation does not forward overrides of suspend defaults unless named.
            override suspend fun imageBytes(attachment: Attachment) = model.imageBytes(attachment)

            override fun attach() = picker.launch(arrayOf("*/*"))

            override fun saveFile(attachment: Attachment) {
                saving = attachment
                saver.launch(attachment.name)
            }

            override fun pickCertificate() = KeyChain.choosePrivateKeyAlias(
                this@MainActivity,
                { alias -> if (alias != null) runOnUiThread { model.certificateChosen(alias) } },
                null, null, null, null,
            )

            override fun openWeb() {
                try {
                    startActivity(Intent(Intent.ACTION_VIEW, model.state.value.address.toUri()))
                } catch (_: ActivityNotFoundException) {
                }
            }
        }
        // Android's install prompt can only be opened while the app is on screen.
        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.STARTED) {
                installEvents.collect { event ->
                    if (event == null) return@collect
                    installEvents.value = null
                    when (event) {
                        is InstallEvent.Confirm -> try {
                            startActivity(event.prompt)
                        } catch (_: ActivityNotFoundException) {
                            model.updates.installFailed("this phone has no installer")
                        }
                        is InstallEvent.Failed -> model.updates.installFailed(event.reason)
                    }
                }
            }
        }
        setContent {
            val state by model.state.collectAsStateWithLifecycle()
            val locking by lock.state.collectAsStateWithLifecycle()
            // Keeps drafts and scroll positions while the lock screen covers them.
            val screens = rememberSaveableStateHolder()
            val settings by model.settings.state.collectAsStateWithLifecycle()
            val display = settings.display
            val dark = when (display.theme) {
                ThemeChoice.SYSTEM -> isSystemInDarkTheme()
                ThemeChoice.LIGHT -> false
                ThemeChoice.DARK -> true
            }
            // The bar icons must contrast with the app's theme, not the phone's.
            // Set before the screens below draw, so Home can still override it for its header.
            DisposableEffect(dark) {
                WindowCompat.getInsetsController(window, window.decorView).apply {
                    isAppearanceLightStatusBars = !dark
                    isAppearanceLightNavigationBars = !dark
                }
                onDispose {}
            }
            JammyTheme(dark, display.flavour) {
                if (locking.locked && state.phase == Phase.READY) {
                    LockScreen(onUnlock = { authenticate("Unlock Jammy", lock::unlocked) }, onSignOut = actions::signOut)
                } else {
                    CompositionLocalProvider(
                        LocalFingerprintLock provides fingerprintLock(locking),
                        LocalToolCalls provides display.tools,
                    ) {
                        screens.SaveableStateProvider("app") { App(state, actions) }
                    }
                }
            }
        }
    }

    /** Null where the phone cannot do it, which hides the setting. */
    private fun fingerprintLock(locking: LockState): FingerprintLock? {
        if (!canAuthenticate()) return null
        return FingerprintLock(locking.enabled) { on ->
            // Turning it on or off both take the finger that it asks for.
            authenticate(if (on) "Turn on fingerprint lock" else "Turn off fingerprint lock") { lock.setEnabled(on) }
        }
    }

    override fun onStart() {
        super.onStart()
        lock.onForeground()
        model.setVisible(true)
    }

    override fun onStop() {
        super.onStop()
        if (!isChangingConfigurations) {
            model.setVisible(false)
            lock.onBackground()
        }
    }
}
