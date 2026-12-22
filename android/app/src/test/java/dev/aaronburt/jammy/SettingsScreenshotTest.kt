package dev.aaronburt.jammy

import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import com.github.takahirom.roborazzi.captureRoboImage
import dev.aaronburt.jammy.settings.AllowEntry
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

    @Test
    fun models() = capture("settings-models", SettingsState(page = Page.MODELS, settings = settings), expect = "Default model")

    @Test
    fun list() = capture("settings", SettingsState(), expect = "Models and providers")

    @Test
    fun approvals() = capture("settings-approvals", SettingsState(page = Page.APPROVALS, settings = settings), dark = true, expect = "shell_exec")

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
