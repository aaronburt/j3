package dev.aaronburt.jammy.settings

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.Icon
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import java.time.ZoneId

@Composable
fun AppearancePage(state: SettingsState, model: SettingsModel) {
    Hint("These are kept on this phone.")
    ChoiceRow("Flavour", state.display.flavour.name, Flavour.entries.map { it.name to it.label }) {
        model.setDisplay(state.display.copy(flavour = Flavour.valueOf(it)))
    }
    ChoiceRow("Dark mode", state.display.theme.name, ThemeChoice.entries.map { it.name to it.label }) {
        model.setDisplay(state.display.copy(theme = ThemeChoice.valueOf(it)))
    }
}

@Composable
fun TimeZonePage(state: SettingsState, model: SettingsModel) {
    var filter by rememberSaveable { mutableStateOf("") }
    val all = remember { ZoneId.getAvailableZoneIds().filter { '/' in it && !it.startsWith("SystemV") }.plus("UTC").sorted() }
    val matches = remember(filter) { all.filter { it.contains(filter.trim().replace(' ', '_'), ignoreCase = true) } }
    PageFrame(state, Page.TIME_ZONE.title, model::back) { modifier ->
        Column(modifier.imePadding()) {
            Notes(state, Modifier.padding(horizontal = 16.dp))
            val zones = state.timeZones ?: return@Column
            Hint("Times you give in chats, goals and jobs are read in this zone. Changing it does not move saved schedules.")
            Field(filter, { filter = it }, Modifier.padding(horizontal = 16.dp, vertical = 4.dp), placeholder = "Search time zones")
            LazyColumn(contentPadding = PaddingValues(bottom = 32.dp)) {
                if (filter.isBlank()) {
                    item { Zone("Automatic", zones.detected, zones.choice.isEmpty()) { model.chooseTimeZone("") } }
                }
                items(matches) { zone -> Zone(zone, null, zones.choice == zone) { model.chooseTimeZone(zone) } }
            }
        }
    }
}

@Composable
private fun Zone(title: String, about: String?, chosen: Boolean, onPick: () -> Unit) =
    SettingRow(title, about, trailing = if (chosen) ({ Icon(Icons.Filled.Check, "Chosen") }) else null, onClick = onPick)

@Composable
fun StatusPage(state: SettingsState, model: SettingsModel) {
    val status = state.status ?: return
    SettingRow("jammy-core", "Control plane: ${status.core.ifEmpty { "unknown" }}")
    SettingRow("jammy-workspace", "Sandbox: ${status.workspace?.status?.ifEmpty { null } ?: status.workspaceError ?: "unavailable"}")
    SettingRow("jammy-search", "Web search: ${status.search.ifEmpty { "unknown" }}")
    SettingRow("jammy-browser", "Headless browser: ${status.browser.ifEmpty { "unknown" }}")
}
