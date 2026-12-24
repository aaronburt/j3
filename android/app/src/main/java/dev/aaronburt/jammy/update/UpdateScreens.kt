package dev.aaronburt.jammy.update

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.aaronburt.jammy.settings.Hint
import dev.aaronburt.jammy.settings.SwitchRow
import dev.aaronburt.jammy.ui.jammy

private fun megabytes(bytes: Long) = "%.1f".format(bytes / 1_000_000.0)

@Composable
private fun Card(highlight: Boolean = false, content: @Composable () -> Unit) {
    Surface(
        color = jammy.card,
        shape = RoundedCornerShape(20.dp),
        border = BorderStroke(if (highlight) 2.dp else 1.dp, if (highlight) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outlineVariant),
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
    ) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) { content() }
    }
}

@Composable
private fun About(text: String) {
    Text(text, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
}

/** Home's offer of a new version. */
@Composable
fun UpdateOffer(state: UpdateState, onUpdate: () -> Unit, onLater: () -> Unit) {
    val release = state.release ?: return
    Card(highlight = true) {
        Text("A new version of the app is ready", style = MaterialTheme.typography.titleMedium)
        About("Jammy ${release.version} · ${megabytes(release.size)} MB. You're on ${state.current}. Your chats stay as they are.")
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End, verticalAlignment = Alignment.CenterVertically) {
            TextButton(onClick = onLater) { Text("Later") }
            Button(onClick = onUpdate) { Text("Update") }
        }
    }
}

/** Settings, App updates. */
@Composable
fun UpdatesPage(model: UpdateModel) {
    val state by model.state.collectAsStateWithLifecycle()
    val context = LocalContext.current
    UpdatesContent(state, model, onAllow = { context.startActivity(allowInstallsIntent(context)) })
}

@Composable
fun UpdatesContent(state: UpdateState, model: UpdateModel, onAllow: () -> Unit) {
    val release = state.release
    val version = release?.version.orEmpty()
    Card {
        val (title, detail) = when (state.phase) {
            UpdatePhase.IDLE -> "You're on ${state.current}" to "Not checked yet."
            UpdatePhase.CHECKING -> "Checking for updates" to "You're on ${state.current}."
            UpdatePhase.CURRENT -> "Jammy is up to date" to "You're on ${state.current}. No newer release changes the app."
            UpdatePhase.AVAILABLE ->
                if (state.needsPermission) "Allow Jammy to install updates" to "Android asks for this once. Turn it on, then come back."
                else "Version $version is ready" to "You're on ${state.current}. ${megabytes(release?.size ?: 0)} MB."
            UpdatePhase.DOWNLOADING -> "Downloading $version" to "${megabytes(state.downloaded)} of ${megabytes(release?.size ?: 0)} MB"
            UpdatePhase.INSTALLING -> "Installing $version" to "Jammy will close. Open it again in a moment."
            UpdatePhase.FAILED -> "Update didn't finish" to state.error.orEmpty()
        }
        Text(title, style = MaterialTheme.typography.titleMedium)
        About(detail)
        val wide = Modifier.fillMaxWidth()
        when (state.phase) {
            UpdatePhase.CHECKING, UpdatePhase.INSTALLING -> LinearProgressIndicator(wide)
            UpdatePhase.DOWNLOADING -> {
                val size = release?.size ?: 0
                if (size > 0) LinearProgressIndicator({ state.downloaded.toFloat() / size }, wide)
                else LinearProgressIndicator(wide)
                OutlinedButton(onClick = model::cancel, modifier = wide) { Text("Cancel") }
            }
            UpdatePhase.AVAILABLE ->
                if (state.needsPermission) Button(onClick = onAllow, modifier = wide) { Text("Allow installs") }
                else Button(onClick = model::update, modifier = wide) { Text("Update now") }
            UpdatePhase.FAILED -> Button(onClick = model::update, modifier = wide) { Text("Try again") }
            UpdatePhase.IDLE, UpdatePhase.CURRENT -> Button(onClick = model::check, modifier = wide) { Text("Check for updates") }
        }
    }
    if (state.changes.isNotEmpty() && release != null) {
        Card {
            Text("What's new", style = MaterialTheme.typography.titleSmall)
            state.changes.forEach { About("• $it") }
        }
    }
    SwitchRow("Check automatically", "When you open the app, at most every few hours", state.auto, onChange = model::setAuto)
    Hint("Downloads come from Jammy's GitHub releases. Android only installs one signed with the same key as this app.")
}
