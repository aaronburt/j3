package dev.aaronburt.jammy.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.net.GoalNote

/** One check-in, made from the entries it wrote. */
data class Checkin(
    val key: String,
    val at: String,
    val headline: String,
    val summary: String,
    val steps: List<String>,
    /** Its other entries, shown when it has no summary. */
    val earlier: List<String>,
) {
    val opens get() = summary.isNotEmpty() || steps.isNotEmpty() || earlier.isNotEmpty()
}

/** A goal's log, one item to a check-in, newest first. Entries written outside a check-in stand alone. */
fun checkins(notes: List<GoalNote>): List<Checkin> =
    notes.groupBy { it.checkinAt ?: "note-${it.id}" }.map { (key, entries) ->
        val last = entries.lastOrNull { it.summary.isNotEmpty() } ?: entries.last()
        Checkin(key, last.createdAt, last.note, last.summary, entries.flatMap { it.steps }.distinct(), (entries - last).map { it.note })
    }.asReversed()

/** The latest check-in, with the earlier ones behind a button. The list scrolls, so it never makes a card much taller. */
@Composable
fun Checkins(notes: List<GoalNote>) {
    val all = checkins(notes)
    if (all.isEmpty()) return
    var showAll by rememberSaveable { mutableStateOf(false) }
    Text(if (showAll) "Check-ins" else "Last check-in", style = MaterialTheme.typography.titleSmall)
    Column(Modifier.heightIn(max = 320.dp).verticalScroll(rememberScrollState())) {
        for (checkin in if (showAll) all else all.take(1)) key(checkin.key) { CheckinRow(checkin) }
    }
    if (all.size > 1) {
        TextButton(onClick = { showAll = !showAll }) { Text(if (showAll) "Show only the last" else "Earlier check-ins (${all.size - 1})") }
    }
}

@Composable
private fun CheckinRow(checkin: Checkin) {
    var open by rememberSaveable { mutableStateOf(false) }
    val muted = MaterialTheme.colorScheme.onSurfaceVariant
    val toggle = if (!checkin.opens) Modifier else Modifier
        .clickable(role = Role.Button, onClickLabel = if (open) "Hide summary" else "Show summary") { open = !open }
        .semantics { stateDescription = if (open) "Expanded" else "Collapsed" }
    Column(Modifier.fillMaxWidth()) {
        Row(toggle.fillMaxWidth().heightIn(min = 48.dp).padding(vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (checkin.opens) Icon(JammyIcons.Open, null, Modifier.padding(top = 2.dp).size(16.dp).rotate(if (open) 90f else 0f), tint = muted)
            Column(Modifier.weight(1f)) {
                Text(localTime(checkin.at), style = MaterialTheme.typography.labelMedium, color = muted)
                Text(checkin.headline, style = MaterialTheme.typography.bodyMedium, maxLines = if (open) Int.MAX_VALUE else 3, overflow = TextOverflow.Ellipsis)
            }
        }
        if (open) {
            Column(Modifier.padding(start = 24.dp, bottom = 8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                if (checkin.summary.isNotEmpty()) MarkdownText(checkin.summary, MaterialTheme.typography.bodyMedium)
                else for (note in checkin.earlier) Text(note, style = MaterialTheme.typography.bodyMedium)
                for (step in checkin.steps) {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Icon(JammyIcons.Done, "Finished", Modifier.padding(top = 2.dp).size(14.dp), tint = jammy.ok)
                        Text(step, style = MaterialTheme.typography.bodySmall, color = muted)
                    }
                }
            }
        }
    }
}
