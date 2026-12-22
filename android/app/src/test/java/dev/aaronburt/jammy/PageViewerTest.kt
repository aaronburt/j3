package dev.aaronburt.jammy

import dev.aaronburt.jammy.ui.PAGE_POLICY
import dev.aaronburt.jammy.ui.preparePage
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class PageViewerTest {
    @Test
    fun theAppSandboxMatchesTheServers() {
        val server = File("../../internal/server/upload.go").readText()
        assertEquals(Regex("const htmlUploadCSP = \"([^\"]*)\"").find(server)!!.groupValues[1], PAGE_POLICY)
    }

    @Test
    fun thePolicyComesAheadOfThePageButAfterItsDoctype() {
        val page = preparePage("\n<!DOCTYPE html><script>go()</script>", saves = false)
        assertTrue(page.startsWith("<!DOCTYPE html><meta http-equiv=\"Content-Security-Policy\""))
        assertTrue(page.indexOf("connect-src 'none'") < page.indexOf("go()"))
        assertTrue(preparePage("<p>hi</p>", saves = false).startsWith("<meta "))
    }

    @Test
    fun onlyAnAppGetsTheSaveBridge() {
        assertFalse("JammyApp" in preparePage("<p>hi</p>", saves = false))
        assertTrue("JammyApp.save" in preparePage("<p>hi</p>", saves = true))
    }
}
