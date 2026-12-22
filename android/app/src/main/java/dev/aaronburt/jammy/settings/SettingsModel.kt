package dev.aaronburt.jammy.settings

import dev.aaronburt.jammy.net.ApiException
import dev.aaronburt.jammy.net.JammyClient
import dev.aaronburt.jammy.net.Provider
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancelChildren
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.job
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonObjectBuilder
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

enum class Page(val title: String) {
    MODELS("Models and providers"),
    MEDIA("Media models"),
    CHAT("Chat and agent"),
    APPROVALS("Tool approvals"),
    BRAIN("Memory, soul and skills"),
    SOUL("SOUL.md"),
    MEMORY("MEMORY.md"),
    SKILL("Skill"),
    NETWORK("Network"),
    MCP("MCP servers"),
    SSH("SSH hosts"),
    SECRETS("Secrets"),
    NOTIFICATIONS("Notifications"),
    TIME_ZONE("Time zone"),
    APPEARANCE("Appearance"),
    STATUS("Server status"),
    ;

    val parent: Page? get() = if (this == SOUL || this == MEMORY || this == SKILL) BRAIN else null
}

/** Each server field is null until its page has loaded it. */
data class SettingsState(
    val page: Page? = null,
    val display: Display = Display(),
    val loading: Boolean = false,
    val saving: Boolean = false,
    val error: String? = null,
    /** Good news about the last action, such as a passed connection test. */
    val message: String? = null,
    val settings: ServerSettings? = null,
    val presets: List<Preset> = emptyList(),
    val models: Map<String, List<ModelInfo>> = emptyMap(),
    val loadingModels: Boolean = false,
    val soul: String? = null,
    val memory: Memory? = null,
    val skills: List<Skill>? = null,
    /** The skill being edited. A new one has an empty name. */
    val skill: Skill? = null,
    val allow: List<AllowEntry>? = null,
    val audit: List<AuditEntry>? = null,
    val mcp: List<McpServer>? = null,
    val mcpStatus: Map<String, McpStatus> = emptyMap(),
    val ssh: SshStatus? = null,
    val secrets: List<Secret>? = null,
    val notifications: Notifications? = null,
    val timeZones: TimeZones? = null,
    val status: ServerStatus? = null,
)

/** Everything behind the settings screens. */
class SettingsModel(
    parent: CoroutineScope,
    private val client: () -> JammyClient?,
    private val displayStore: DisplayStore = DisplayStore.None,
    private val onSignedOut: () -> Unit = {},
    private val onProviders: (List<Provider>) -> Unit = {},
    initial: SettingsState = SettingsState(display = displayStore.load()),
) {
    // Its own job, so signing out can drop every request still in flight.
    private val job = SupervisorJob(parent.coroutineContext.job)
    private val scope = CoroutineScope(parent.coroutineContext + job)
    private val writes = Mutex()
    private var reads = 0

    private val _state = MutableStateFlow(initial)
    val state: StateFlow<SettingsState> = _state.asStateFlow()

    private fun set(change: (SettingsState) -> SettingsState) = _state.update(change)

    /** Forgets the server's data, keeping how this phone looks. */
    fun reset() {
        job.cancelChildren()
        set { SettingsState(display = it.display) }
    }

    fun open(page: Page) {
        set { it.copy(page = page, error = null, message = null) }
        load(page)
    }

    fun back() = set { it.copy(page = it.page?.parent, error = null, message = null) }

    fun close() = set { it.copy(page = null, error = null, message = null) }

    fun clearNotes() = set { it.copy(error = null, message = null) }

    fun setDisplay(display: Display) {
        displayStore.save(display)
        set { it.copy(display = display) }
    }

    private fun failed(e: Exception) {
        if (e is ApiException && e.status == 401) onSignedOut()
        else set { it.copy(error = e.message ?: "Something went wrong.") }
    }

    private fun launch(block: suspend (JammyClient) -> Unit) {
        val current = client() ?: return
        scope.launch {
            try {
                block(current)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                failed(e)
            }
        }
    }

    /**
     * Reads take their turn among the changes, so an answer that was slow to
     * come cannot replace what a later change returned. Anything slow that no
     * change depends on is fetched outside the turn.
     */
    private fun read(block: suspend (JammyClient) -> Unit) = launch {
        reads++
        set { s -> s.copy(loading = true) }
        try {
            writes.withLock { block(it) }
        } finally {
            if (--reads == 0) set { s -> s.copy(loading = false) }
        }
    }

    /** Changes are made one at a time, so each one builds on the last. */
    private fun write(done: () -> Unit = {}, block: suspend (JammyClient) -> Unit) = launch {
        writes.withLock {
            set { s -> s.copy(saving = true, error = null, message = null) }
            try {
                block(it)
                done()
            } finally {
                set { s -> s.copy(saving = false) }
            }
        }
    }

    fun load(page: Page) {
        when (page) {
            Page.MODELS, Page.MEDIA, Page.CHAT, Page.APPROVALS -> read { current ->
                val settings = current.serverSettings()
                applySettings(settings)
                if (page != Page.CHAT) launch { fetchModels(it, settings.providers.orEmpty(), refresh = false) }
                // Only the provider form needs these, so a failure costs nothing.
                if (page == Page.MODELS) {
                    val presets = runCatching { current.presets() }.getOrDefault(emptyList())
                    set { it.copy(presets = presets) }
                }
            }
            Page.BRAIN -> read { current ->
                val skills = current.skills()
                set { it.copy(skills = skills) }
            }
            Page.SOUL -> {
                // Never edit a copy left from before.
                set { it.copy(soul = null) }
                read { current ->
                    val soul = current.soul().content
                    set { it.copy(soul = soul) }
                }
            }
            Page.MEMORY -> {
                set { it.copy(memory = null) }
                read { current ->
                    val memory = current.memory()
                    set { it.copy(memory = memory) }
                }
            }
            Page.SKILL -> {}
            Page.NETWORK -> read { loadNetwork(it) }
            Page.MCP -> read { current ->
                val servers = current.mcpServers()
                set { it.copy(mcp = servers) }
                launch { loadMcpStatus(it) }
            }
            Page.SSH -> read { current ->
                val ssh = current.sshHosts()
                set { it.copy(ssh = ssh) }
            }
            Page.SECRETS -> read { current ->
                val secrets = current.secrets()
                set { it.copy(secrets = secrets) }
            }
            Page.NOTIFICATIONS -> read { current ->
                val notifications = current.notifications()
                set { it.copy(notifications = notifications) }
            }
            Page.TIME_ZONE -> read { current ->
                val zones = current.timeZones()
                set { it.copy(timeZones = zones) }
            }
            Page.STATUS -> {
                set { it.copy(status = null) }
                read { current ->
                    val status = current.serverStatus()
                    set { it.copy(status = status) }
                }
            }
            Page.APPEARANCE -> {}
        }
    }

    private fun applySettings(settings: ServerSettings) {
        set { it.copy(settings = settings) }
        onProviders(settings.providers.orEmpty().map { Provider(it.name, it.configured, it.models) })
    }

    // Models and providers

    private suspend fun fetchModels(current: JammyClient, providers: List<ProviderInfo>, refresh: Boolean) {
        val configured = providers.filter { it.configured }
        if (configured.isEmpty()) return
        set { it.copy(loadingModels = true) }
        try {
            val fetched = coroutineScope {
                configured.map { p -> async { p.name to runCatching { current.providerModels(p.name, refresh) }.getOrNull() } }
                    .map { it.await() }
            }
            set { s -> s.copy(models = s.models + fetched.mapNotNull { (name, list) -> list?.let { name to it } }) }
        } finally {
            set { it.copy(loadingModels = false) }
        }
    }

    fun refreshModels() {
        val providers = state.value.settings?.providers.orEmpty()
        launch { fetchModels(it, providers, refresh = true) }
    }

    fun change(fields: JsonObjectBuilder.() -> Unit) = write { applySettings(it.putSettings(buildJsonObject(fields))) }

    fun setApproval(tool: String, mode: String) = write { current ->
        // The server replaces the whole map, so merge with its latest.
        val merged = current.serverSettings().approvals.orEmpty() + (tool to mode)
        val body: JsonObject = buildJsonObject {
            put("approvals", buildJsonObject { merged.forEach { (k, v) -> put(k, v) } })
        }
        applySettings(current.putSettings(body))
    }

    fun saveProvider(name: String, apiKey: String, baseUrl: String, models: List<String>, done: () -> Unit) = write(done) { current ->
        val settings = current.putProvider(name, apiKey.ifBlank { null }, baseUrl, models)
        applySettings(settings)
        launch { fetchModels(it, settings.providers.orEmpty().filter { p -> p.name == name }, refresh = true) }
    }

    fun deleteProvider(name: String) = write { current ->
        applySettings(current.deleteProvider(name))
        set { it.copy(models = it.models - name) }
    }

    // Memory, soul and skills

    fun saveSoul(content: String) = write { current ->
        current.putSoul(content)
        set { it.copy(soul = content, message = "Saved.") }
    }

    fun saveMemory(content: String) = write { current ->
        current.putMemory(content)
        set { it.copy(memory = it.memory?.copy(content = content), message = "Saved.") }
    }

    fun newSkill() = set { it.copy(page = Page.SKILL, skill = Skill(""), error = null, message = null) }

    fun openSkill(name: String) {
        set { it.copy(page = Page.SKILL, skill = null, error = null, message = null) }
        read { current ->
            val skill = current.skill(name)
            set { it.copy(skill = skill) }
        }
    }

    fun saveSkill(name: String, description: String, body: String) = write { current ->
        current.putSkill(name, description, body)
        val skills = current.skills()
        set { it.copy(skills = skills, skill = Skill(name, description, body), message = "Saved.") }
    }

    fun deleteSkill(name: String) = write { current ->
        current.deleteSkill(name)
        set { it.copy(skills = it.skills?.filterNot { k -> k.name == name }, page = Page.BRAIN, skill = null) }
    }

    // Network

    private suspend fun loadNetwork(current: JammyClient) {
        val allow = current.allowlist()
        val audit = current.audit()
        set { it.copy(allow = allow, audit = audit) }
    }

    fun allow(domain: String, done: () -> Unit = {}) = write(done) {
        it.allow(domain.trim().lowercase())
        loadNetwork(it)
    }

    fun disallow(domain: String) = write {
        it.disallow(domain)
        loadNetwork(it)
    }

    // MCP

    private suspend fun loadMcpStatus(current: JammyClient) {
        // Best effort: the list is still useful without it.
        val status = try {
            current.mcpStatus()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            return
        }
        set { it.copy(mcpStatus = status.associateBy(McpStatus::name)) }
    }

    fun testMcp(name: String, url: String, headers: Map<String, String>) = write { current ->
        val result = current.testMcp(name, url, headers)
        set {
            if (result.ok) it.copy(message = "Connected: ${result.toolCount} tools, ${result.resourceCount} resources.")
            else it.copy(error = result.error ?: "Connection test failed.")
        }
    }

    fun saveMcp(name: String, url: String, headers: Map<String, String>, done: () -> Unit) = write(done) { current ->
        val others = current.mcpServers().filterNot { it.name == name }
        val saved = current.putMcpServers(others + McpServer(name, url), changed = name, headers = headers)
        set { it.copy(mcp = saved) }
        loadMcpStatus(current)
    }

    fun removeMcp(name: String) = write { current ->
        val saved = current.putMcpServers(current.mcpServers().filterNot { it.name == name })
        set { it.copy(mcp = saved, mcpStatus = it.mcpStatus - name) }
    }

    fun refreshMcp(name: String) = write {
        it.refreshMcp(name)
        set { s -> s.copy(message = "Refreshed $name.") }
        loadMcpStatus(it)
    }

    fun reconnectMcp(name: String) = write {
        it.reconnectMcp(name)
        set { s -> s.copy(message = "Reconnected $name.") }
        loadMcpStatus(it)
    }

    // SSH and secrets

    fun setSshApproval(host: String, approval: String) = write { current ->
        val hosts = current.sshHosts().hosts.orEmpty()
        val approvals = (hosts.associate { it.name to it.approval } + (host to approval))
            .filterValues { it == "ask" || it == "auto" }
        current.putSshApprovals(approvals)
        val ssh = current.sshHosts()
        set { it.copy(ssh = ssh) }
    }

    fun saveSecret(name: String, hosts: List<String>, value: String, done: () -> Unit) = write(done) { current ->
        val secrets = current.putSecret(name, hosts, value.ifEmpty { null })
        set { it.copy(secrets = secrets) }
    }

    fun deleteSecret(name: String) = write { current ->
        val secrets = current.deleteSecret(name)
        set { it.copy(secrets = secrets) }
    }

    // Notifications and time zone

    fun saveNotifications(url: String, token: String, publicUrl: String) = write { current ->
        val saved = current.putNotifications(url.trim(), token.ifBlank { null }, publicUrl.trim())
        set { it.copy(notifications = saved, message = "Saved.") }
    }

    fun testNotification() = write {
        it.testNotification()
        set { s -> s.copy(message = "Test sent.") }
    }

    fun chooseTimeZone(choice: String) = write { current ->
        val zones = current.chooseTimeZone(choice)
        set { it.copy(timeZones = zones) }
    }
}
