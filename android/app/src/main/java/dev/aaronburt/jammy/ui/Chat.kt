package dev.aaronburt.jammy.ui

import android.graphics.BitmapFactory
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.InputChip
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.mikepenz.markdown.compose.LocalMarkdownComponents
import com.mikepenz.markdown.compose.MarkdownElement
import com.mikepenz.markdown.compose.components.markdownComponents
import com.mikepenz.markdown.m3.Markdown
import com.mikepenz.markdown.m3.markdownTypography
import com.mikepenz.markdown.model.markdownAnnotator
import com.mikepenz.markdown.model.rememberMarkdownState
import dev.aaronburt.jammy.Actions
import dev.aaronburt.jammy.AppState
import dev.aaronburt.jammy.ChatState
import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.Decision
import dev.aaronburt.jammy.net.Attachment
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.intellij.markdown.MarkdownElementTypes
import org.intellij.markdown.MarkdownTokenTypes

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ChatScreen(state: AppState, chat: ChatState, actions: Actions) {
    val session = state.sessions.firstOrNull { it.id == chat.id }
    var models by remember { mutableStateOf(false) }
    Scaffold(
        modifier = Modifier.imePadding(),
        topBar = {
            Column {
                TopAppBar(
                    navigationIcon = {
                        IconButton(onClick = actions::closeChat) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back") }
                    },
                    title = {
                        Column(Modifier.clickable { models = true }) {
                            Text(session?.title ?: "Chat", maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.titleMedium)
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text(
                                    session?.model.orEmpty(),
                                    style = MaterialTheme.typography.labelMedium,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                )
                                Icon(Icons.Filled.KeyboardArrowDown, "Change model", Modifier.size(16.dp))
                            }
                        }
                        DropdownMenu(expanded = models, onDismissRequest = { models = false }) {
                            for (provider in state.providers.filter { it.configured }) {
                                for (name in provider.models.orEmpty()) {
                                    DropdownMenuItem(
                                        text = { Text("${provider.name} · $name") },
                                        onClick = {
                                            models = false
                                            actions.setModel(provider.name, name)
                                        },
                                    )
                                }
                            }
                            DropdownMenuItem(text = { Text("Add models in web settings") }, onClick = {
                                models = false
                                actions.openWeb()
                            })
                        }
                    },
                )
                StatusBanner(state)
                if (chat.syncing || chat.transcript.running) LinearProgressIndicator(Modifier.fillMaxWidth())
            }
        },
        bottomBar = { Composer(chat, actions) },
        snackbarHost = { Notice(state, actions) },
    ) { padding ->
        Transcript(chat, actions, Modifier.fillMaxSize().padding(padding))
    }
}

@Composable
private fun Transcript(chat: ChatState, actions: Actions, modifier: Modifier) {
    val items = chat.transcript.items
    // Reversed, so the newest message stays in view as it grows.
    val list = rememberLazyListState()
    LaunchedEffect(items.size) {
        if (list.firstVisibleItemIndex <= 2) list.scrollToItem(0)
    }
    val links = rememberSafeLinks()
    CompositionLocalProvider(LocalUriHandler provides links) {
        LazyColumn(
            modifier,
            state = list,
            reverseLayout = true,
            contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.Top),
        ) {
            chat.transcript.error?.let { error ->
                item(key = "error") { Text(error, color = MaterialTheme.colorScheme.error) }
            }
            val last = items.lastIndex
            itemsIndexed(items.asReversed(), key = { index, _ -> last - index }) { _, item ->
                when (item) {
                    is ChatItem.User -> UserBubble(item, actions)
                    is ChatItem.Reply -> Reply(item.text)
                    is ChatItem.Tool -> ToolCard(item, actions)
                    is ChatItem.Approval -> ApprovalCard(item, actions)
                }
            }
            if (items.isEmpty() && !chat.syncing) {
                item(key = "empty") {
                    Text(
                        "Ask anything, or type /goal and a task to have Jammy work until it is done.",
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
    }
}

/** Replies contain web text, so only ordinary web and mail links are opened. */
@Composable
private fun rememberSafeLinks(): UriHandler {
    val platform = LocalUriHandler.current
    return remember(platform) {
        object : UriHandler {
            override fun openUri(uri: String) {
                if (listOf("http://", "https://", "mailto:").none { uri.startsWith(it, true) }) return
                runCatching { platform.openUri(uri) }
            }
        }
    }
}

@Composable
private fun UserBubble(item: ChatItem.User, actions: Actions) {
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(4.dp)) {
        if (item.text.isNotEmpty()) {
            Surface(
                color = MaterialTheme.colorScheme.primaryContainer,
                shape = RoundedCornerShape(18.dp, 18.dp, 4.dp, 18.dp),
                modifier = Modifier.widthIn(max = 520.dp),
            ) {
                SelectionContainer { Text(item.text, Modifier.padding(horizontal = 14.dp, vertical = 10.dp)) }
            }
        }
        for (attachment in item.attachments) AttachmentView(attachment, actions)
    }
}

@Composable
private fun Reply(text: String) {
    // retainState keeps the old rendering up while new text is parsed.
    val state = rememberMarkdownState(text, retainState = true)
    // HTML in a reply is shown as the text it is, as the web UI does.
    val annotator = remember {
        markdownAnnotator { content, child ->
            (child.type == MarkdownTokenTypes.HTML_TAG).also {
                if (it) append(content.substring(child.startOffset, child.endOffset))
            }
        }
    }
    val components = remember {
        markdownComponents(
            custom = { type, model ->
                if (type == MarkdownElementTypes.HTML_BLOCK) {
                    Text(model.content.substring(model.node.startOffset, model.node.endOffset), style = model.typography.text)
                } else {
                    // Anything else the library has no component for: draw its parts.
                    for (child in model.node.children) MarkdownElement(child, LocalMarkdownComponents.current, model.content)
                }
            },
        )
    }
    val type = MaterialTheme.typography
    SelectionContainer {
        Markdown(
            state,
            modifier = Modifier.fillMaxWidth(),
            annotator = annotator,
            components = components,
            // The library's headings are display sizes, far too big for a chat.
            typography = markdownTypography(
                h1 = type.headlineSmall,
                h2 = type.titleLarge,
                h3 = type.titleMedium,
                h4 = type.titleSmall,
                h5 = type.titleSmall,
                h6 = type.titleSmall,
            ),
        )
    }
}

@Composable
fun CodeBlock(text: String, modifier: Modifier = Modifier) {
    Box(
        modifier
            .fillMaxWidth()
            .heightIn(max = 240.dp)
            .background(MaterialTheme.colorScheme.surfaceContainer, RoundedCornerShape(8.dp))
            .verticalScroll(rememberScrollState())
            .horizontalScroll(rememberScrollState()),
    ) {
        SelectionContainer {
            Text(text.take(4000), Modifier.padding(10.dp), fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
        }
    }
}

@Composable
private fun ToolCard(item: ChatItem.Tool, actions: Actions) {
    var open by rememberSaveable(item.callId) { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Card(
            onClick = { open = !open },
            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow),
        ) {
            Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(item.name, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
                    Text(
                        item.summary,
                        Modifier.weight(1f),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        fontFamily = FontFamily.Monospace,
                        style = MaterialTheme.typography.bodySmall,
                    )
                    Icon(if (open) Icons.Filled.KeyboardArrowUp else Icons.Filled.KeyboardArrowDown, if (open) "Hide output" else "Show output")
                }
                if (open) CodeBlock(item.output ?: "No output yet.")
            }
        }
        for (attachment in item.attachments) AttachmentView(attachment, actions)
    }
}

@Composable
private fun ApprovalCard(item: ChatItem.Approval, actions: Actions) {
    Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.secondaryContainer)) {
        Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text("Approval needed: ${item.tool}", style = MaterialTheme.typography.titleSmall)
            if (item.reason.isNotEmpty()) Text(item.reason, style = MaterialTheme.typography.bodySmall)
            CodeBlock(item.preview)
            when (item.decision) {
                Decision.PENDING -> Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(onClick = { actions.answer(item, true) }) { Text("Approve") }
                    OutlinedButton(onClick = { actions.answer(item, false) }) { Text("Deny") }
                }
                Decision.APPROVED -> Text("Approved")
                Decision.DENIED -> Text("Denied")
                Decision.CANCELLED -> Text("Cancelled")
            }
        }
    }
}

@Composable
private fun AttachmentView(attachment: Attachment, actions: Actions) {
    if (attachment.isImage && attachment.uploadName != null) {
        val image by produceState<ImageBitmap?>(null, attachment.path) {
            val bytes = actions.imageBytes(attachment) ?: return@produceState
            value = withContext(Dispatchers.Default) { decode(bytes) }
        }
        image?.let {
            Image(
                it, attachment.name,
                contentScale = ContentScale.Fit,
                modifier = Modifier.heightIn(max = 320.dp).widthIn(max = 520.dp).clickable { actions.saveFile(attachment) },
            )
            return
        }
    }
    // HTML the agent wrote is only safe in a sandbox, so it opens in the app's
    // own one and is never handed to another app.
    OutlinedButton(onClick = { if (attachment.isHtml) actions.openFile(attachment) else actions.saveFile(attachment) }) {
        Text(if (attachment.isHtml) "Open ${attachment.name}" else "Save ${attachment.name}")
    }
}

private fun decode(bytes: ByteArray): ImageBitmap? {
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
    var sample = 1
    while (maxOf(bounds.outWidth, bounds.outHeight) / sample > 2048) sample *= 2
    return BitmapFactory.decodeByteArray(bytes, 0, bytes.size, BitmapFactory.Options().apply { inSampleSize = sample })?.asImageBitmap()
}

@Composable
private fun Composer(chat: ChatState, actions: Actions) {
    var draft by rememberSaveable(chat.id) { mutableStateOf("") }
    val running = chat.transcript.running
    val ready = !chat.syncing && chat.uploading == 0 && (draft.isNotBlank() || chat.attachments.isNotEmpty())
    Column(Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = 8.dp, vertical = 6.dp)) {
        if (chat.attachments.isNotEmpty() || chat.uploading > 0) {
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                for (attachment in chat.attachments) {
                    InputChip(
                        selected = false,
                        onClick = { actions.removeAttachment(attachment) },
                        label = { Text(attachment.name, maxLines = 1) },
                        trailingIcon = { Icon(Icons.Filled.Close, "Remove ${attachment.name}", Modifier.size(16.dp)) },
                    )
                }
                if (chat.uploading > 0) CircularProgressIndicator(Modifier.size(20.dp))
            }
        }
        Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            IconButton(onClick = actions::attach, Modifier.padding(bottom = 4.dp)) { Icon(Icons.Filled.Add, "Attach files") }
            OutlinedTextField(
                draft, { draft = it },
                placeholder = { Text(if (running) "Add to what Jammy is doing" else "Message Jammy") },
                maxLines = 6,
                shape = RoundedCornerShape(24.dp),
                modifier = Modifier.weight(1f),
            )
            // While a reply runs the button stops it, unless there is something to add.
            val stop = running && draft.isBlank() && chat.attachments.isEmpty()
            FilledIconButton(
                onClick = {
                    if (stop) {
                        actions.stop()
                    } else if (actions.send(draft)) {
                        draft = ""
                    }
                },
                enabled = stop || ready,
                modifier = Modifier.padding(bottom = 4.dp),
            ) {
                if (stop) Box(Modifier.size(14.dp).background(MaterialTheme.colorScheme.onPrimary, RoundedCornerShape(2.dp)))
                else Icon(Icons.AutoMirrored.Filled.Send, "Send")
            }
        }
    }
}
