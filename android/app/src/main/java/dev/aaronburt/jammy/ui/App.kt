package dev.aaronburt.jammy.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.Actions
import dev.aaronburt.jammy.AppState
import dev.aaronburt.jammy.Phase
import dev.aaronburt.jammy.R

@Composable
fun App(state: AppState, actions: Actions) {
    Surface(Modifier.fillMaxSize()) {
        when (state.phase) {
            Phase.STARTING -> Box(Modifier.fillMaxSize(), Alignment.Center) { CircularProgressIndicator() }
            Phase.SIGNED_OUT -> SignInScreen(state, actions)
            Phase.READY -> {
                // Keeps drafts and scroll positions while a page is open on top.
                val screens = rememberSaveableStateHolder()
                val page = state.page
                val chat = state.chat
                if (page != null) {
                    BackHandler { actions.closePage() }
                    PageScreen(state, page, actions)
                } else if (chat != null) {
                    BackHandler { actions.closeChat() }
                    screens.SaveableStateProvider("chat-${chat.id}") { ChatScreen(state, chat, actions) }
                } else {
                    screens.SaveableStateProvider("home") { HomeScreen(state, actions) }
                }
            }
        }
    }
}

@Composable
fun SignInScreen(state: AppState, actions: Actions) {
    var address by rememberSaveable { mutableStateOf(state.address) }
    var username by rememberSaveable { mutableStateOf(state.username) }
    // Not saveable: secrets must not end up in saved instance state.
    var secret by remember { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    var withKey by rememberSaveable { mutableStateOf(false) }
    var headers by rememberSaveable { mutableStateOf(state.headers) }
    var advanced by rememberSaveable { mutableStateOf(state.headers.isNotBlank() || state.certificate != null) }
    Column(
        Modifier.fillMaxSize().safeDrawingPadding().imePadding().verticalScroll(rememberScrollState()).padding(24.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Column(Modifier.widthIn(max = 480.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Image(
                painterResource(R.drawable.ic_launcher_foreground),
                contentDescription = null,
                colorFilter = ColorFilter.tint(MaterialTheme.colorScheme.primary),
                modifier = Modifier.size(120.dp).align(Alignment.CenterHorizontally),
            )
            Text("Sign in to Jammy", style = MaterialTheme.typography.headlineSmall, modifier = Modifier.align(Alignment.CenterHorizontally))
            OutlinedTextField(
                address, { address = it },
                label = { Text("Server address") },
                placeholder = { Text("jammy.example.com") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false),
                modifier = Modifier.fillMaxWidth(),
            )
            if (!withKey) {
                OutlinedTextField(
                    username, { username = it },
                    label = { Text("Username") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            OutlinedTextField(
                secret, { secret = it },
                label = { Text(if (withKey) "Access key" else "Password") },
                singleLine = true,
                visualTransformation = PasswordVisualTransformation(),
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
                modifier = Modifier.fillMaxWidth(),
            )
            if (state.codeRequired && !withKey) {
                OutlinedTextField(
                    code, { code = it },
                    label = { Text("Authenticator code") },
                    supportingText = { Text("A recovery code works too.") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(autoCorrectEnabled = false),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            if (advanced) {
                OutlinedTextField(
                    headers, { headers = it },
                    label = { Text("Extra headers (Name: value)") },
                    minLines = 2,
                    keyboardOptions = KeyboardOptions(autoCorrectEnabled = false),
                    modifier = Modifier.fillMaxWidth(),
                )
                TextButton(onClick = actions::pickCertificate) {
                    Text(state.certificate?.let { "Client certificate: $it" } ?: "Choose a client certificate")
                }
                if (state.certificate != null) TextButton(onClick = actions::clearCertificate) { Text("Remove certificate") }
            } else {
                TextButton(onClick = { advanced = true }) { Text("Advanced") }
            }
            state.signInError?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            Button(
                onClick = { actions.signIn(address, secret, headers, if (withKey) "" else username, code) },
                enabled = !state.busy && address.isNotBlank() && secret.isNotBlank() && (withKey || username.isNotBlank()),
                modifier = Modifier.fillMaxWidth(),
            ) { Text(if (state.busy) "Signing in…" else "Sign in") }
            TextButton(
                onClick = {
                    withKey = !withKey
                    secret = ""
                },
                modifier = Modifier.align(Alignment.CenterHorizontally),
            ) { Text(if (withKey) "Use a username and password" else "Use an access key") }
        }
    }
}
