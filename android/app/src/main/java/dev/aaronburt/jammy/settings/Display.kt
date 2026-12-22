package dev.aaronburt.jammy.settings

import android.content.Context
import androidx.compose.runtime.staticCompositionLocalOf

/** How Jammy looks on this phone. Kept here, not on the server. */
data class Display(
    val flavour: Flavour = Flavour.STRAWBERRY,
    val theme: ThemeChoice = ThemeChoice.SYSTEM,
    val tools: ToolCalls = ToolCalls.COLLAPSED,
)

/** [hue] matches the web UI's flavour of the same name, in degrees. */
enum class Flavour(val label: String, val hue: Float) {
    STRAWBERRY("Strawberry", 5f),
    BLUEBERRY("Blueberry", 285f),
    APRICOT("Apricot", 48f),
    KIWI("Kiwi", 148f),
}

enum class ThemeChoice(val label: String) { SYSTEM("Same as the phone"), LIGHT("Light"), DARK("Dark") }

enum class ToolCalls(val label: String) {
    HIDDEN("Hidden"),
    COLLAPSED("Collapsed"),
    EXPANDED("Expanded"),
}

val LocalToolCalls = staticCompositionLocalOf { ToolCalls.COLLAPSED }

interface DisplayStore {
    fun load(): Display
    fun save(display: Display)

    object None : DisplayStore {
        override fun load() = Display()
        override fun save(display: Display) {}
    }
}

class PreferenceDisplayStore(context: Context) : DisplayStore {
    private val prefs = context.getSharedPreferences("jammy-display", Context.MODE_PRIVATE)

    private inline fun <reified T : Enum<T>> read(key: String, fallback: T): T =
        enumValues<T>().firstOrNull { it.name == prefs.getString(key, null) } ?: fallback

    override fun load() = Display(
        read("flavour", Flavour.STRAWBERRY),
        read("theme", ThemeChoice.SYSTEM),
        read("tools", ToolCalls.COLLAPSED),
    )

    override fun save(display: Display) = prefs.edit()
        .putString("flavour", display.flavour.name)
        .putString("theme", display.theme.name)
        .putString("tools", display.tools.name)
        .apply()
}
