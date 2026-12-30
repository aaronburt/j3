package dev.aaronburt.jammy.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.ui.ConfirmDialog
import kotlinx.serialization.json.put

@Composable
fun ChatSettingsPage(state: SettingsState, model: SettingsModel) {
    SectionTitle("On this phone")
    ChoiceRow(
        "Tool calls in chats",
        state.display.tools.name,
        ToolCalls.entries.map { it.name to it.label },
        note = "Approval requests always show.",
    ) { model.setDisplay(state.display.copy(tools = ToolCalls.valueOf(it))) }

    val settings = state.settings ?: return
    SectionTitle("On the server")
    TextRow(
        "Compaction limit (tokens)",
        if (settings.compactLimit > 0) settings.compactLimit.toString() else "",
        shown = if (settings.compactLimit > 0) settings.compactLimit.toString() else "Auto: 75% of the model's context",
        hint = "Leave empty for automatic, or give 1,024 to 10,000,000.",
        keyboard = KeyboardType.Number,
        valid = { it.isEmpty() || it.toIntOrNull() in 1024..10_000_000 },
    ) { model.change { put("compact_limit", it.toIntOrNull() ?: 0) } }
    Limit(model, "/goal: initial step cap", "goal_steps", settings.goalSteps, 1000)
    Limit(model, "/goal: steps added per extension", "goal_extend_steps", settings.goalExtendSteps, 200)
    Limit(model, "/goal: maximum extensions", "goal_max_extensions", settings.goalMaxExtensions, 100)
    ChoiceRow(
        "Goal reasoning",
        settings.goalReasoning,
        listOf(
            "highest" to "Highest the model offers",
            "auto" to "Same as reasoning effort",
            "low" to "Low",
            "medium" to "Medium",
            "high" to "High",
        ),
        note = "How hard Jammy thinks when it works on your saved goals.",
    ) { model.change { put("goal_reasoning", it) } }
    TextRow(
        "Goal heartbeat (minutes)",
        settings.heartbeatMinutes.toString(),
        shown = if (settings.heartbeatMinutes > 0) "Every ${settings.heartbeatMinutes} minutes" else "Off",
        hint = "How often to look for goals that can go on before their next check-in. The model runs only when one can. 1 to 1440, or 0 to turn it off.",
        keyboard = KeyboardType.Number,
        valid = { it.toIntOrNull() in 0..1440 },
    ) { model.change { put("heartbeat_minutes", it.toInt()) } }
    SwitchRow(
        "AI welcome titles",
        "Personalises the empty chat title on the web from memory, once a day.",
        settings.customIntroductions,
        enabled = !state.saving,
    ) { model.change { put("custom_introductions", it) } }
}

@Composable
private fun Limit(model: SettingsModel, title: String, field: String, value: Int, max: Int) = TextRow(
    title,
    value.toString(),
    hint = "1 to $max.",
    keyboard = KeyboardType.Number,
    valid = { it.toIntOrNull() in 1..max },
) { model.change { put(field, it.toInt()) } }

/** The tools the web UI lists, with the policy each has when none is saved. */
private val fixedTools = listOf(
    "shell_exec" to "auto", "file_write" to "auto", "file_patch" to "auto", "memory_append" to "ask",
    "memory_replace" to "ask", "memory_move" to "ask", "skill_save" to "ask", "web_fetch" to "ask", "web_screenshot" to "ask",
    "browser_open" to "ask", "browser_click" to "ask", "browser_fill" to "ask",
    "attach_file" to "auto", "vision_analyze" to "auto", "ocr_extract" to "auto", "audio_transcribe" to "auto",
    "audio_speak" to "auto", "mcp_list_resources" to "auto", "mcp_read_resource" to "auto", "ssh_exec" to "smart",
    "http_request" to "ask", "app_save" to "auto", "goal_create" to "ask", "goal_update" to "ask",
    "goal_progress" to "auto", "show_card" to "auto", "schedule_create" to "ask", "schedule_delete" to "ask",
)

private val policies = listOf("auto" to "Auto", "smart" to "Smart", "ask" to "Ask", "deny" to "Deny")

@Composable
fun ApprovalsPage(state: SettingsState, model: SettingsModel) {
    val settings = state.settings ?: return
    Hint("Smart checks safety rules, then asks a classifier whether the call matches your request. Unsure calls ask you.")
    PickerRow("Classifier model", settings.classifierModel.orEmpty(), state.modelRefs(), "The chat model") {
        model.change { put("classifier_model", it) }
    }
    ChoiceRow(
        "Classifier reasoning",
        settings.classifierReasoning.orEmpty().ifEmpty { "auto" },
        listOf("auto" to "Auto", "off" to "Off", "low" to "Low", "medium" to "Medium", "high" to "High"),
    ) { model.change { put("classifier_reasoning", it) } }
    SectionTitle("Tools")
    val saved = settings.approvals.orEmpty()
    val tools = fixedTools.map { (name, fallback) -> name to (saved[name] ?: fallback) } +
        saved.filterKeys { name -> fixedTools.none { it.first == name } }.toSortedMap().toList()
    for ((tool, policy) in tools) {
        ChoiceRow(tool, policy, policies) { model.setApproval(tool, it) }
    }
}

@Composable
fun BrainPage(state: SettingsState, model: SettingsModel) {
    SettingRow("SOUL.md", "The default persona. Only you can edit it.") { model.open(Page.SOUL) }
    SettingRow("HEARTBEAT.md", "The rules Jammy follows when it plans and works on your goals") { model.open(Page.HEARTBEAT) }
    SettingRow("MEMORY.md", "What Jammy remembers about you") { model.open(Page.MEMORY) }
    SectionTitle("Skills")
    val skills = state.skills ?: return
    for (skill in skills) SettingRow(skill.name, skill.description) { model.openSkill(skill.name) }
    if (skills.isEmpty()) Hint("No skills yet.")
    OutlinedButton(onClick = model::newSkill, modifier = Modifier.padding(horizontal = 16.dp)) { Text("New skill") }
}

/** A page with a Save button, which asks before throwing away changes. */
@Composable
private fun EditorPage(
    state: SettingsState,
    model: SettingsModel,
    title: String,
    dirty: Boolean,
    canSave: Boolean,
    onSave: () -> Unit,
    content: @Composable () -> Unit,
) {
    var leaving by rememberSaveable { mutableStateOf(false) }
    PageFrame(
        state,
        title,
        onBack = { if (dirty) leaving = true else model.back() },
        actions = { TextButton(onClick = onSave, enabled = canSave && !state.saving) { Text("Save") } },
    ) { modifier ->
        Column(
            modifier.imePadding().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Notes(state)
            content()
        }
    }
    if (leaving) {
        ConfirmDialog("Discard changes?", "What you typed has not been saved.", "Discard", model::back) { leaving = false }
    }
}

@Composable
fun SoulPage(state: SettingsState, model: SettingsModel) =
    DocumentPage(state, model, "SOUL.md", state.soul, null, model::saveSoul)

@Composable
fun HeartbeatPage(state: SettingsState, model: SettingsModel) =
    DocumentPage(state, model, "HEARTBEAT.md", state.heartbeat, null, model::saveHeartbeat)

@Composable
fun MemoryPage(state: SettingsState, model: SettingsModel) =
    DocumentPage(state, model, "MEMORY.md", state.memory?.content, state.memory?.cap, model::saveMemory)

/** [content] is null until it has loaded. */
@Composable
private fun DocumentPage(state: SettingsState, model: SettingsModel, title: String, content: String?, cap: Int?, save: (String) -> Unit) {
    var draft by rememberSaveable(content) { mutableStateOf(content.orEmpty()) }
    val dirty = content != null && draft != content
    EditorPage(state, model, title, dirty, canSave = dirty, onSave = { save(draft) }) {
        if (content != null) {
            if (cap != null && cap > 0) {
                val used = draft.toByteArray().size
                Text("$used of $cap bytes" + if (used > cap) ". Jammy will be asked to shorten it." else "")
            }
            Field(draft, { draft = it }, lines = 12)
        }
    }
}

private val skillName = Regex("^[a-z0-9][a-z0-9-]{0,63}$")

@Composable
fun SkillPage(state: SettingsState, model: SettingsModel) {
    val skill = state.skill
    // A new skill has no name yet; once saved, its name is fixed.
    val isNew = skill?.name?.isEmpty() == true
    var name by rememberSaveable(skill) { mutableStateOf(skill?.name.orEmpty()) }
    var description by rememberSaveable(skill) { mutableStateOf(skill?.description.orEmpty()) }
    var body by rememberSaveable(skill) { mutableStateOf(skill?.body.orEmpty()) }
    var deleting by rememberSaveable { mutableStateOf(false) }
    val dirty = skill != null && (name != skill.name || description != skill.description || body != skill.body)
    EditorPage(
        state,
        model,
        if (isNew) "New skill" else skill?.name ?: "Skill",
        dirty,
        canSave = dirty && skillName.matches(name),
        onSave = { model.saveSkill(name, description, body) },
    ) {
        if (skill != null) {
            if (isNew) {
                Field(name, { name = it }, label = "Name", placeholder = "lowercase-with-hyphens")
            }
            Field(description, { description = it }, label = "Description")
            Field(body, { body = it }, label = "Instructions", lines = 10)
            if (!isNew) TextButton(onClick = { deleting = true }, modifier = Modifier.fillMaxWidth()) { Text("Delete skill") }
        }
    }
    if (deleting && skill != null) {
        ConfirmDialog("Delete ${skill.name}?", "Jammy will no longer know it.", "Delete", { model.deleteSkill(skill.name) }) { deleting = false }
    }
}
