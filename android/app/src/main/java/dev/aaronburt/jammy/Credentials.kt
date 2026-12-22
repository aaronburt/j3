package dev.aaronburt.jammy

import android.content.Context
import android.security.KeyChain
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import okhttp3.OkHttpClient
import java.net.Socket
import java.security.KeyStore
import java.security.Principal
import java.security.PrivateKey
import java.security.cert.X509Certificate
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import javax.net.ssl.SSLContext
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509ExtendedKeyManager
import javax.net.ssl.X509TrustManager

/**
 * What the app remembers between launches: the server, the session cookie and
 * any extra headers, the last two encrypted with a key held by the Android
 * Keystore. Passwords and access keys are deliberately not among them.
 */
open class Credentials(context: Context) {
    private val prefs = context.getSharedPreferences("jammy", Context.MODE_PRIVATE)

    var address: String
        get() = prefs.getString("address", "").orEmpty()
        set(value) = prefs.edit().putString("address", value).apply()

    var username: String
        get() = prefs.getString("username", "").orEmpty()
        set(value) = prefs.edit().putString("username", value).apply()

    var certificate: String?
        get() = prefs.getString("certificate", null)
        set(value) = prefs.edit().putString("certificate", value).apply()

    var cookie: String?
        get() = open(prefs.getString("cookie", null))
        set(value) = prefs.edit().putString("cookie", seal(value)).apply()

    var headers: String
        get() = open(prefs.getString("headers", null)).orEmpty()
        set(value) = prefs.edit().putString("headers", seal(value.ifBlank { null })).apply()

    private fun key(): SecretKey {
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (store.getKey(ALIAS, null) as? SecretKey)?.let { return it }
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        generator.init(
            KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .build(),
        )
        return generator.generateKey()
    }

    protected open fun seal(value: String?): String? {
        if (value == null) return null
        val cipher = Cipher.getInstance("AES/GCM/NoPadding").apply { init(Cipher.ENCRYPT_MODE, key()) }
        return Base64.encodeToString(cipher.iv + cipher.doFinal(value.toByteArray()), Base64.NO_WRAP)
    }

    protected open fun open(sealed: String?): String? = runCatching {
        val bytes = Base64.decode(sealed!!, Base64.NO_WRAP)
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, bytes, 0, 12))
        String(cipher.doFinal(bytes, 12, bytes.size - 12))
    }.getOrNull()

    private companion object {
        const val ALIAS = "jammy-credentials"
    }
}

/** An HTTP client that presents the chosen KeyChain certificate (mTLS). Blocks. */
fun httpClient(context: Context, alias: String?): OkHttpClient {
    if (alias == null) return OkHttpClient()
    val key = KeyChain.getPrivateKey(context, alias) ?: return OkHttpClient()
    val chain = KeyChain.getCertificateChain(context, alias) ?: return OkHttpClient()
    val trust = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm())
        .apply { init(null as KeyStore?) }
        .trustManagers.filterIsInstance<X509TrustManager>().first()
    val keys = object : X509ExtendedKeyManager() {
        override fun chooseClientAlias(keyType: Array<out String>?, issuers: Array<out Principal>?, socket: Socket?) = alias
        override fun getCertificateChain(a: String?): Array<X509Certificate> = chain
        override fun getPrivateKey(a: String?): PrivateKey = key
        override fun getClientAliases(keyType: String?, issuers: Array<out Principal>?) = arrayOf(alias)
        override fun getServerAliases(keyType: String?, issuers: Array<out Principal>?): Array<String>? = null
        override fun chooseServerAlias(keyType: String?, issuers: Array<out Principal>?, socket: Socket?): String? = null
    }
    val ssl = SSLContext.getInstance("TLS").apply { init(arrayOf(keys), arrayOf(trust), null) }
    return OkHttpClient.Builder().sslSocketFactory(ssl.socketFactory, trust).build()
}
