package dev.aaronburt.jammy.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.net.Goal
import java.time.Instant
import java.time.LocalDate
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.time.temporal.ChronoUnit
import java.util.Locale
import kotlin.math.roundToInt

/** A date on a goal, with the line under it. */
data class GoalDate(val value: String, val note: String, val late: Boolean = false)

private fun moment(iso: String?, now: ZonedDateTime): ZonedDateTime? = iso?.let { runCatching { Instant.parse(it).atZone(now.zone) }.getOrNull() }

private fun dayMonth(day: LocalDate): String = DateTimeFormatter.ofPattern("d MMMM", Locale.getDefault()).format(day)

private fun span(days: Long): String {
    val (count, unit) = when {
        days < 21 -> days.toInt() to "day"
        days < 70 -> (days / 7.0).roundToInt() to "week"
        days < 700 -> (days / 30.44).roundToInt() to "month"
        else -> (days / 365.25).roundToInt() to "year"
    }
    return "$count $unit${if (count == 1) "" else "s"}"
}

/** Where a goal stands and, while it waits, what for. */
fun goalHeadline(goal: Goal, now: ZonedDateTime = ZonedDateTime.now()): String {
    if (goal.lastCheckStatus == "running") return "Checking in now"
    if (goal.question.isNotEmpty()) return "Needs your answer"
    if (goal.status == "paused") return "Paused"
    if (goal.status == "done") return "Done"
    val held = goal.plan.filter { !it.done && it.blocked.isNotEmpty() }
    val why = (held.firstOrNull { it.waitingOn == "date" } ?: held.firstOrNull())?.blocked.orEmpty()
    val resume = moment(goal.resumeAt, now)
    return when {
        resume == null -> if (why.isEmpty()) "In progress" else "Waiting: $why"
        !resume.isAfter(now) -> "Carries on shortly"
        else -> {
            val until = if (resume.toLocalDate() == now.toLocalDate()) clock(resume) else dayMonth(resume.toLocalDate())
            "Waiting until $until" + if (why.isEmpty()) "" else ": $why"
        }
    }
}

private fun clock(at: ZonedDateTime): String = DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT).format(at)

/** When the goal is to be reached by, and how long that leaves. Null when the server does not say. */
fun goalDeadline(goal: Goal, now: ZonedDateTime = ZonedDateTime.now()): GoalDate? {
    val deadline = goal.deadline ?: return null
    if (deadline == "none") return GoalDate("None", "No end date")
    val day = runCatching { LocalDate.parse(deadline) }.getOrNull()
        ?: return GoalDate("Not set yet", if (goal.status == "active") "Jammy asks you" else "")
    val value = DateTimeFormatter.ofPattern("d MMMM yyyy", Locale.getDefault()).format(day)
    if (goal.status == "done") return GoalDate(value, goal.deadlineWhy)
    val days = ChronoUnit.DAYS.between(now.toLocalDate(), day)
    val left = when {
        days < 0 -> "${span(-days)} over"
        days == 0L -> "Today"
        days == 1L -> "Tomorrow"
        else -> "${span(days)} left"
    }
    return GoalDate(value, if (goal.deadlineWhy.isEmpty()) left else "$left · ${goal.deadlineWhy}", late = days < 0)
}

/** When Jammy next looks at the goal, and how often after that. */
fun goalNextCheck(goal: Goal, now: ZonedDateTime = ZonedDateTime.now()): GoalDate {
    val often = describeSchedule(goal.schedule, zone = now.zone.id)
    if (goal.status == "done") return GoalDate("None", "")
    if (goal.status == "paused") return GoalDate("None while paused", "")
    if (goal.lastCheckStatus == "running") return GoalDate("Checking now", often)
    if (goal.question.isNotEmpty()) return GoalDate("When you answer", often)
    val next = listOfNotNull(moment(goal.resumeAt, now), moment(goal.nextCheckAt, now)).minOrNull() ?: return GoalDate("When you ask", often)
    if (!next.isAfter(now)) return GoalDate("In a few minutes", often)
    val value = when (ChronoUnit.DAYS.between(now.toLocalDate(), next.toLocalDate())) {
        0L -> "Today, ${clock(next)}"
        1L -> "Tomorrow, ${clock(next)}"
        else -> "${dayMonth(next.toLocalDate())}, ${clock(next)}"
    }
    return GoalDate(value, often)
}

/** A goal's deadline beside its next check. */
@Composable
fun GoalDates(goal: Goal) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(16.dp)) {
        goalDeadline(goal)?.let { DateCell("Deadline", it, Modifier.weight(1f)) }
        DateCell("Next check", goalNextCheck(goal), Modifier.weight(1f))
    }
}

@Composable
private fun DateCell(label: String, date: GoalDate, modifier: Modifier) {
    val colors = MaterialTheme.colorScheme
    Column(modifier) {
        Text(label, style = MaterialTheme.typography.labelMedium, color = colors.onSurfaceVariant)
        Text(date.value, style = MaterialTheme.typography.titleSmall)
        if (date.note.isNotEmpty()) Text(date.note, style = MaterialTheme.typography.bodySmall, color = if (date.late) colors.error else colors.onSurfaceVariant)
    }
}
