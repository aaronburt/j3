package dev.aaronburt.jammy.settings

import dev.aaronburt.jammy.net.ApiJson
import dev.aaronburt.jammy.net.JammyClient
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonObjectBuilder
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

// The account endpoints of docs/API.md, in the shapes of ui/src/account.ts.
// They take the app's session: no API key can use them. Times are Unix seconds.

@Serializable
data class Passkey(
    val id: String,
    val name: String = "",
    @SerialName("created_at") val createdAt: Long = 0,
    @SerialName("last_used_at") val lastUsedAt: Long = 0,
)

@Serializable
data class ApiKey(
    val id: String,
    val name: String = "",
    val scope: String = "",
    val hint: String = "",
    @SerialName("created_at") val createdAt: Long = 0,
    @SerialName("last_used_at") val lastUsedAt: Long = 0,
    @SerialName("expires_at") val expiresAt: Long = 0,
    /** Only in the answer that creates or rotates the key. */
    val key: String = "",
)

@Serializable
data class Device(
    val id: String,
    val name: String = "",
    val method: String = "",
    @SerialName("created_at") val createdAt: Long = 0,
    @SerialName("last_seen_at") val lastSeenAt: Long = 0,
    val current: Boolean = false,
)

@Serializable
data class Account(
    val account: Boolean = false,
    val username: String = "",
    val totp: Boolean = false,
    @SerialName("recovery_codes_left") val recoveryCodes: Int = 0,
    val passkeys: List<Passkey>? = null,
    val keys: List<ApiKey>? = null,
    val devices: List<Device>? = null,
)

/** A new authenticator secret, not in force until a code from it is confirmed. */
@Serializable
data class TotpSetup(val secret: String, val uri: String = "")

@Serializable
private data class RecoveryCodes(@SerialName("recovery_codes") val codes: List<String>? = null)

private fun body(current: String? = null, more: JsonObjectBuilder.() -> Unit = {}): JsonObject = buildJsonObject {
    current?.let { put("current", it) }
    more()
}

internal suspend fun JammyClient.account(): Account = ApiJson.decodeFromString(call("GET", listOf("api", "account")))

/** Creates the account, where [current] is the access key, or changes it. */
internal suspend fun JammyClient.putAccount(username: String, password: String, current: String) {
    call("PUT", listOf("api", "account"), body(current) {
        put("username", username)
        put("password", password)
    })
}

internal suspend fun JammyClient.startTotp(current: String): TotpSetup =
    ApiJson.decodeFromString(call("POST", listOf("api", "account", "totp"), body(current)))

/** Turns codes on and returns the recovery codes. */
internal suspend fun JammyClient.confirmTotp(code: String): List<String> = ApiJson.decodeFromString<RecoveryCodes>(
    call("PUT", listOf("api", "account", "totp"), body { put("code", code) }),
).codes.orEmpty()

internal suspend fun JammyClient.disableTotp(current: String) {
    call("DELETE", listOf("api", "account", "totp"), body(current))
}

internal suspend fun JammyClient.newRecoveryCodes(current: String): List<String> = ApiJson.decodeFromString<RecoveryCodes>(
    call("POST", listOf("api", "account", "recovery-codes"), body(current)),
).codes.orEmpty()

internal suspend fun JammyClient.removePasskey(id: String, current: String) {
    call("DELETE", listOf("api", "account", "passkeys", id), body(current))
}

internal suspend fun JammyClient.createKey(name: String, scope: String, expiresDays: Int, current: String): ApiKey =
    ApiJson.decodeFromString(
        call("POST", listOf("api", "account", "keys"), body(current) {
            put("name", name)
            put("scope", scope)
            put("expires_days", expiresDays)
        }),
    )

internal suspend fun JammyClient.rotateKey(id: String, current: String): ApiKey =
    ApiJson.decodeFromString(call("POST", listOf("api", "account", "keys", id, "rotate"), body(current)))

internal suspend fun JammyClient.revokeKey(id: String) {
    call("DELETE", listOf("api", "account", "keys", id))
}

internal suspend fun JammyClient.signOutDevice(id: String) {
    call("DELETE", listOf("api", "account", "devices", id))
}

/** Ends every session, this one included. API keys keep working. */
internal suspend fun JammyClient.logoutEverywhere() {
    call("POST", listOf("api", "auth", "logout-all"))
}
