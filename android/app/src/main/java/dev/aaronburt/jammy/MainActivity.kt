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
import androidx.core.net.toUri
import androidx.core.view.WindowCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.aaronburt.jammy.net.Attachment
import dev.aaronburt.jammy.settings.LocalToolCalls
import dev.aaronburt.jammy.settings.ThemeChoice
import dev.aaronburt.jammy.ui.App
import dev.aaronburt.jammy.ui.JammyTheme

class MainActivity : ComponentActivity() {
    private val model: AppViewModel by viewModels()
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
        setContent {
            val state by model.state.collectAsStateWithLifecycle()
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
                CompositionLocalProvider(LocalToolCalls provides display.tools) { App(state, actions) }
            }
        }
    }

    override fun onStart() {
        super.onStart()
        model.setVisible(true)
    }

    override fun onStop() {
        super.onStop()
        if (!isChangingConfigurations) model.setVisible(false)
    }
}
