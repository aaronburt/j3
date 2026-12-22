package dev.aaronburt.jammy.settings

import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.PersistableBundle
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import dev.aaronburt.jammy.ui.ConfirmDialog
import dev.aaronburt.jammy.ui.localTime
import java.time.Instant

private const val MIN_PASSWORD = 12

private val scopes = listOf(
    "read" to "Read only: look, but change nothing",
    "chat" to "Chat: read and send, no approvals or settings",
    "full" to "Full access, except sign-in and keys",
)

private val expiries = listOf("30" to "In 30 days", "90" to "In 90 days", "365" to "In a year", "0" to "Never")

private fun whenever(seconds: Long): String =
    if (seconds == 0L) "never" else localTime(Instant.ofEpochSecond(seconds).toString())

/** A change that needs the current password first. */
private class Ask(val title: String, val run: (password: String, done: () -> Unit) -> Unit)

@Composable
fun AccountPage(state: SettingsState, model: SettingsModel) {
    state.reveal?.let { RevealDialog(it, model::dismissReveal) }
    val account = state.account ?: return
    var asking by remember { mutableStateOf<Ask?>(null) }
    val ask = { title: String, run: (String, () -> Unit) -> Unit ->
        model.clearNotes()
        asking = Ask(title, run)
    }

    SectionTitle("Sign-in")
    if (account.account) {
        SignIn(state, model, account, ask)
        Passkeys(model, account, ask)
        Keys(state, model, account, ask)
    } else {
        CreateSignIn(state, model)
    }
    Devices(state, model, account)

    asking?.let { PasswordDialog(state, it) { asking = null } }
}

/** Until the server has a username, the access key creates one. */
@Composable
private fun CreateSignIn(state: SettingsState, model: SettingsModel) {
    var username by rememberSaveable { mutableStateOf("") }
    var password by rememberSecret()
    var repeat by rememberSecret()
    var key by rememberSecret()
    Hint("Create a username and password to sign in with. Your access key then becomes an API key that you can rotate, and you can add authenticator codes.")
    Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Field(username, { username = it }, label = "Username")
        Field(password, { password = it }, label = "Password ($MIN_PASSWORD characters or more)", secret = true)
        Field(repeat, { repeat = it }, label = "Repeat the password", secret = true)
        Field(key, { key = it }, label = "Access key", secret = true)
        Button(
            enabled = !state.saving && username.isNotBlank() && password.length >= MIN_PASSWORD && password == repeat && key.isNotBlank(),
            onClick = { model.saveSignIn(username, password, key.trim()) },
        ) { Text("Create sign-in") }
    }
}

@Composable
private fun SignIn(
    state: SettingsState,
    model: SettingsModel,
    account: Account,
    ask: (String, (String, () -> Unit) -> Unit) -> Unit,
) {
    var changing by rememberSaveable { mutableStateOf(false) }
    var codes by rememberSaveable { mutableStateOf(false) }
    SettingRow("Username and password", account.username) {
        model.clearNotes()
        changing = true
    }
    SettingRow(
        "Authenticator codes",
        if (account.totp) "On. ${account.recoveryCodes} recovery codes left." else "Off. Tap to turn on.",
    ) {
        if (account.totp) codes = true
        else ask("Turn on authenticator codes") { password, done -> model.startTotp(password, done) }
    }
    state.totpSetup?.let { TotpSetupForm(state, model, it) }

    if (changing) ChangeSignInDialog(state, model, account.username) { changing = false }
    if (codes) {
        AlertDialog(
            onDismissRequest = { codes = false },
            title = { Text("Authenticator codes") },
            text = {
                Column {
                    TextButton(onClick = {
                        codes = false
                        ask("Make new recovery codes") { password, done -> model.newRecoveryCodes(password, done) }
                    }) { Text("New recovery codes") }
                    TextButton(onClick = {
                        codes = false
                        ask("Turn off authenticator codes") { password, done -> model.disableTotp(password, done) }
                    }) { Text("Turn off") }
                }
            },
            confirmButton = {},
            dismissButton = { TextButton(onClick = { codes = false }) { Text("Cancel") } },
        )
    }
}

/** A phone cannot scan its own screen, so the key goes to the authenticator by link or by copying. */
@Composable
private fun TotpSetupForm(state: SettingsState, model: SettingsModel, setup: TotpSetup) {
    val context = LocalContext.current
    var code by rememberSaveable { mutableStateOf("") }
    var missing by rememberSaveable { mutableStateOf(false) }
    Hint("Add this key to your authenticator app, then enter the code it shows.")
    Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        SelectionContainer { Text(setup.secret, fontFamily = FontFamily.Monospace) }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedButton(onClick = {
                try {
                    context.startActivity(Intent(Intent.ACTION_VIEW, setup.uri.toUri()))
                } catch (_: ActivityNotFoundException) {
                    missing = true
                }
            }) { Text("Open authenticator") }
            OutlinedButton(onClick = { context.copySecret(setup.secret) }) { Text("Copy key") }
        }
        if (missing) Text("No authenticator app was found. Copy the key instead.", style = MaterialTheme.typography.bodySmall)
        Field(code, { code = it }, label = "Code", keyboard = KeyboardType.Number)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Button(enabled = !state.saving && code.isNotBlank(), onClick = { model.confirmTotp(code) }) { Text("Turn on") }
            TextButton(onClick = model::cancelTotp) { Text("Cancel") }
        }
    }
}

@Composable
private fun Passkeys(model: SettingsModel, account: Account, ask: (String, (String, () -> Unit) -> Unit) -> Unit) {
    SectionTitle("Passkeys")
    Hint("Add passkeys in the web app. This app signs in with your password.")
    for (passkey in account.passkeys.orEmpty()) {
        SettingRow(passkey.name, "Added ${whenever(passkey.createdAt)} · used ${whenever(passkey.lastUsedAt)}") {
            ask("Remove ${passkey.name}") { password, done -> model.removePasskey(passkey.id, password, done) }
        }
    }
}

@Composable
private fun Keys(
    state: SettingsState,
    model: SettingsModel,
    account: Account,
    ask: (String, (String, () -> Unit) -> Unit) -> Unit,
) {
    var adding by rememberSaveable { mutableStateOf(false) }
    var menu by remember { mutableStateOf<ApiKey?>(null) }
    var revoking by remember { mutableStateOf<ApiKey?>(null) }
    SectionTitle("API keys")
    Hint("For scripts and other programs. A key cannot change how you sign in.")
    for (key in account.keys.orEmpty()) {
        val scope = scopes.firstOrNull { it.first == key.scope }?.second?.substringBefore(':')?.substringBefore(',') ?: key.scope
        val expires = if (key.expiresAt > 0) " · expires ${whenever(key.expiresAt)}" else ""
        SettingRow(key.name, "${key.hint} · $scope · used ${whenever(key.lastUsedAt)}$expires") {
            model.clearNotes()
            menu = key
        }
    }
    if (account.keys.isNullOrEmpty()) Hint("No keys.")
    OutlinedButton(
        onClick = {
            model.clearNotes()
            adding = true
        },
        modifier = Modifier.padding(horizontal = 16.dp),
    ) { Text("Add key") }

    if (adding) NewKeyDialog(state, model) { adding = false }
    menu?.let { key ->
        AlertDialog(
            onDismissRequest = { menu = null },
            title = { Text(key.name) },
            text = {
                Column {
                    TextButton(onClick = {
                        menu = null
                        ask("Rotate ${key.name}") { password, done -> model.rotateKey(key.id, password, done) }
                    }) { Text("Rotate") }
                    TextButton(onClick = {
                        menu = null
                        revoking = key
                    }) { Text("Revoke") }
                }
            },
            confirmButton = {},
            dismissButton = { TextButton(onClick = { menu = null }) { Text("Cancel") } },
        )
    }
    revoking?.let { key ->
        ConfirmDialog("Revoke ${key.name}?", "Anything using it stops working.", "Revoke", { model.revokeKey(key.id) }) { revoking = null }
    }
}

@Composable
private fun Devices(state: SettingsState, model: SettingsModel, account: Account) {
    var leaving by remember { mutableStateOf<Device?>(null) }
    var everywhere by rememberSaveable { mutableStateOf(false) }
    SectionTitle("Signed-in devices")
    Hint("With notifications set up, you get an alert each time somewhere new signs in.")
    for (device in account.devices.orEmpty()) {
        SettingRow(
            if (device.current) "${device.name} (this phone)" else device.name,
            "Signed in ${whenever(device.createdAt)} with ${device.method} · seen ${whenever(device.lastSeenAt)}",
        ) { leaving = device }
    }
    OutlinedButton(
        onClick = { everywhere = true },
        enabled = !state.saving,
        modifier = Modifier.padding(horizontal = 16.dp),
    ) { Text("Sign out everywhere") }

    leaving?.let { device ->
        val consequence = if (device.current) "You will need to sign in again." else "It will need to sign in again."
        ConfirmDialog("Sign out ${device.name}?", consequence, "Sign out", { model.signOutDevice(device) }) { leaving = null }
    }
    if (everywhere) {
        ConfirmDialog(
            "Sign out everywhere?",
            "Every browser and device, this phone included, will need to sign in again. API keys keep working.",
            "Sign out",
            model::signOutEverywhere,
        ) { everywhere = false }
    }
}

@Composable
private fun PasswordDialog(state: SettingsState, ask: Ask, onClose: () -> Unit) {
    var password by rememberSecret()
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text(ask.title) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Notes(state)
                Field(password, { password = it }, label = "Your password", secret = true)
            }
        },
        confirmButton = {
            TextButton(enabled = !state.saving && password.isNotEmpty(), onClick = { ask.run(password, onClose) }) { Text("Confirm") }
        },
        dismissButton = { TextButton(onClick = onClose) { Text("Cancel") } },
    )
}

@Composable
private fun ChangeSignInDialog(state: SettingsState, model: SettingsModel, current: String, onClose: () -> Unit) {
    var username by rememberSaveable { mutableStateOf(current) }
    var old by rememberSecret()
    var password by rememberSecret()
    var repeat by rememberSecret()
    val passwordOk = password.isEmpty() || (password.length >= MIN_PASSWORD && password == repeat)
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text("Change your sign-in") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Notes(state)
                Field(username, { username = it }, label = "Username")
                Field(old, { old = it }, label = "Current password", secret = true)
                Field(password, { password = it }, label = "New password", secret = true, placeholder = "Empty keeps it")
                if (password.isNotEmpty()) Field(repeat, { repeat = it }, label = "Repeat the new password", secret = true)
                Text(
                    "A new password needs $MIN_PASSWORD characters or more. Saving signs out your other devices.",
                    style = MaterialTheme.typography.bodySmall,
                )
            }
        },
        confirmButton = {
            TextButton(
                enabled = !state.saving && username.isNotBlank() && old.isNotEmpty() && passwordOk,
                onClick = { model.saveSignIn(username, password.ifEmpty { old }, old, onClose) },
            ) { Text("Save") }
        },
        dismissButton = { TextButton(onClick = onClose) { Text("Cancel") } },
    )
}

@Composable
private fun NewKeyDialog(state: SettingsState, model: SettingsModel, onClose: () -> Unit) {
    var name by rememberSaveable { mutableStateOf("") }
    var scope by rememberSaveable { mutableStateOf("read") }
    var days by rememberSaveable { mutableIntStateOf(90) }
    var password by rememberSecret()
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text("Add API key") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Notes(state)
                Field(name, { name = it.take(64) }, label = "Name")
                ChoiceRow("Allowed to", scope, scopes) { scope = it }
                ChoiceRow("Expires", days.toString(), expiries) { days = it.toInt() }
                Field(password, { password = it }, label = "Your password", secret = true)
            }
        },
        confirmButton = {
            TextButton(
                enabled = !state.saving && name.isNotBlank() && password.isNotEmpty(),
                onClick = { model.createKey(name, scope, days, password, onClose) },
            ) { Text("Create") }
        },
        dismissButton = { TextButton(onClick = onClose) { Text("Cancel") } },
    )
}

/** Stays until it is acknowledged, since the value cannot be asked for again. */
@Composable
private fun RevealDialog(reveal: Reveal, onDone: () -> Unit) {
    val context = LocalContext.current
    var copied by rememberSaveable { mutableStateOf(false) }
    AlertDialog(
        onDismissRequest = {},
        title = { Text(reveal.title) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(reveal.note)
                SelectionContainer { Text(reveal.value, fontFamily = FontFamily.Monospace) }
            }
        },
        confirmButton = { TextButton(onClick = onDone) { Text("I've saved it") } },
        dismissButton = {
            TextButton(onClick = {
                context.copySecret(reveal.value)
                copied = true
            }) { Text(if (copied) "Copied" else "Copy") }
        },
    )
}

/** Copies [value], asking the system not to show it in clipboard previews. */
private fun Context.copySecret(value: String) {
    val clip = ClipData.newPlainText("Jammy", value)
    clip.description.extras = PersistableBundle().apply { putBoolean("android.content.extra.IS_SENSITIVE", true) }
    getSystemService(ClipboardManager::class.java)?.setPrimaryClip(clip)
}
