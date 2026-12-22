package dev.aaronburt.jammy.settings

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

private val transparent
    @Composable get() = ListItemDefaults.colors(containerColor = Color.Transparent)

@Composable
fun SectionTitle(text: String) {
    Text(
        text,
        style = MaterialTheme.typography.titleSmall,
        color = MaterialTheme.colorScheme.primary,
        modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 20.dp, bottom = 4.dp),
    )
}

@Composable
fun Hint(text: String) {
    Text(
        text,
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp),
    )
}

@Composable
fun SettingRow(
    title: String,
    value: String? = null,
    enabled: Boolean = true,
    trailing: (@Composable () -> Unit)? = null,
    onClick: (() -> Unit)? = null,
) {
    ListItem(
        headlineContent = { Text(title) },
        supportingContent = value?.takeIf { it.isNotEmpty() }?.let { { Text(it, maxLines = 3, overflow = TextOverflow.Ellipsis) } },
        trailingContent = trailing,
        colors = transparent,
        modifier = if (onClick == null) Modifier else Modifier.clickable(enabled = enabled, onClick = onClick),
    )
}

@Composable
fun SwitchRow(title: String, value: String, checked: Boolean, enabled: Boolean = true, onChange: (Boolean) -> Unit) {
    ListItem(
        headlineContent = { Text(title) },
        supportingContent = { Text(value) },
        trailingContent = { Switch(checked, onCheckedChange = null, enabled = enabled) },
        colors = transparent,
        modifier = Modifier.toggleable(checked, enabled = enabled, role = Role.Switch, onValueChange = onChange),
    )
}

/** A row showing the current value; tapping it offers [options] as (value, label). */
@Composable
fun ChoiceRow(title: String, selected: String, options: List<Pair<String, String>>, note: String? = null, onPick: (String) -> Unit) {
    var open by rememberSaveable { mutableStateOf(false) }
    SettingRow(title, options.firstOrNull { it.first == selected }?.second ?: selected) { open = true }
    if (open) {
        AlertDialog(
            onDismissRequest = { open = false },
            title = { Text(title) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState())) {
                    note?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
                    for ((value, label) in options) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .selectable(value == selected, role = Role.RadioButton) {
                                    open = false
                                    if (value != selected) onPick(value)
                                }
                                .padding(vertical = 12.dp),
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            RadioButton(value == selected, onClick = null)
                            Text(label)
                        }
                    }
                }
            },
            confirmButton = {},
            dismissButton = { TextButton(onClick = { open = false }) { Text("Cancel") } },
        )
    }
}

/** A row that edits one line, or a number, in a dialog. */
@Composable
fun TextRow(
    title: String,
    value: String,
    shown: String = value,
    hint: String? = null,
    keyboard: KeyboardType = KeyboardType.Text,
    valid: (String) -> Boolean = { true },
    onSave: (String) -> Unit,
) {
    var open by rememberSaveable { mutableStateOf(false) }
    SettingRow(title, shown) { open = true }
    if (open) {
        var draft by rememberSaveable { mutableStateOf(value) }
        AlertDialog(
            onDismissRequest = { open = false },
            title = { Text(title) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    hint?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
                    Field(draft, { draft = it }, keyboard = keyboard)
                }
            },
            confirmButton = {
                TextButton(enabled = valid(draft.trim()), onClick = {
                    open = false
                    if (draft.trim() != value) onSave(draft.trim())
                }) { Text("Save") }
            },
            dismissButton = { TextButton(onClick = { open = false }) { Text("Cancel") } },
        )
    }
}

/**
 * A row that picks one of many suggestions, such as a model. What is typed
 * filters them, and can be used as it is.
 */
@Composable
fun PickerRow(title: String, value: String, suggestions: List<String>, empty: String, onPick: (String) -> Unit) {
    var open by rememberSaveable { mutableStateOf(false) }
    SettingRow(title, value.ifEmpty { empty }) { open = true }
    if (open) {
        var typed by rememberSaveable { mutableStateOf("") }
        val matches = remember(typed, suggestions) { suggestions.filter { it.contains(typed.trim(), ignoreCase = true) } }
        val pick = { picked: String ->
            open = false
            if (picked != value) onPick(picked)
        }
        AlertDialog(
            onDismissRequest = { open = false },
            title = { Text(title) },
            text = {
                Column {
                    Field(typed, { typed = it }, label = "Search or type a name")
                    LazyColumn(Modifier.heightIn(max = 320.dp)) {
                        if (typed.isBlank()) item { PickRow(empty) { pick("") } }
                        if (typed.isNotBlank() && typed.trim() !in suggestions) item { PickRow("Use \"${typed.trim()}\"") { pick(typed.trim()) } }
                        items(matches) { match -> PickRow(match) { pick(match) } }
                    }
                }
            },
            confirmButton = {},
            dismissButton = { TextButton(onClick = { open = false }) { Text("Cancel") } },
        )
    }
}

@Composable
private fun PickRow(text: String, onClick: () -> Unit) {
    Text(text, Modifier.fillMaxWidth().clickable(onClick = onClick).padding(vertical = 14.dp))
}

/** A text field. [secret] hides what is typed and keeps the keyboard from learning it. */
@Composable
fun Field(
    value: String,
    onChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    label: String? = null,
    placeholder: String? = null,
    secret: Boolean = false,
    lines: Int = 1,
    keyboard: KeyboardType = if (secret) KeyboardType.Password else KeyboardType.Text,
) {
    OutlinedTextField(
        value,
        onChange,
        modifier = modifier.fillMaxWidth(),
        label = label?.let { { Text(it) } },
        placeholder = placeholder?.let { { Text(it) } },
        singleLine = lines == 1,
        minLines = lines,
        visualTransformation = if (secret) PasswordVisualTransformation() else VisualTransformation.None,
        keyboardOptions = KeyboardOptions(keyboardType = keyboard, autoCorrectEnabled = false),
    )
}

/** What the last action said, at the top of a page or a form. */
@Composable
fun Notes(state: SettingsState, modifier: Modifier = Modifier) {
    state.error?.let { Text(it, color = MaterialTheme.colorScheme.error, modifier = modifier) }
    state.message?.let { Text(it, color = MaterialTheme.colorScheme.primary, modifier = modifier) }
}

/** Remembered for as long as a form is open, and never written to saved state. */
@Composable
fun rememberSecret() = remember { mutableStateOf("") }
