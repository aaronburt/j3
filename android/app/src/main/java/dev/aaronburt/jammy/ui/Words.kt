package dev.aaronburt.jammy.ui

import dev.aaronburt.jammy.chat.Transcript
import dev.aaronburt.jammy.net.ApiJson
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import java.time.DayOfWeek
import java.time.LocalTime
import java.time.Month
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.time.format.TextStyle
import java.util.Locale

/** Plain English for what the agent does. The past-tense names match ui/src/activity.ts. */
data class ToolWords(val done: String, val doing: String, val ask: String)

private val tools = mapOf(
    "shell_exec" to ToolWords("Ran a command", "Running a command", "Run a command"),
    "apt_install" to ToolWords("Installed packages", "Installing packages", "Install packages"),
    "ssh_exec" to ToolWords("Ran a command over SSH", "Running a command over SSH", "Run a command over SSH"),
    "file_read" to ToolWords("Read a file", "Reading a file", "Read a file"),
    "file_write" to ToolWords("Wrote a file", "Writing a file", "Write a file"),
    "file_patch" to ToolWords("Edited a file", "Editing a file", "Edit a file"),
    "file_search" to ToolWords("Searched files", "Searching files", "Search files"),
    "web_search" to ToolWords("Searched the web", "Searching the web", "Search the web"),
    "web_fetch" to ToolWords("Read a web page", "Reading a web page", "Read a web page"),
    "web_screenshot" to ToolWords("Took a screenshot", "Taking a screenshot", "Take a screenshot"),
    "browser_open" to ToolWords("Opened a web page", "Opening a web page", "Open a web page"),
    "browser_read" to ToolWords("Looked at the browser page", "Looking at the browser page", "Look at the browser page"),
    "browser_click" to ToolWords("Clicked on a web page", "Clicking on a web page", "Click on a web page"),
    "browser_fill" to ToolWords("Filled in a web form", "Filling in a web form", "Fill in a web form"),
    "http_request" to ToolWords("Called an API", "Calling an API", "Call an API"),
    "memory_read" to ToolWords("Read memory", "Reading memory", "Read memory"),
    "memory_append" to ToolWords("Added to memory", "Adding to memory", "Add to memory"),
    "memory_replace" to ToolWords("Changed memory", "Changing memory", "Change memory"),
    "memory_move" to ToolWords("Moved a memory to a topic", "Moving a memory to a topic", "Move a memory to a topic"),
    "skill_load" to ToolWords("Loaded a skill", "Loading a skill", "Load a skill"),
    "skill_save" to ToolWords("Saved a skill", "Saving a skill", "Save a skill"),
    "session_search" to ToolWords("Searched past chats", "Searching past chats", "Search past chats"),
    "subagent_run" to ToolWords("Started subagents", "Running subagents", "Start subagents"),
    "show_card" to ToolWords("Showed a card", "Making a card", "Show a card"),
    "goal_list" to ToolWords("Checked saved goals", "Checking saved goals", "Check saved goals"),
    "goal_create" to ToolWords("Saved a goal", "Saving a goal", "Save a goal"),
    "goal_update" to ToolWords("Changed a goal", "Changing a goal", "Change a goal"),
    "goal_progress" to ToolWords("Recorded goal progress", "Recording goal progress", "Record goal progress"),
    "schedule_list" to ToolWords("Checked scheduled jobs", "Checking scheduled jobs", "Check scheduled jobs"),
    "schedule_create" to ToolWords("Scheduled a job", "Scheduling a job", "Schedule a job"),
    "schedule_delete" to ToolWords("Deleted a scheduled job", "Deleting a scheduled job", "Delete a scheduled job"),
    "previous_report" to ToolWords("Read the last report", "Reading the last report", "Read the last report"),
    "app_list" to ToolWords("Listed pinned apps", "Listing pinned apps", "List pinned apps"),
    "app_read" to ToolWords("Read a pinned app", "Reading a pinned app", "Read a pinned app"),
    "app_save" to ToolWords("Updated a pinned app", "Updating a pinned app", "Update a pinned app"),
    "app_update" to ToolWords("Refreshed a pinned app", "Refreshing a pinned app", "Run an app's refresh script"),
    "attach_file" to ToolWords("Attached a file", "Attaching a file", "Attach a file"),
    "vision_analyze" to ToolWords("Looked at an image", "Looking at an image", "Look at an image"),
    "ocr_extract" to ToolWords("Read text from a file", "Reading text from a file", "Read text from a file"),
    "audio_transcribe" to ToolWords("Transcribed audio", "Transcribing audio", "Transcribe audio"),
    "audio_speak" to ToolWords("Spoke a reply", "Speaking a reply", "Speak a reply"),
)

fun toolWords(tool: String): ToolWords =
    tools[tool] ?: tool.ifEmpty { "a tool" }.let { ToolWords("Used $it", "Using $it", "Use $it") }

/** One line for a run of finished steps: "Ran a command and read a file". */
fun stepsSummary(names: List<String>): String {
    val kinds = names.groupingBy { toolWords(it).done }.eachCount().entries.toList()
    fun label(entry: Map.Entry<String, Int>) = if (entry.value > 1) "${entry.key} ${entry.value} times" else entry.key
    return when (kinds.size) {
        1 -> label(kinds[0])
        2 -> label(kinds[0]) + " and " + label(kinds[1]).replaceFirstChar { it.lowercase() }
        else -> "Did ${names.size} steps"
    }
}

/** True if the step never ran, because the person or a rule said no. */
fun stepRefused(output: String?): Boolean =
    output != null && (output.startsWith("Denied by ") || output.startsWith("Denied: "))

/** True if the server's result says the step failed or was not allowed. */
fun stepFailed(output: String?): Boolean =
    output != null && (output.startsWith("error: ") || stepRefused(output))

/**
 * What an approval would run: the command, address or path first, then every
 * other argument, so nothing being approved is left out of sight.
 */
fun approvalDetail(tool: String, preview: String): Pair<String, List<String>> {
    val args = runCatching { ApiJson.parseToJsonElement(preview) as? JsonObject }.getOrNull() ?: return preview to emptyList()
    val main = Transcript.toolSummary(tool, preview)
    val key = args.entries.firstOrNull { (_, v) -> v is JsonPrimitive && v.isString && v.content.take(200) == main }?.key
        ?: return preview to emptyList()
    val rest = args.entries.filter { it.key != key }.map { (k, v) -> "$k: ${if (v is JsonPrimitive) v.content else v.toString()}" }
    return (args.getValue(key) as JsonPrimitive).content to rest
}

/** Where an approved call takes effect, when that is worth saying. */
fun runsWhere(tool: String): String? = when (tool) {
    "shell_exec" -> "Runs in Jammy's sandbox"
    "ssh_exec" -> "Runs on your server over SSH"
    "apt_install" -> "Installs as root in Jammy's sandbox"
    else -> null
}

private val zoned = Regex("^(?:CRON_)?TZ=(\\S+)\\s+(.*)$")
private val regular = Regex("^(\\d{1,2}) (\\d{1,2}) \\* \\* (\\*|1-5|[0-6])$")
private val dated = Regex("^(\\d{1,2}) (\\d{1,2}) (\\d{1,2}) (\\d{1,2}) \\*$")

/**
 * A cron schedule as words: "Every day at 9:00". A schedule with no zone is in
 * UTC, and a zone is named when it is not the phone's. Anything more involved
 * than the web's presets is left as it was written.
 */
fun describeSchedule(schedule: String, once: Boolean = false, zone: String = ZoneId.systemDefault().id): String {
    if (schedule.isEmpty()) return "No regular check-ins"
    val match = zoned.find(schedule)
    val at = match?.groupValues?.get(1) ?: "UTC"
    val cron = match?.groupValues?.get(2) ?: schedule
    val suffix = if (at == zone) "" else " ($at)"
    fun time(hour: String, minute: String): String? = runCatching {
        DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT).format(LocalTime.of(hour.toInt(), minute.toInt()))
    }.getOrNull()
    if (once) {
        dated.find(cron)?.destructured?.let { (minute, hour, day, month) ->
            val name = runCatching { Month.of(month.toInt()).getDisplayName(TextStyle.SHORT, Locale.getDefault()) }.getOrNull()
            val clock = time(hour, minute)
            if (name != null && clock != null) return "Once, $day $name at $clock$suffix"
        }
    }
    val (minute, hour, days) = regular.find(cron)?.destructured ?: return cron + suffix
    val clock = time(hour, minute) ?: return cron + suffix
    val which = when (days) {
        "*" -> "Every day"
        "1-5" -> "Weekdays"
        // Cron counts from Sunday as 0.
        else -> DayOfWeek.of(if (days == "0") 7 else days.toInt()).getDisplayName(TextStyle.FULL, Locale.getDefault()) + "s"
    }
    return "$which at $clock$suffix"
}
