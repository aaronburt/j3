package dev.aaronburt.jammy.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.Actions
import dev.aaronburt.jammy.AppState
import dev.aaronburt.jammy.net.ActivityEntry

/** Folds network requests with the same outcome that sit together, so they do not bury the actions. */
fun foldNetwork(entries: List<ActivityEntry>): List<List<ActivityEntry>> {
    val rows = mutableListOf<List<ActivityEntry>>()
    for (entry in entries) {
        val last = rows.lastOrNull()
        if (entry.type == "network" && last?.first()?.type == "network" && last.first().status == entry.status) {
            rows[rows.lastIndex] = last + entry
        } else {
            rows += listOf(entry)
        }
    }
    return rows
}

private fun title(row: List<ActivityEntry>): String {
    val entry = row.first()
    return when (entry.type) {
        "run" -> "Started a scheduled run"
        "network" -> {
            val what = if (row.size > 1) "${row.size} network requests" else "Network request"
            if (entry.status == "blocked") "$what blocked" else what
        }
        else -> toolWords(entry.tool).done
    }
}

private fun note(status: String): String? = when (status) {
    "failed" -> "Didn't work"
    "denied" -> "Not allowed"
    "cancelled" -> "Cancelled"
    "pending" -> "No result yet"
    else -> null
}

/** What Jammy did, newest first. */
@Composable
fun ActivityFeed(state: AppState, actions: Actions, modifier: Modifier) {
    LazyColumn(modifier, contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        items(foldNetwork(state.activity), key = { it.first().id }) { row ->
            val entry = row.first()
            val open = entry.sessionId.isNotEmpty() && !entry.chatDeleted && entry.type != "network"
            Panel(Modifier.fillMaxWidth(), onClick = if (open) ({ actions.openChat(entry.sessionId) }) else null) {
                Row(Modifier.padding(14.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    val icon = when {
                        entry.type == "network" -> JammyIcons.Activity
                        entry.tool == "shell_exec" || entry.tool == "ssh_exec" -> JammyIcons.Terminal
                        entry.status == "failed" || entry.status == "denied" -> JammyIcons.Failed
                        else -> JammyIcons.Done
                    }
                    Icon(icon, contentDescription = null, Modifier.size(20.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(title(row), style = MaterialTheme.typography.titleSmall)
                        note(entry.status)?.let { Text(it, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.error) }
                        if (entry.summary.isNotEmpty() && row.size == 1) {
                            Text(entry.summary, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace, maxLines = 2, overflow = TextOverflow.Ellipsis)
                        }
                        val where = if (entry.chatDeleted) "${entry.session} (deleted)" else entry.session
                        Text(
                            listOf(localTime(entry.createdAt), where).filter { it.isNotEmpty() }.joinToString("  "),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
        if (state.activity.isEmpty()) item { Empty("Nothing has happened yet.") }
        if (state.activityNext.isNotEmpty()) item(key = "older") { TextButton(onClick = actions::olderActivity) { Text("Show older") } }
    }
}
