package dev.aaronburt.jammy.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.windowInsetsTopHeight
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Add
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExtendedFloatingActionButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Snackbar
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.Actions
import dev.aaronburt.jammy.AppState
import dev.aaronburt.jammy.Tab
import dev.aaronburt.jammy.net.Job
import dev.aaronburt.jammy.net.Session
import dev.aaronburt.jammy.settings.SectionTitle
import dev.aaronburt.jammy.settings.SettingsList
import dev.aaronburt.jammy.settings.SettingsScreen
import androidx.lifecycle.compose.collectAsStateWithLifecycle

private val tabs = listOf(
    Triple(Tab.HOME, "Home", JammyIcons.Home),
    Triple(Tab.CHATS, "Chats", JammyIcons.Chat),
    Triple(Tab.GOALS, "Goals", JammyIcons.Goal),
    Triple(Tab.ACTIVITY, "Activity", JammyIcons.Activity),
)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HomeScreen(state: AppState, actions: Actions) {
    val settings = actions.settings
    if (settings != null) {
        val page by settings.state.collectAsStateWithLifecycle()
        if (state.tab == Tab.MORE && page.page != null) {
            SettingsScreen(page, settings, actions.updates)
            return
        }
    }
    var editing by remember { mutableStateOf<Job?>(null) }
    var creating by remember { mutableStateOf(false) }
    if (state.tab != Tab.HOME) BackHandler { actions.selectTab(Tab.HOME) }
    Scaffold(
        modifier = Modifier.imePadding(),
        topBar = {
            Column {
                if (state.tab == Tab.HOME) {
                    // Home draws its own header, which starts under the status bar.
                    Spacer(Modifier.fillMaxWidth().background(jammy.header).windowInsetsTopHeight(WindowInsets.statusBars))
                } else {
                    TopAppBar(
                        navigationIcon = {
                            if (state.tab == Tab.MORE) {
                                IconButton(onClick = { actions.selectTab(Tab.HOME) }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back") }
                            }
                        },
                        title = {
                            Text(
                                if (state.tab == Tab.MORE) "Settings" else tabs.first { it.first == state.tab }.second,
                                style = MaterialTheme.typography.headlineSmall,
                            )
                        },
                    )
                }
                StatusBanner(state)
            }
        },
        bottomBar = {
            NavigationBar(containerColor = jammy.card) {
                for ((tab, label, icon) in tabs) {
                    NavigationBarItem(
                        selected = state.tab == tab,
                        onClick = { actions.selectTab(tab) },
                        label = { Text(label) },
                        icon = {
                            BadgedBox(badge = {
                                if (tab == Tab.HOME && state.approvals.isNotEmpty()) Badge { Text("${state.approvals.size}") }
                            }) { Icon(icon, contentDescription = null) }
                        },
                    )
                }
            }
        },
        floatingActionButton = {
            when (state.tab) {
                Tab.CHATS -> ExtendedFloatingActionButton(
                    onClick = actions::newChat,
                    icon = { Icon(Icons.Filled.Add, contentDescription = "New chat") },
                    text = { Text("New chat") },
                )
                Tab.GOALS -> ExtendedFloatingActionButton(
                    onClick = { creating = true },
                    icon = { Icon(Icons.Filled.Add, contentDescription = "New job") },
                    text = { Text("New job") },
                )
                else -> {}
            }
        },
        snackbarHost = { Notice(state, actions) },
    ) { padding ->
        val inner = Modifier.fillMaxSize().padding(padding)
        when (state.tab) {
            Tab.HOME -> Dashboard(state, actions, inner)
            Tab.CHATS -> ChatList(state, actions, inner)
            Tab.GOALS -> Goals(state, actions, { editing = it }, inner)
            Tab.ACTIVITY -> ActivityFeed(state, actions, inner)
            Tab.MORE -> More(state, actions, inner)
        }
    }
    if (creating || editing != null) {
        JobDialog(editing, actions) {
            creating = false
            editing = null
        }
    }
}

@Composable
fun StatusBanner(state: AppState) {
    val text = when {
        !state.connected -> "Connecting…"
        state.outdatedServer -> "Update your Jammy server. This app needs a newer version to work properly."
        else -> return
    }
    Text(
        text,
        style = MaterialTheme.typography.labelMedium,
        color = MaterialTheme.colorScheme.onSecondaryContainer,
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
    )
}

@Composable
fun Notice(state: AppState, actions: Actions) {
    val notice = state.notice ?: return
    Snackbar(
        modifier = Modifier.padding(12.dp),
        action = { TextButton(onClick = actions::dismissNotice) { Text("OK") } },
    ) { Text(notice) }
}

val transparentItem
    @Composable get() = ListItemDefaults.colors(containerColor = Color.Transparent)

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun ChatList(state: AppState, actions: Actions, modifier: Modifier) {
    var selected by remember { mutableStateOf<Session?>(null) }
    var renaming by remember { mutableStateOf<Session?>(null) }
    var deleting by remember { mutableStateOf<Session?>(null) }
    Column(modifier) {
        OutlinedTextField(
            state.query, actions::search,
            placeholder = { Text("Search messages") },
            singleLine = true,
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
        )
        LazyColumn(contentPadding = PaddingValues(bottom = 88.dp)) {
            if (state.query.isNotBlank()) {
                val titles = state.sessions.associate { it.id to it.title }
                items(state.hits) { hit ->
                    ListItem(
                        headlineContent = { Text(titles[hit.sessionId] ?: "Chat", maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        supportingContent = { Text(hit.snippet.replace("<b>", "").replace("</b>", ""), maxLines = 2, overflow = TextOverflow.Ellipsis) },
                        colors = transparentItem,
                        modifier = Modifier.clickable { actions.openChat(hit.sessionId) },
                    )
                }
                if (state.hits.isEmpty()) item { Empty("No matches.") }
            } else {
                val chats = state.sessions.filterNot { it.goal }
                items(chats, key = { it.id }) { session ->
                    Box {
                        ListItem(
                            headlineContent = { Text(session.title, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            supportingContent = {
                                val kind = if (session.parentId.isNullOrEmpty()) "" else "Subagent · "
                                Text(kind + localTime(session.updatedAt))
                            },
                            colors = transparentItem,
                            modifier = Modifier
                                .padding(start = if (session.parentId.isNullOrEmpty()) 0.dp else 20.dp)
                                .combinedClickable(onClick = { actions.openChat(session.id) }, onLongClick = { selected = session }),
                        )
                        DropdownMenu(expanded = selected?.id == session.id, onDismissRequest = { selected = null }) {
                            DropdownMenuItem(text = { Text("Rename") }, onClick = {
                                renaming = session
                                selected = null
                            })
                            DropdownMenuItem(text = { Text("Delete") }, onClick = {
                                deleting = session
                                selected = null
                            })
                        }
                    }
                }
                if (chats.isEmpty()) item { Empty("No chats yet.") }
            }
        }
    }
    renaming?.let { session ->
        var title by remember(session.id) { mutableStateOf(session.title) }
        AlertDialog(
            onDismissRequest = { renaming = null },
            title = { Text("Rename chat") },
            text = { OutlinedTextField(title, { title = it.take(200) }, singleLine = true) },
            confirmButton = {
                TextButton(enabled = title.isNotBlank(), onClick = {
                    actions.renameChat(session.id, title)
                    renaming = null
                }) { Text("Save") }
            },
            dismissButton = { TextButton(onClick = { renaming = null }) { Text("Cancel") } },
        )
    }
    deleting?.let { session ->
        ConfirmDialog("Delete chat?", "\"${session.title}\" and its messages will be removed.", "Delete", { actions.deleteChat(session.id) }) { deleting = null }
    }
}

@Composable
fun Empty(text: String) {
    Text(text, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(24.dp))
}

@Composable
private fun More(state: AppState, actions: Actions, modifier: Modifier) {
    var leaving by remember { mutableStateOf(false) }
    Column(modifier.verticalScroll(rememberScrollState())) {
        actions.settings?.let { SettingsList(it, actions.updates) }
        SectionTitle("More")
        ListItem(
            headlineContent = { Text("Open the web app") },
            supportingContent = { Text("The terminal, and pinning apps, open in your browser.") },
            colors = transparentItem,
            modifier = Modifier.clickable(onClick = actions::openWeb),
        )
        LockSetting()
        ListItem(
            headlineContent = { Text("Sign out") },
            supportingContent = { Text(state.address) },
            colors = transparentItem,
            modifier = Modifier.clickable { leaving = true },
        )
    }
    if (leaving) {
        ConfirmDialog("Sign out?", "You will need your password to sign in again.", "Sign out", actions::signOut) { leaving = false }
    }
}
