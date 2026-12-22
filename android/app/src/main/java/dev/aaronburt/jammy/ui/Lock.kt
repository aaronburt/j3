package dev.aaronburt.jammy.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.R

class FingerprintLock(val enabled: Boolean, val set: (Boolean) -> Unit)

/** Provided by the activity, which owns the system prompt. */
val LocalFingerprintLock = staticCompositionLocalOf<FingerprintLock?> { null }

/** The row that turns the lock on and off; nothing where the phone cannot do it. */
@Composable
fun LockSetting() {
    val lock = LocalFingerprintLock.current ?: return
    ListItem(
        headlineContent = { Text("Fingerprint lock") },
        supportingContent = { Text("Ask for your fingerprint or screen lock to open the app.") },
        trailingContent = { Switch(checked = lock.enabled, onCheckedChange = lock.set) },
        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
    )
}

@Composable
fun LockScreen(onUnlock: () -> Unit, onSignOut: () -> Unit) {
    // Ask straight away; the button is for when the prompt was dismissed.
    LaunchedEffect(Unit) { onUnlock() }
    Surface(Modifier.fillMaxSize()) {
        Column(
            Modifier.fillMaxSize().padding(24.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Image(
                painterResource(R.drawable.ic_launcher_foreground),
                contentDescription = null,
                colorFilter = ColorFilter.tint(MaterialTheme.colorScheme.primary),
                modifier = Modifier.size(120.dp),
            )
            Text("Jammy is locked", style = MaterialTheme.typography.headlineSmall)
            Button(onClick = onUnlock) { Text("Unlock") }
            TextButton(onClick = onSignOut) { Text("Sign out") }
        }
    }
}
