package dev.aaronburt.jammy.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.Actions
import dev.aaronburt.jammy.AppState
import dev.aaronburt.jammy.net.Goal
import dev.aaronburt.jammy.net.Job
import dev.aaronburt.jammy.net.JobInput
import java.time.ZoneId

/** Saved goals, then the scheduled jobs. */
@Composable
fun Goals(state: AppState, actions: Actions, onEdit: (Job) -> Unit, modifier: Modifier) {
    var deleting by remember { mutableStateOf<Job?>(null) }
    LazyColumn(modifier, contentPadding = PaddingValues(bottom = 88.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        items(state.goals.sortedBy { listOf("active", "paused", "done").indexOf(it.status) }, key = { "goal-${it.id}" }) { goal ->
            GoalCard(goal, actions)
        }
        if (state.goals.isEmpty()) item { Empty("No goals yet. In a chat, ask Jammy to keep working towards something.") }
        item(key = "jobs") {
            Text("Scheduled jobs", Modifier.padding(start = 16.dp, top = 12.dp), style = MaterialTheme.typography.titleSmall)
        }
        items(state.jobs, key = { "job-${it.id}" }) { job -> JobRow(job, actions, onEdit) { deleting = job } }
        if (state.jobs.isEmpty()) item { Empty("No scheduled jobs. You can also ask for one in a chat.") }
    }
    deleting?.let { job ->
        ConfirmDialog("Delete job?", "\"${job.name}\" will not run again.", "Delete", { actions.deleteJob(job.id) }) { deleting = null }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun GoalCard(goal: Goal, actions: Actions) {
    Panel(Modifier.fillMaxWidth().padding(horizontal = 16.dp)) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(goal.title, style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
            val muted = MaterialTheme.colorScheme.onSurfaceVariant
            Text(
                goalHeadline(goal),
                style = MaterialTheme.typography.labelLarge,
                color = if (goal.question.isEmpty()) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.primary,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )
            GoalDates(goal)
            // The middle of the card scrolls, so long text never makes it taller.
            Column(Modifier.heightIn(max = 280.dp).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (goal.answer.isNotEmpty()) {
                    Text(if (goal.status == "done") "Answer" else "Answer so far", style = MaterialTheme.typography.labelMedium, color = muted)
                    Text(goal.answer, style = MaterialTheme.typography.titleSmall)
                    if (goal.answerDetail.isNotEmpty()) Text(goal.answerDetail, style = MaterialTheme.typography.bodyMedium)
                } else if (goal.objective.isNotEmpty()) {
                    Text(goal.objective, style = MaterialTheme.typography.bodyMedium, color = muted, maxLines = 3, overflow = TextOverflow.Ellipsis)
                }
                Progress(goal)
                for (step in goal.plan) {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Box(Modifier.size(18.dp), Alignment.Center) {
                            when {
                                step.done -> Icon(JammyIcons.Done, "Done", Modifier.size(16.dp), tint = jammy.ok)
                                step.waitingOn == "user" -> Icon(JammyIcons.Person, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.primary)
                                step.waitingOn == "date" -> Icon(JammyIcons.Clock, null, Modifier.size(16.dp), tint = muted)
                                else -> Text("○", color = muted)
                            }
                        }
                        Column {
                            Text(step.text, style = MaterialTheme.typography.bodyMedium, color = if (step.done) muted else MaterialTheme.colorScheme.onSurface, maxLines = 2, overflow = TextOverflow.Ellipsis)
                            val why = when {
                                step.done -> step.proof
                                step.blocked.isEmpty() -> ""
                                step.waitingOn == "user" -> "Waiting for you: ${step.blocked}"
                                step.waitingOn == "date" -> "Waiting for a date: ${step.blocked}"
                                else -> "Waiting: ${step.blocked}"
                            }
                            if (why.isNotEmpty()) {
                                val urgent = !step.done && step.waitingOn == "user"
                                Text(why, style = MaterialTheme.typography.bodySmall, color = if (urgent) MaterialTheme.colorScheme.primary else muted, maxLines = 4, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                }
            }
            val card = goal.card
            if (card != null) {
                ReplyCard(card, { answer, change -> actions.answerCard(goal.sessionId, answer, change) }, onGoal = true)
            } else if (goal.question.isNotEmpty()) {
                Text("Jammy needs your answer", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.primary)
                Text(goal.question, maxLines = 4, overflow = TextOverflow.Ellipsis)
            }
            Checkins(goal.notes)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (goal.sessionId.isNotEmpty()) {
                    if (goal.question.isNotEmpty() && goal.card == null) Button(onClick = { actions.openChat(goal.sessionId) }) { Text("Reply") }
                    else TextButton(onClick = { actions.openChat(goal.sessionId) }) { Text("Open chat") }
                }
                if (goal.status == "active") TextButton(onClick = { actions.checkGoal(goal.id) }) { Text("Check now") }
            }
        }
    }
}

@Composable
private fun JobRow(job: Job, actions: Actions, onEdit: (Job) -> Unit, onDelete: () -> Unit) {
    var menu by remember { mutableStateOf(false) }
    ListItem(
        headlineContent = { Text(job.name) },
        supportingContent = {
            Column {
                Text(describeSchedule(job.schedule, job.once))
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
                    IconButton(onClick = { menu = true }) { Icon(Icons.Filled.MoreVert, "More for ${job.name}") }
                    DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                        if (job.lastSessionId.isNotEmpty()) {
                            DropdownMenuItem(text = { Text("Open last run") }, onClick = {
                                menu = false
                                actions.openChat(job.lastSessionId)
                            })
                        }
                        DropdownMenuItem(text = { Text("Edit") }, onClick = {
                            menu = false
                            onEdit(job)
                        })
                        DropdownMenuItem(text = { Text("Delete") }, onClick = {
                            menu = false
                            onDelete()
                        })
                    }
                }
            }
        },
        colors = transparentItem,
    )
}

private fun Job.input() = JobInput(name, schedule, prompt, provider, model, maxSteps, enabled)

@Composable
fun JobDialog(job: Job?, actions: Actions, onDismiss: () -> Unit) {
    var name by remember { mutableStateOf(job?.name.orEmpty()) }
    var schedule by remember { mutableStateOf(job?.schedule ?: "0 9 * * *") }
    var prompt by remember { mutableStateOf(job?.prompt.orEmpty()) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(if (job == null) "New job" else "Edit job") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(name, { name = it }, label = { Text("Name") }, singleLine = true)
                OutlinedTextField(
                    schedule, { schedule = it },
                    label = { Text("Schedule (cron)") },
                    // The server reads a schedule with no zone in the user's own.
                    supportingText = {
                        val zone = ZoneId.systemDefault().id
                        Text(describeSchedule(if (schedule.startsWith("CRON_TZ=") || schedule.startsWith("TZ=")) schedule else "CRON_TZ=$zone $schedule"))
                    },
                    singleLine = true,
                )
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
