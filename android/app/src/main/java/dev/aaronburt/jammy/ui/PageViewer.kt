package dev.aaronburt.jammy.ui

import android.annotation.SuppressLint
import android.net.Uri
import android.webkit.JavascriptInterface
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import dev.aaronburt.jammy.Actions
import dev.aaronburt.jammy.AppState
import dev.aaronburt.jammy.PageState
import java.io.ByteArrayInputStream

/*
 * HTML written by the agent is hostile. It is shown the way the web UI's sandbox
 * shows it: scripts run, but the page has no origin, no network and no storage.
 * The app fetches the page itself and hands the bytes to the web view, which
 * never talks to the Jammy server and never holds the session.
 */

/** A name that never resolves; the request for it is answered here. */
internal const val PAGE_URL = "https://jammy-page.invalid/"

private const val CONTENT_RULES = "default-src 'none'; img-src data: blob:; font-src data:; media-src data: blob:; " +
    "style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'none'; form-action 'none'; base-uri 'none'"

/** The same policy the server sends with these pages (internal/server/upload.go). */
internal const val PAGE_POLICY = "sandbox allow-scripts; $CONTENT_RULES"

/** Passes what a page posts to `parent` (itself, here) on to the app, for saving. */
private const val SAVE_BRIDGE = "<script>addEventListener(\"message\",function(e){var d=e.data;" +
    "if(d&&typeof d===\"object\"&&\"jammyState\" in d){var s=JSON.stringify(d.jammyState);" +
    "if(s!==undefined)JammyApp.save(s)}})</script>"

/**
 * Puts the policy, and for a pinned app the save bridge, ahead of everything in
 * the page. A doctype stays first so the page keeps its rendering mode.
 */
internal fun preparePage(html: String, saves: Boolean): String {
    val head = "<meta http-equiv=\"Content-Security-Policy\" content=\"$CONTENT_RULES\">" + if (saves) SAVE_BRIDGE else ""
    val body = html.trimStart(' ', '\t', '\r', '\n', '\uFEFF')
    val end = if (body.startsWith("<!doctype", ignoreCase = true)) body.indexOf('>') else -1
    return if (end < 0) head + body else body.substring(0, end + 1) + head + body.substring(end + 1)
}

private class SaveBridge(private val save: (String) -> Unit) {
    @JavascriptInterface
    fun save(json: String) {
        // Anything far over the limit is cut here, so it is refused without being copied around.
        save.invoke(if (json.length > 70_000) json.substring(0, 70_000) else json)
    }
}

private class PageClient(
    private val document: () -> ByteArray,
    private val onLink: (String) -> Unit,
    private val onGone: () -> Unit,
) : WebViewClient() {
    override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse {
        if (request.isForMainFrame && request.url.toString() == PAGE_URL) {
            val headers = mapOf("Content-Security-Policy" to PAGE_POLICY, "X-Content-Type-Options" to "nosniff", "Cache-Control" to "no-store")
            return WebResourceResponse("text/html", "utf-8", 200, "OK", headers, ByteArrayInputStream(document()))
        }
        // Nothing else is ever fetched.
        return WebResourceResponse("text/plain", "utf-8", 403, "Blocked", emptyMap(), ByteArrayInputStream(ByteArray(0)))
    }

    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
        val url: Uri = request.url
        // A link to a part of this page.
        if (url.toString().substringBefore('#') == PAGE_URL) return false
        // The page cannot go anywhere itself. A tapped link is offered to the person.
        if (request.hasGesture() && url.scheme?.lowercase() in setOf("http", "https", "mailto")) onLink(url.toString())
        return true
    }

    override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
        onGone()
        return true
    }
}

@SuppressLint("SetJavaScriptEnabled")
@Composable
private fun SandboxedPage(html: String, onSave: ((String) -> Unit)?, onLink: (String) -> Unit, onGone: () -> Unit) {
    val current by rememberUpdatedState(html)
    AndroidView(
        modifier = Modifier.fillMaxSize(),
        factory = { context ->
            WebView(context).apply {
                settings.javaScriptEnabled = true
                settings.allowFileAccess = false
                settings.allowContentAccess = false
                settings.domStorageEnabled = false
                settings.blockNetworkLoads = true
                settings.cacheMode = WebSettings.LOAD_NO_CACHE
                settings.setGeolocationEnabled(false)
                settings.builtInZoomControls = true
                settings.displayZoomControls = false
                if (onSave != null) addJavascriptInterface(SaveBridge(onSave), "JammyApp")
                webViewClient = PageClient({ preparePage(current, onSave != null).encodeToByteArray() }, onLink, onGone)
                loadUrl(PAGE_URL)
            }
        },
        onRelease = { it.destroy() },
    )
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PageScreen(state: AppState, page: PageState, actions: Actions) {
    var link by remember { mutableStateOf<String?>(null) }
    var gone by remember(page.appId, page.rev) { mutableStateOf(false) }
    Scaffold(
        topBar = {
            TopAppBar(
                navigationIcon = {
                    IconButton(onClick = actions::closePage) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back") }
                },
                title = { Text(page.title, maxLines = 1, overflow = TextOverflow.Ellipsis) },
            )
        },
        snackbarHost = { Notice(state, actions) },
    ) { padding ->
        Box(Modifier.fillMaxSize().padding(padding), Alignment.Center) {
            val html = page.html
            val error = page.error ?: if (gone) "This page stopped working." else null
            when {
                error != null -> Text(error, Modifier.padding(16.dp), color = MaterialTheme.colorScheme.error)
                html == null -> CircularProgressIndicator()
                // Saving refetches the page, which must not reload what is on screen.
                else -> key(page.appId, page.rev) {
                    SandboxedPage(
                        html,
                        onSave = page.appId?.let { id -> { json: String -> actions.savePage(id, json) } },
                        onLink = { link = it },
                        onGone = { gone = true },
                    )
                }
            }
        }
    }
    link?.let { url ->
        val browser = LocalUriHandler.current
        AlertDialog(
            onDismissRequest = { link = null },
            title = { Text("Open this link in your browser?") },
            text = { Text(url.take(500)) },
            confirmButton = {
                TextButton(onClick = {
                    link = null
                    runCatching { browser.openUri(url) }
                }) { Text("Open") }
            },
            dismissButton = { TextButton(onClick = { link = null }) { Text("Cancel") } },
        )
    }
}
