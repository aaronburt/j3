package dev.aaronburt.jammy.net

import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

/** Parsing and checking of the server address the user types. */
object ServerAddress {
    /**
     * Returns the origin to talk to. A missing scheme means https, and plain
     * http is refused unless the host is on the local network or Tailscale.
     */
    fun parse(input: String): Result<HttpUrl> {
        val text = input.trim()
        if (text.isEmpty()) return fail("Enter your Jammy server's address.")
        val withScheme = if ("://" in text) text else "https://$text"
        val url = withScheme.toHttpUrlOrNull() ?: return fail("That is not a web address.")
        if (url.username.isNotEmpty() || url.password.isNotEmpty()) return fail("Leave the username and password out of the address.")
        if (!url.isHttps && !isPrivateHost(url.host)) {
            return fail("Plain http only works on your own network or Tailscale. Use https for ${url.host}.")
        }
        return Result.success(
            HttpUrl.Builder().scheme(url.scheme).host(url.host).port(url.port).build(),
        )
    }

    fun isPrivateHost(host: String): Boolean {
        val h = host.lowercase().trimEnd('.')
        if (h == "localhost" || listOf(".local", ".home.arpa", ".lan", ".ts.net").any(h::endsWith)) return true
        // IPv6: loopback, unique local (fc00::/7) and link local.
        if (':' in h) return h == "::1" || h.startsWith("fc") || h.startsWith("fd") || h.startsWith("fe80:")
        val parts = h.split('.')
        val octets = parts.mapNotNull { p -> p.toIntOrNull()?.takeIf { it in 0..255 } }
        if (parts.size == 4 && octets.size == 4) {
            val (a, b) = octets
            return a == 10 || a == 127 ||
                (a == 172 && b in 16..31) ||
                (a == 192 && b == 168) ||
                (a == 169 && b == 254) ||
                (a == 100 && b in 64..127)
        }
        // A bare name such as "nas" only resolves on the local network.
        return '.' !in h
    }

    /** Parses "Name: value" lines sent with every request, e.g. for an access proxy. */
    fun parseHeaders(input: String): Result<List<Pair<String, String>>> {
        val out = mutableListOf<Pair<String, String>>()
        for (line in input.lines()) {
            if (line.isBlank()) continue
            val name = line.substringBefore(':', "").trim()
            val value = line.substringAfter(':', "").trim()
            if (!name.matches(Regex("[A-Za-z0-9!#$%&'*+.^_`|~-]+")) || value.isEmpty() || value.any { it.code !in 32..126 }) {
                return fail("Write each header as Name: value.")
            }
            if (name.equals("Cookie", true) || name.equals("Host", true)) return fail("The $name header cannot be set.")
            out += name to value
        }
        return Result.success(out)
    }

    private fun <T> fail(message: String): Result<T> = Result.failure(IllegalArgumentException(message))
}
