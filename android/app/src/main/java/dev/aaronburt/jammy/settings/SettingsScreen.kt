package dev.aaronburt.jammy.settings

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.update.UpdateModel
import dev.aaronburt.jammy.update.UpdatesPage

/** The list of settings pages. */
@Composable
fun SettingsList(model: SettingsModel, updates: UpdateModel? = null) {
    SectionTitle("Account")
    PageRow(model, Page.ACCOUNT, "Password, codes, API keys and devices")
    SectionTitle("Models")
    PageRow(model, Page.MODELS, "Providers, keys and the default model")
    PageRow(model, Page.MEDIA, "Vision, documents and audio")
    SectionTitle("Agent")
    PageRow(model, Page.CHAT, "Tool calls, /goal limits and compaction")
    PageRow(model, Page.APPROVALS, "What Jammy may do without asking")
    PageRow(model, Page.BRAIN, "What Jammy remembers and knows how to do")
    SectionTitle("Connections")
    PageRow(model, Page.NETWORK, "Allowed domains and the audit feed")
    PageRow(model, Page.MCP, "Extra tools")
    PageRow(model, Page.SSH, "Approval for each host")
    PageRow(model, Page.SECRETS, "Keys the model uses but never sees")
    PageRow(model, Page.NOTIFICATIONS, "Push messages through ntfy")
    SectionTitle("This app and server")
    PageRow(model, Page.APPEARANCE, "Flavour and dark mode")
    PageRow(model, Page.TIME_ZONE, "How times are read")
    PageRow(model, Page.STATUS, "Whether each container is up")
    if (updates != null && updates.enabled) PageRow(model, Page.UPDATES, "New versions of this app")
}

@Composable
private fun PageRow(model: SettingsModel, page: Page, about: String) =
    SettingRow(page.title, about) { model.open(page) }

/** The open settings page, full screen. */
@Composable
fun SettingsScreen(state: SettingsState, model: SettingsModel, updates: UpdateModel? = null) {
    val page = state.page ?: return
    key(page) {
        when (page) {
            Page.SOUL -> SoulPage(state, model)
            Page.HEARTBEAT -> HeartbeatPage(state, model)
            Page.MEMORY -> MemoryPage(state, model)
            Page.SKILL -> SkillPage(state, model)
            Page.TIME_ZONE -> TimeZonePage(state, model)
            else -> ScrollPage(state, model, page.title) {
                when (page) {
                    Page.MODELS -> ModelsPage(state, model)
                    Page.MEDIA -> MediaPage(state, model)
                    Page.CHAT -> ChatSettingsPage(state, model)
                    Page.APPROVALS -> ApprovalsPage(state, model)
                    Page.BRAIN -> BrainPage(state, model)
                    Page.NETWORK -> NetworkPage(state, model)
                    Page.MCP -> McpPage(state, model)
                    Page.SSH -> SshPage(state, model)
                    Page.SECRETS -> SecretsPage(state, model)
                    Page.NOTIFICATIONS -> NotificationsPage(state, model)
                    Page.ACCOUNT -> AccountPage(state, model)
                    Page.APPEARANCE -> AppearancePage(state, model)
                    Page.STATUS -> StatusPage(state, model)
                    Page.UPDATES -> updates?.let { UpdatesPage(it) }
                    else -> {}
                }
            }
        }
    }
}

/** A page's title bar and progress line around [content]. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PageFrame(
    state: SettingsState,
    title: String,
    onBack: () -> Unit,
    actions: @Composable () -> Unit = {},
    content: @Composable (Modifier) -> Unit,
) {
    BackHandler(onBack = onBack)
    Scaffold(
        topBar = {
            Column {
                TopAppBar(
                    title = { Text(title) },
                    navigationIcon = {
                        IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back") }
                    },
                    actions = { actions() },
                )
                if (state.loading || state.saving) LinearProgressIndicator(Modifier.fillMaxWidth())
            }
        },
    ) { padding -> content(Modifier.fillMaxSize().padding(padding)) }
}

@Composable
private fun ScrollPage(state: SettingsState, model: SettingsModel, title: String, content: @Composable ColumnScope.() -> Unit) {
    PageFrame(state, title, model::back) { modifier ->
        Column(modifier.imePadding().verticalScroll(rememberScrollState()).padding(bottom = 32.dp)) {
            Notes(state, Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
            content()
        }
    }
}
