package dev.aaronburt.jammy.settings

import dev.aaronburt.jammy.net.ApiJson
import dev.aaronburt.jammy.net.JammyClient
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

// The settings endpoints of docs/API.md, in the shapes of ui/src/api.ts.

@Serializable
data class ProviderInfo(
    val name: String,
    val configured: Boolean = false,
    @SerialName("key_hint") val keyHint: String = "",
    @SerialName("base_url") val baseUrl: String = "",
    val models: List<String>? = null,
)

@Serializable
data class Media(
    val vision: String = "",
    val ocr: String = "",
    @SerialName("audio_in") val audioIn: String = "",
    @SerialName("audio_in_mode") val audioInMode: String = "",
    @SerialName("audio_out") val audioOut: String = "",
    @SerialName("audio_out_voice") val audioOutVoice: String = "",
)

@Serializable
data class ServerSettings(
    @SerialName("default_provider") val defaultProvider: String = "",
    @SerialName("default_model") val defaultModel: String = "",
    val fallbacks: List<String>? = null,
    @SerialName("goal_steps") val goalSteps: Int = 0,
    @SerialName("goal_extend_steps") val goalExtendSteps: Int = 0,
    @SerialName("goal_max_extensions") val goalMaxExtensions: Int = 0,
    @SerialName("heartbeat_minutes") val heartbeatMinutes: Int = 0,
    @SerialName("custom_introductions") val customIntroductions: Boolean = false,
    @SerialName("reasoning_effort") val reasoningEffort: String = "",
    @SerialName("goal_reasoning") val goalReasoning: String = "highest",
    @SerialName("compact_limit") val compactLimit: Int = 0,
    val media: Media? = null,
    @SerialName("classifier_model") val classifierModel: String? = null,
    @SerialName("classifier_reasoning") val classifierReasoning: String? = null,
    val approvals: Map<String, String>? = null,
    val providers: List<ProviderInfo>? = null,
)

@Serializable
data class Preset(val id: String, val label: String = "", @SerialName("base_url") val baseUrl: String? = null)

@Serializable
data class ModelInfo(
    val id: String,
    @SerialName("input_modalities") val inputModalities: List<String>? = null,
    @SerialName("output_modalities") val outputModalities: List<String>? = null,
)

@Serializable
private data class ModelList(val models: List<ModelInfo>? = null)

@Serializable
data class Workspace(val status: String = "")

@Serializable
data class ServerStatus(
    val core: String = "",
    val workspace: Workspace? = null,
    @SerialName("workspace_error") val workspaceError: String? = null,
    val search: String = "",
    val browser: String = "",
)

@Serializable
data class McpServer(val name: String, val url: String = "")

@Serializable
private data class McpServers(val servers: List<McpServer>? = null)

@Serializable
data class McpStatus(
    val name: String,
    val state: String = "",
    @SerialName("last_failure") val lastFailure: String? = null,
    @SerialName("tool_count") val toolCount: Int = 0,
    @SerialName("resource_count") val resourceCount: Int = 0,
)

@Serializable
private data class McpStatuses(val servers: List<McpStatus>? = null)

@Serializable
data class McpTest(
    val ok: Boolean = false,
    @SerialName("tool_count") val toolCount: Int = 0,
    @SerialName("resource_count") val resourceCount: Int = 0,
    val error: String? = null,
)

@Serializable
data class SshHost(val name: String, val description: String = "", val approval: String = "")

@Serializable
data class SshStatus(val enabled: Boolean = false, val hosts: List<SshHost>? = null, val error: String? = null)

@Serializable
data class Secret(val name: String, val hint: String = "", val hosts: List<String>? = null)

@Serializable
private data class Secrets(val secrets: List<Secret>? = null)

@Serializable
data class Notifications(
    val url: String = "",
    @SerialName("has_token") val hasToken: Boolean = false,
    @SerialName("public_url") val publicUrl: String = "",
)

@Serializable
data class TimeZones(val zone: String = "", val choice: String = "", val detected: String = "")

@Serializable
data class Memory(val content: String = "", val cap: Int = 8192)

@Serializable
data class Soul(val content: String = "")

@Serializable
data class Skill(val name: String, val description: String = "", val body: String = "")

@Serializable
data class AllowEntry(val domain: String, @SerialName("added_by") val addedBy: String = "")

@Serializable
data class AuditEntry(
    val id: Long,
    val source: String = "",
    val method: String = "",
    val domain: String = "",
    val allowed: Boolean = false,
    @SerialName("created_at") val createdAt: String = "",
)

private inline fun <reified T> decode(text: String): T = ApiJson.decodeFromString<T>(text)

private fun strings(values: List<String>) = buildJsonArray { values.forEach { add(JsonPrimitive(it)) } }

internal suspend fun JammyClient.serverSettings(): ServerSettings = decode(call("GET", listOf("api", "settings")))

/** Changes only the fields named in [change]. */
internal suspend fun JammyClient.putSettings(change: JsonObject): ServerSettings =
    decode(call("PUT", listOf("api", "settings"), change))

internal suspend fun JammyClient.presets(): List<Preset> =
    ApiJson.decodeFromString(ListSerializer(Preset.serializer()), call("GET", listOf("api", "provider-presets")))

/** A null [apiKey] keeps the stored one. */
internal suspend fun JammyClient.putProvider(name: String, apiKey: String?, baseUrl: String, models: List<String>): ServerSettings {
    val body = buildJsonObject {
        apiKey?.let { put("api_key", it) }
        put("base_url", baseUrl)
        put("models", strings(models))
    }
    return decode(call("PUT", listOf("api", "providers", name), body))
}

internal suspend fun JammyClient.deleteProvider(name: String): ServerSettings =
    decode(call("DELETE", listOf("api", "providers", name)))

internal suspend fun JammyClient.providerModels(name: String, refresh: Boolean): List<ModelInfo> {
    val query = if (refresh) mapOf("refresh" to "1") else emptyMap()
    return decode<ModelList>(call("GET", listOf("api", "providers", name, "models"), query = query)).models.orEmpty()
}

internal suspend fun JammyClient.serverStatus(): ServerStatus = decode(call("GET", listOf("api", "status")))

internal suspend fun JammyClient.mcpServers(): List<McpServer> = decode<McpServers>(call("GET", listOf("api", "mcp"))).servers.orEmpty()

internal suspend fun JammyClient.mcpStatus(): List<McpStatus> =
    decode<McpStatuses>(call("GET", listOf("api", "mcp", "status"))).servers.orEmpty()

private fun mcpJson(name: String, url: String, headers: Map<String, String>) = buildJsonObject {
    put("name", name)
    put("url", url)
    // Left out, the server keeps the headers it has for this name and URL.
    if (headers.isNotEmpty()) put("headers", buildJsonObject { headers.forEach { (k, v) -> put(k, v) } })
}

/**
 * Replaces the list. The server never sends headers back, so only [changed]
 * carries any; it keeps those of the others.
 */
internal suspend fun JammyClient.putMcpServers(
    servers: List<McpServer>,
    changed: String? = null,
    headers: Map<String, String> = emptyMap(),
): List<McpServer> {
    val body = buildJsonObject {
        put("servers", buildJsonArray { servers.forEach { add(mcpJson(it.name, it.url, if (it.name == changed) headers else emptyMap())) } })
    }
    return decode<McpServers>(call("PUT", listOf("api", "mcp"), body)).servers.orEmpty()
}

internal suspend fun JammyClient.testMcp(name: String, url: String, headers: Map<String, String>): McpTest =
    decode(call("POST", listOf("api", "mcp", "test"), mcpJson(name, url, headers)))

internal suspend fun JammyClient.refreshMcp(name: String) {
    call("POST", listOf("api", "mcp", name, "refresh"))
}

internal suspend fun JammyClient.reconnectMcp(name: String) {
    call("POST", listOf("api", "mcp", name, "reconnect"))
}

internal suspend fun JammyClient.sshHosts(): SshStatus = decode(call("GET", listOf("api", "ssh", "hosts")))

internal suspend fun JammyClient.putSshApprovals(approvals: Map<String, String>) {
    val body = buildJsonObject { put("approvals", buildJsonObject { approvals.forEach { (k, v) -> put(k, v) } }) }
    call("PUT", listOf("api", "ssh", "approvals"), body)
}

internal suspend fun JammyClient.secrets(): List<Secret> = decode<Secrets>(call("GET", listOf("api", "secrets"))).secrets.orEmpty()

/** A null [value] keeps the stored one. No call ever returns a value. */
internal suspend fun JammyClient.putSecret(name: String, hosts: List<String>, value: String?): List<Secret> {
    val body = buildJsonObject {
        put("hosts", strings(hosts))
        value?.let { put("value", it) }
    }
    return decode<Secrets>(call("PUT", listOf("api", "secrets", name), body)).secrets.orEmpty()
}

internal suspend fun JammyClient.deleteSecret(name: String): List<Secret> =
    decode<Secrets>(call("DELETE", listOf("api", "secrets", name))).secrets.orEmpty()

internal suspend fun JammyClient.notifications(): Notifications = decode(call("GET", listOf("api", "notifications")))

/** A null [token] keeps the stored one, unless the topic address changed. */
internal suspend fun JammyClient.putNotifications(url: String, token: String?, publicUrl: String): Notifications {
    val body = buildJsonObject {
        put("url", url)
        put("public_url", publicUrl)
        token?.let { put("token", it) }
    }
    return decode(call("PUT", listOf("api", "notifications"), body))
}

internal suspend fun JammyClient.testNotification() {
    call("POST", listOf("api", "notifications", "test"))
}

internal suspend fun JammyClient.timeZones(): TimeZones = decode(call("GET", listOf("api", "timezone")))

/** An empty [choice] follows the device again. */
internal suspend fun JammyClient.chooseTimeZone(choice: String): TimeZones =
    decode(call("PUT", listOf("api", "timezone"), buildJsonObject { put("choice", choice) }))

internal suspend fun JammyClient.soul(): Soul = decode(call("GET", listOf("api", "soul")))

internal suspend fun JammyClient.putSoul(content: String) {
    call("PUT", listOf("api", "soul"), buildJsonObject { put("content", content) })
}

internal suspend fun JammyClient.heartbeat(): Soul = decode(call("GET", listOf("api", "heartbeat")))

internal suspend fun JammyClient.putHeartbeat(content: String) {
    call("PUT", listOf("api", "heartbeat"), buildJsonObject { put("content", content) })
}

internal suspend fun JammyClient.memory(): Memory = decode(call("GET", listOf("api", "memory")))

internal suspend fun JammyClient.putMemory(content: String) {
    call("PUT", listOf("api", "memory"), buildJsonObject { put("content", content) })
}

internal suspend fun JammyClient.skills(): List<Skill> =
    ApiJson.decodeFromString(ListSerializer(Skill.serializer()), call("GET", listOf("api", "skills")))

internal suspend fun JammyClient.skill(name: String): Skill = decode(call("GET", listOf("api", "skills", name)))

internal suspend fun JammyClient.putSkill(name: String, description: String, body: String) {
    val json = buildJsonObject {
        put("description", description)
        put("body", body)
    }
    call("PUT", listOf("api", "skills", name), json)
}

internal suspend fun JammyClient.deleteSkill(name: String) {
    call("DELETE", listOf("api", "skills", name))
}

internal suspend fun JammyClient.allowlist(): List<AllowEntry> =
    ApiJson.decodeFromString(ListSerializer(AllowEntry.serializer()), call("GET", listOf("api", "egress", "allowlist")))

internal suspend fun JammyClient.allow(domain: String) {
    call("POST", listOf("api", "egress", "allowlist"), buildJsonObject { put("domain", domain) })
}

internal suspend fun JammyClient.disallow(domain: String) {
    call("DELETE", listOf("api", "egress", "allowlist", domain))
}

internal suspend fun JammyClient.audit(): List<AuditEntry> = ApiJson.decodeFromString(
    ListSerializer(AuditEntry.serializer()),
    call("GET", listOf("api", "egress", "audit"), query = mapOf("limit" to "100")),
)
