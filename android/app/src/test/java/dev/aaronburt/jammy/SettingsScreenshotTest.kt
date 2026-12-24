package dev.aaronburt.jammy

import androidx.compose.foundation.layout.Column
import androidx.compose.material3.Surface
import dev.aaronburt.jammy.update.*
import java.io.File
import kotlinx.coroutines.Dispatchers
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import com.github.takahirom.roborazzi.captureRoboImage
import dev.aaronburt.jammy.settings.Account
import dev.aaronburt.jammy.settings.AllowEntry
import dev.aaronburt.jammy.settings.ApiKey
import dev.aaronburt.jammy.settings.Device
import dev.aaronburt.jammy.settings.Passkey
import dev.aaronburt.jammy.settings.AuditEntry
import dev.aaronburt.jammy.settings.Display
import dev.aaronburt.jammy.settings.Flavour
import dev.aaronburt.jammy.settings.Page
import dev.aaronburt.jammy.settings.ProviderInfo
import dev.aaronburt.jammy.settings.ServerSettings
import dev.aaronburt.jammy.settings.SettingsModel
import dev.aaronburt.jammy.settings.SettingsState
import dev.aaronburt.jammy.ui.App
import dev.aaronburt.jammy.ui.JammyTheme
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [36], qualifiers = "w393dp-h852dp-xhdpi")
class SettingsScreenshotTest {
    @get:Rule
    val compose = createComposeRule()

    private val settings = ServerSettings(
        defaultProvider = "opencode",
        defaultModel = "deepseek-v4.1-flash",
        goalSteps = 100,
        goalExtendSteps = 25,
        goalMaxExtensions = 10,
        heartbeatMinutes = 15,
        reasoningEffort = "auto",
        approvals = mapOf("shell_exec" to "smart"),
        providers = listOf(
            ProviderInfo("opencode", true, "…4f2a", models = listOf("deepseek-v4.1-flash")),
            ProviderInfo("openai", true, "…9c01"),
        ),
    )

    private fun capture(name: String, shown: SettingsState, dark: Boolean = false, expect: String) {
        val model = SettingsModel(CoroutineScope(Job()), { null }, initial = shown)
        val actions = object : Actions {
            override val settings = model
        }
        val state = AppState(phase = Phase.READY, connected = true, tab = Tab.MORE, address = "https://jammy.example.com/")
        compose.setContent { JammyTheme(dark, shown.display.flavour) { App(state, actions) } }
        compose.onNodeWithText(expect).assertExists()
        compose.onRoot().captureRoboImage("build/screenshots/$name.png")
    }

    private fun updates(state: UpdatePhase, name: String, expect: String) {
        val release = Release("1.46", 14_600_000, "", "", listOf(Change("c", "Update the app from Settings")))
        val platform = object : UpdatePlatform {
            override fun canInstall() = true
            override suspend fun latest() = release
            override suspend fun download(release: Release, progress: (Long) -> Unit) = File("")
            override suspend fun install(apk: File) {}
        }
        val prefs = object : UpdatePrefs {
            override var auto = true
            override var dismissed = ""
        }
        val model = UpdateModel(CoroutineScope(Dispatchers.Unconfined), platform, prefs, "1.44", "b")
        model.check()
        val shown = UpdateState(true, "1.44", state, release, 8_700_000, listOf("Update the app from Settings"))
        compose.setContent {
            JammyTheme(false, Flavour.STRAWBERRY) {
                Surface { Column { if (state == UpdatePhase.AVAILABLE) UpdateOffer(shown, {}, {}); UpdatesContent(shown, model) {} } }
            }
        }
        compose.onNodeWithText(expect).assertExists()
        compose.onRoot().captureRoboImage("build/screenshots/$name.png")
    }

    @Test
    fun updateReady() = updates(UpdatePhase.AVAILABLE, "update-ready", "Version 1.46 is ready")

    @Test
    fun updateDownloading() = updates(UpdatePhase.DOWNLOADING, "update-downloading", "Downloading 1.46")

    @Test
    fun models() = capture("settings-models", SettingsState(page = Page.MODELS, settings = settings), expect = "Default model")

    @Test
    fun list() = capture("settings", SettingsState(), expect = "Models and providers")

    @Test
    fun approvals() = capture("settings-approvals", SettingsState(page = Page.APPROVALS, settings = settings), dark = true, expect = "shell_exec")

    @Test
    fun account() {
        val now = System.currentTimeMillis() / 1000
        capture(
            "settings-account",
            SettingsState(
                page = Page.ACCOUNT,
                account = Account(
                    account = true,
                    username = "sam",
                    totp = true,
                    recoveryCodes = 9,
                    passkeys = listOf(Passkey("p1", "Laptop", now - 86_400 * 12, now - 3_600)),
                    keys = listOf(ApiKey("k1", "Backup script", "read", "…9f3c", now - 86_400 * 30, now - 7_200, now + 86_400 * 60)),
                    devices = listOf(
                        Device("d1", "Jammy app on Pixel 8", "password and code", now - 86_400, now, current = true),
                        Device("d2", "Firefox on Linux", "passkey", now - 86_400 * 5, now - 86_400 * 2),
                    ),
                ),
            ),
            expect = "Signed-in devices",
        )
    }

    @Test
    fun network() = capture(
        "settings-network",
        SettingsState(
            page = Page.NETWORK,
            display = Display(Flavour.BLUEBERRY),
            allow = listOf(AllowEntry("*.wikipedia.org", "default"), AllowEntry("pypi.org", "you")),
            audit = listOf(
                AuditEntry(2, "workspace", "CONNECT", "example.com", false, "2026-12-20T09:30:00Z"),
                AuditEntry(1, "workspace", "CONNECT", "pypi.org", true, "2026-12-20T09:29:00Z"),
            ),
        ),
        expect = "CONNECT example.com",
    )
}
