package dev.aaronburt.jammy.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.net.ServerAddress
import dev.aaronburt.jammy.ui.ConfirmDialog
import dev.aaronburt.jammy.ui.localTime

/** Whether the allowlist lets [host] through, as the proxy decides it. */
internal fun allowed(entries: List<AllowEntry>, host: String): Boolean {
    val name = host.lowercase().trimEnd('.')
    return entries.any { entry ->
        val domain = entry.domain.lowercase()
        if (domain.startsWith("*.")) name.endsWith(domain.substring(1)) && name.length > domain.length - 1
        else name == domain
    }
}

@Composable
fun NetworkPage(state: SettingsState, model: SettingsModel) {
    val allow = state.allow ?: return
    var domain by rememberSaveable { mutableStateOf("") }
    var removing by rememberSaveable { mutableStateOf<String?>(null) }
    SectionTitle("Egress allowlist")
    Row(
        Modifier.padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Field(domain, { domain = it }, Modifier.weight(1f), placeholder = "example.com or *.example.com", keyboard = KeyboardType.Uri)
        Button(onClick = { model.allow(domain) { domain = "" } }, enabled = domain.isNotBlank() && !state.saving) { Text("Add") }
    }
    Hint("Allowing a domain also lets data be sent to it, because paths cannot be filtered.")
    for (entry in allow) {
        SettingRow(entry.domain, "Added by ${entry.addedBy}", trailing = {
            IconButton(onClick = { removing = entry.domain }) { Icon(Icons.Filled.Delete, "Remove ${entry.domain}") }
        })
    }
    SectionTitle("Audit feed")
    val audit = state.audit.orEmpty()
    if (audit.isEmpty()) Hint("Nothing yet.")
    for (entry in audit) {
        val facts = listOf(
            if (entry.allowed) "Allowed" else "Blocked",
            entry.source.ifEmpty { "workspace" },
            localTime(entry.createdAt),
        ).filter { it.isNotEmpty() }
        SettingRow("${entry.method} ${entry.domain}", facts.joinToString(" · "), trailing = {
            if (!entry.allowed && !allowed(allow, entry.domain)) {
                TextButton(onClick = { model.allow(entry.domain) }, enabled = !state.saving) { Text("Allow") }
            }
        })
    }
    removing?.let { name ->
        ConfirmDialog("Remove $name?", "Jammy will no longer reach it.", "Remove", { model.disallow(name) }) { removing = null }
    }
}

private val serverName = Regex("^[a-z0-9_]{1,32}$")

@Composable
fun McpPage(state: SettingsState, model: SettingsModel) {
    val servers = state.mcp ?: return
    var menu by rememberSaveable { mutableStateOf<String?>(null) }
    // The server being edited; "" is a new one and null is none.
    var editing by rememberSaveable { mutableStateOf<String?>(null) }
    var removing by rememberSaveable { mutableStateOf<String?>(null) }
    if (servers.isEmpty()) Hint("No MCP servers yet.")
    for (server in servers) {
        val status = state.mcpStatus[server.name]
        val facts = listOfNotNull(
            status?.let { "${it.state} · ${it.toolCount} tools · ${it.resourceCount} resources" },
            server.url,
            status?.lastFailure?.takeIf { it.isNotEmpty() },
        )
        SettingRow(server.name, facts.joinToString("\n")) {
            model.clearNotes()
            menu = server.name
        }
    }
    OutlinedButton(
        onClick = {
            model.clearNotes()
            editing = ""
        },
        modifier = Modifier.padding(horizontal = 16.dp),
    ) { Text("Add server") }

    menu?.let { name ->
        AlertDialog(
            onDismissRequest = { menu = null },
            title = { Text(name) },
            text = {
                Column {
                    TextButton(onClick = {
                        menu = null
                        model.refreshMcp(name)
                    }) { Text("Refresh tools") }
                    TextButton(onClick = {
                        menu = null
                        model.reconnectMcp(name)
                    }) { Text("Reconnect") }
                    TextButton(onClick = {
                        menu = null
                        editing = name
                    }) { Text("Edit") }
                    TextButton(onClick = {
                        menu = null
                        removing = name
                    }) { Text("Remove") }
                }
            },
            confirmButton = {},
            dismissButton = { TextButton(onClick = { menu = null }) { Text("Cancel") } },
        )
    }
    editing?.let { name ->
        McpDialog(state, model, servers.firstOrNull { it.name == name }) { editing = null }
    }
    removing?.let { name ->
        ConfirmDialog("Remove $name?", "Jammy loses its tools.", "Remove", { model.removeMcp(name) }) { removing = null }
    }
}

@Composable
private fun McpDialog(state: SettingsState, model: SettingsModel, existing: McpServer?, onClose: () -> Unit) {
    var name by rememberSaveable { mutableStateOf(existing?.name.orEmpty()) }
    var url by rememberSaveable { mutableStateOf(existing?.url.orEmpty()) }
    // Headers usually carry a token, so they stay out of saved state.
    var headers by rememberSecret()
    val parsed = ServerAddress.parseHeaders(headers).map { it.toMap() }
    val ready = !state.saving && serverName.matches(name) && url.isNotBlank() && parsed.isSuccess
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text(existing?.name ?: "Add MCP server") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Notes(state)
                if (existing == null) Field(name, { name = it }, label = "Name", placeholder = "lowercase_digits")
                Field(url, { url = it }, label = "URL", placeholder = "https://mcp.example.com/mcp", keyboard = KeyboardType.Uri)
                Field(headers, { headers = it }, label = "Headers (Name: value)", lines = 2)
                if (existing != null) Text("Leave headers empty to keep the saved ones. Changing the URL drops them.")
                parsed.exceptionOrNull()?.message?.let { Text(it) }
                TextButton(enabled = ready, onClick = { model.testMcp(name, url.trim(), parsed.getOrThrow()) }) { Text("Test connection") }
            }
        },
        confirmButton = {
            TextButton(enabled = ready, onClick = { model.saveMcp(name, url.trim(), parsed.getOrThrow(), onClose) }) { Text("Save") }
        },
        dismissButton = { TextButton(onClick = onClose) { Text("Cancel") } },
    )
}

@Composable
fun SshPage(state: SettingsState, model: SettingsModel) {
    val ssh = state.ssh ?: return
    if (!ssh.enabled) {
        Hint("SSH is off. It runs in its own optional container, so keys never enter Jammy. The README says how to turn it on.")
        return
    }
    ssh.error?.takeIf { it.isNotEmpty() }?.let { Hint("The SSH container is not reachable: $it") }
    Hint("Hosts come from the SSH container's config. Choose how commands on each one are approved.")
    for (host in ssh.hosts.orEmpty()) {
        ChoiceRow(
            host.name,
            host.approval,
            listOf("" to "Smart: a classifier checks each command", "ask" to "Always ask me", "auto" to "Never ask (trusted)"),
            note = host.description.ifEmpty { null },
        ) { model.setSshApproval(host.name, it) }
    }
}

private val secretName = Regex("^[A-Za-z][A-Za-z0-9_]{0,63}$")

@Composable
fun SecretsPage(state: SettingsState, model: SettingsModel) {
    val secrets = state.secrets ?: return
    var editing by rememberSaveable { mutableStateOf<String?>(null) }
    Hint("Jammy swaps a secret in only for the hosts you allow, and masks it in replies. The model sees its name, never its value.")
    for (secret in secrets) {
        SettingRow(secret.name, "${secret.hint} · ${secret.hosts.orEmpty().joinToString()}") {
            model.clearNotes()
            editing = secret.name
        }
    }
    if (secrets.isEmpty()) Hint("No secrets yet.")
    OutlinedButton(
        onClick = {
            model.clearNotes()
            editing = ""
        },
        modifier = Modifier.padding(horizontal = 16.dp),
    ) { Text("Add secret") }
    editing?.let { name ->
        SecretDialog(state, model, secrets.firstOrNull { it.name == name }) { editing = null }
    }
}

@Composable
private fun SecretDialog(state: SettingsState, model: SettingsModel, existing: Secret?, onClose: () -> Unit) {
    var name by rememberSaveable { mutableStateOf(existing?.name.orEmpty()) }
    var hosts by rememberSaveable { mutableStateOf(existing?.hosts.orEmpty().joinToString()) }
    var value by rememberSecret()
    var removing by rememberSaveable { mutableStateOf(false) }
    val list = hosts.split(",", " ", "\n").map { it.trim() }.filter { it.isNotEmpty() }
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text(existing?.name ?: "Add secret") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Notes(state)
                if (existing == null) Field(name, { name = it }, label = "Name")
                Field(value, { value = it }, label = "Value", secret = true, placeholder = existing?.let { "Saved. Type to replace" })
                Field(hosts, { hosts = it }, label = "Allowed hosts", placeholder = "api.example.com, *.example.com", keyboard = KeyboardType.Uri)
                if (existing != null) TextButton(onClick = { removing = true }) { Text("Delete secret") }
            }
        },
        confirmButton = {
            TextButton(
                enabled = !state.saving && secretName.matches(name) && list.isNotEmpty() && (existing != null || value.isNotEmpty()),
                onClick = { model.saveSecret(name, list, value, onClose) },
            ) { Text("Save") }
        },
        dismissButton = { TextButton(onClick = onClose) { Text("Cancel") } },
    )
    if (removing && existing != null) {
        ConfirmDialog("Delete ${existing.name}?", "Its value cannot be recovered.", "Delete", {
            model.deleteSecret(existing.name)
            onClose()
        }) { removing = false }
    }
}

@Composable
fun NotificationsPage(state: SettingsState, model: SettingsModel) {
    val saved = state.notifications ?: return
    var url by rememberSaveable(saved) { mutableStateOf(saved.url) }
    // Offer the address in use now; it is what a notification should open.
    var publicUrl by rememberSaveable(saved) { mutableStateOf(saved.publicUrl) }
    var token by rememberSecret()
    Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(
            "Get a push when Jammy needs your approval, finishes a reply after you have closed it, or a job reports. " +
                "Install the ntfy app, subscribe to a long random topic, and paste its address here.",
        )
        Field(url, { url = it }, label = "Topic address", placeholder = "https://ntfy.sh/your-long-random-topic", keyboard = KeyboardType.Uri)
        Field(token, { token = it }, label = "Access token (optional)", secret = true, placeholder = if (saved.hasToken) "Saved" else null)
        Field(publicUrl, { publicUrl = it }, label = "Jammy address to open from a notification", keyboard = KeyboardType.Uri)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Button(onClick = {
                model.saveNotifications(url, token, publicUrl)
                token = ""
            }, enabled = !state.saving) { Text("Save") }
            OutlinedButton(onClick = model::testNotification, enabled = !state.saving && saved.url.isNotEmpty()) { Text("Send test") }
        }
    }
}
