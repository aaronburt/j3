package dev.aaronburt.jammy.ui

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.DateRange
import androidx.compose.material.icons.filled.Email
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Notifications
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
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
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Snackbar
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.Actions
import dev.aaronburt.jammy.AppState
import dev.aaronburt.jammy.Tab
import dev.aaronburt.jammy.net.Approval
import dev.aaronburt.jammy.net.Job
import dev.aaronburt.jammy.net.JobInput
import dev.aaronburt.jammy.net.PinnedApp
import dev.aaronburt.jammy.net.Session

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HomeScreen(state: AppState, actions: Actions) {
    var editing by remember { mutableStateOf<Job?>(null) }
    var creating by remember { mutableStateOf(false) }
    Scaffold(
        topBar = {
            Column {
                TopAppBar(
                    title = {
                        Text(
                            when (state.tab) {
                                Tab.CHATS -> "Jammy"
                                Tab.APPROVALS -> "Approvals"
                                Tab.JOBS -> "Scheduled jobs"
                                Tab.APPS -> "Pinned apps"
                                Tab.MORE -> "More"
                            },
                        )
                    },
                )
                StatusBanner(state)
            }
        },
        bottomBar = {
            NavigationBar {
                for ((tab, label, icon) in listOf(
                    Triple(Tab.CHATS, "Chats", Icons.Filled.Email),
                    Triple(Tab.APPROVALS, "Approvals", Icons.Filled.Notifications),
                    Triple(Tab.JOBS, "Jobs", Icons.Filled.DateRange),
                    Triple(Tab.APPS, "Apps", Icons.Filled.Star),
                    Triple(Tab.MORE, "More", Icons.Filled.Menu),
                )) {
                    NavigationBarItem(
                        selected = state.tab == tab,
                        onClick = { actions.selectTab(tab) },
                        label = { Text(label) },
                        icon = {
                            BadgedBox(badge = {
                                if (tab == Tab.APPROVALS && state.approvals.isNotEmpty()) Badge { Text("${state.approvals.size}") }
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
                Tab.JOBS -> ExtendedFloatingActionButton(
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
            Tab.CHATS -> ChatList(state, actions, inner)
            Tab.APPROVALS -> ApprovalList(state.approvals, actions, inner)
            Tab.JOBS -> JobList(state.jobs, actions, { editing = it }, inner)
            Tab.APPS -> AppList(state.apps, actions, inner)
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

private val transparentItem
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
                items(state.sessions, key = { it.id }) { session ->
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
                if (state.sessions.isEmpty()) item { Empty("No chats yet.") }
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
private fun Empty(text: String) {
    Text(text, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(24.dp))
}

@Composable
private fun ApprovalList(approvals: List<Approval>, actions: Actions, modifier: Modifier) {
    LazyColumn(modifier, contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        items(approvals, key = { it.id }) { approval ->
            Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLowest)) {
                Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(approval.title, style = MaterialTheme.typography.titleMedium)
                    Text("Wants to use ${approval.tool}", color = MaterialTheme.colorScheme.onSurfaceVariant)
                    approval.reason?.takeIf { it.isNotEmpty() }?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
                    CodeBlock(approval.preview)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(onClick = { actions.answerInbox(approval.id, true) }) { Text("Approve") }
                        OutlinedButton(onClick = { actions.answerInbox(approval.id, false) }) { Text("Deny") }
                        TextButton(onClick = { actions.openChat(approval.sessionId) }) { Text("Open chat") }
                    }
                }
            }
        }
        if (approvals.isEmpty()) item { Empty("Nothing is waiting for you.") }
    }
}

@Composable
private fun JobList(jobs: List<Job>, actions: Actions, onEdit: (Job) -> Unit, modifier: Modifier) {
    var deleting by remember { mutableStateOf<Job?>(null) }
    var menu by remember { mutableStateOf<String?>(null) }
    LazyColumn(modifier, contentPadding = PaddingValues(bottom = 88.dp)) {
        items(jobs, key = { it.id }) { job ->
            ListItem(
                headlineContent = { Text(job.name) },
                supportingContent = {
                    Column {
                        Text(scheduleLabel(job.schedule) + if (job.once) " (once)" else "", fontFamily = FontFamily.Monospace)
                        val last = localTime(job.lastRunAt)
                        if (last.isNotEmpty()) Text("Last run $last · ${job.lastStatus}", maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                },
                trailingContent = {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Switch(
                            checked = job.enabled,
                            onCheckedChange = { actions.saveJob(job.id, job.input().copy(enabled = it)) },
                        )
                        IconButton(onClick = { actions.runJob(job.id) }) { Icon(Icons.Filled.PlayArrow, "Run ${job.name} now") }
                        Box {
                            IconButton(onClick = { menu = job.id }) { Icon(Icons.Filled.MoreVert, "More for ${job.name}") }
                            DropdownMenu(expanded = menu == job.id, onDismissRequest = { menu = null }) {
                                if (job.lastSessionId.isNotEmpty()) {
                                    DropdownMenuItem(text = { Text("Open last run") }, onClick = {
                                        menu = null
                                        actions.openChat(job.lastSessionId)
                                    })
                                }
                                DropdownMenuItem(text = { Text("Edit") }, onClick = {
                                    menu = null
                                    onEdit(job)
                                })
                                DropdownMenuItem(text = { Text("Delete") }, onClick = {
                                    menu = null
                                    deleting = job
                                })
                            }
                        }
                    }
                },
                colors = transparentItem,
            )
        }
        if (jobs.isEmpty()) item { Empty("No scheduled jobs. You can also ask for one in a chat.") }
    }
    deleting?.let { job ->
        ConfirmDialog("Delete job?", "\"${job.name}\" will not run again.", "Delete", { actions.deleteJob(job.id) }) { deleting = null }
    }
}

private val zonedSchedule = Regex("^(?:CRON_)?TZ=(\\S+)\\s+(.*)$")

/** "CRON_TZ=Europe/London 0 9 * * *" reads better as "0 9 * * * (Europe/London)". */
fun scheduleLabel(schedule: String): String =
    zonedSchedule.find(schedule)?.let { "${it.groupValues[2]} (${it.groupValues[1]})" } ?: schedule

private fun Job.input() = JobInput(name, schedule, prompt, provider, model, maxSteps, enabled)

@Composable
private fun JobDialog(job: Job?, actions: Actions, onDismiss: () -> Unit) {
    var name by remember { mutableStateOf(job?.name.orEmpty()) }
    var schedule by remember { mutableStateOf(job?.schedule ?: "0 9 * * *") }
    var prompt by remember { mutableStateOf(job?.prompt.orEmpty()) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(if (job == null) "New job" else "Edit job") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(name, { name = it }, label = { Text("Name") }, singleLine = true)
                OutlinedTextField(schedule, { schedule = it }, label = { Text("Schedule (cron)") }, singleLine = true)
                OutlinedTextField(prompt, { prompt = it }, label = { Text("What should Jammy do?") }, minLines = 3, maxLines = 8)
            }
        },
        confirmButton = {
            TextButton(
                enabled = name.isNotBlank() && schedule.isNotBlank() && prompt.isNotBlank(),
                onClick = {
                    val input = job?.input()?.copy(name = name, schedule = schedule, prompt = prompt)
                        ?: JobInput(name, schedule, prompt)
                    actions.saveJob(job?.id, input)
                    onDismiss()
                },
            ) { Text("Save") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}

@Composable
private fun AppList(apps: List<PinnedApp>, actions: Actions, modifier: Modifier) {
    if (apps.isEmpty()) {
        Text(
            "Nothing pinned yet. Ask Jammy to make a tracker or dashboard and pin it.",
            modifier = modifier.padding(16.dp),
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        return
    }
    LazyColumn(modifier) {
        items(apps, key = { it.id }) { app ->
            ListItem(
                headlineContent = { Text(app.name) },
                supportingContent = if (app.schedule.isEmpty()) null else {
                    { Text(if (app.paused) "Refresh paused" else "Refreshes on ${scheduleLabel(app.schedule)}") }
                },
                colors = transparentItem,
                modifier = Modifier.clickable { actions.openApp(app.id) },
            )
        }
    }
}

@Composable
private fun More(state: AppState, actions: Actions, modifier: Modifier) {
    var leaving by remember { mutableStateOf(false) }
    Column(modifier) {
        ListItem(
            headlineContent = { Text("Settings and everything else") },
            supportingContent = { Text("Models, memory, network, secrets and the terminal open in your browser.") },
            colors = transparentItem,
            modifier = Modifier.clickable(onClick = actions::openWeb),
        )
        ListItem(
            headlineContent = { Text("Sign out") },
            supportingContent = { Text(state.address) },
            colors = transparentItem,
            modifier = Modifier.clickable { leaving = true },
        )
    }
    if (leaving) {
        ConfirmDialog("Sign out?", "You will need the access token to sign in again.", "Sign out", actions::signOut) { leaving = false }
    }
}
