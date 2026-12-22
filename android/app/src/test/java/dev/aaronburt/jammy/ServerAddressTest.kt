package dev.aaronburt.jammy

import dev.aaronburt.jammy.net.ServerAddress
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ServerAddressTest {
    private fun parsed(input: String) = ServerAddress.parse(input).getOrThrow().toString()

    @Test
    fun aBareHostMeansHttpsAndOnlyTheOriginIsKept() {
        assertEquals("https://jammy.example.com/", parsed(" jammy.example.com "))
        assertEquals("https://jammy.example.com:8443/", parsed("https://jammy.example.com:8443/#id=1"))
    }

    @Test
    fun plainHttpOnlyOnPrivateNetworks() {
        for (address in listOf("http://10.0.2.2:8080", "http://192.168.1.5", "http://100.101.102.103", "http://nas:8080", "http://jam.tail1234.ts.net", "http://[::1]:8080")) {
            assertTrue(address, ServerAddress.parse(address).isSuccess)
        }
        for (address in listOf("http://jammy.example.com", "http://8.8.8.8", "http://172.32.0.1", "http://100.200.0.1", "http://10.0.0.1.evil.com", "http://[2001:db8::1]")) {
            assertFalse(address, ServerAddress.parse(address).isSuccess)
        }
    }

    @Test
    fun credentialsInTheAddressAreRefused() {
        assertFalse(ServerAddress.parse("https://me:pw@jammy.example.com").isSuccess)
    }

    @Test
    fun headers() {
        val ok = ServerAddress.parseHeaders("CF-Access-Client-Id: abc\n\nX-Other: d:e").getOrThrow()
        assertEquals(listOf("CF-Access-Client-Id" to "abc", "X-Other" to "d:e"), ok)
        for (bad in listOf("no colon", "Cookie: a=b", "Host: x", "bad name: v", "Empty:")) {
            assertFalse(bad, ServerAddress.parseHeaders(bad).isSuccess)
        }
    }
}
