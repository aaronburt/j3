package dev.aaronburt.jammy.ui

import android.graphics.BitmapFactory
import androidx.compose.foundation.BorderStroke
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
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material3.Button
import androidx.compose.material3.CenterAlignedTopAppBar
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.InputChip
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TopAppBarDefaults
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
import androidx.compose.ui.text.TextStyle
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
import dev.aaronburt.jammy.Tab
import dev.aaronburt.jammy.chat.ChatItem
import dev.aaronburt.jammy.chat.ChatRow
import dev.aaronburt.jammy.chat.Decision
import dev.aaronburt.jammy.chat.chatRows
import dev.aaronburt.jammy.chat.pendingApprovals
import dev.aaronburt.jammy.net.Attachment
import dev.aaronburt.jammy.settings.LocalToolCalls
import dev.aaronburt.jammy.settings.Page
import dev.aaronburt.jammy.settings.ToolCalls
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.intellij.markdown.MarkdownElementTypes
import org.intellij.markdown.MarkdownTokenTypes

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ChatScreen(state: AppState, chat: ChatState, actions: Actions) {
    val session = state.sessions.firstOrNull { it.id == chat.id }
    var models by remember { mutableStateOf(false) }
    // Held here, so what was typed survives an approval taking the composer's place.
    var draft by rememberSaveable(chat.id) { mutableStateOf("") }
    val waiting = pendingApprovals(chat.transcript.items)
    Scaffold(
        modifier = Modifier.imePadding(),
        containerColor = jammy.paper,
        topBar = {
            Column {
                CenterAlignedTopAppBar(
                    colors = TopAppBarDefaults.topAppBarColors(containerColor = jammy.paper),
                    navigationIcon = {
                        IconButton(onClick = actions::closeChat) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back") }
                    },
                    title = {
                        Column(Modifier.clickable { models = true }, horizontalAlignment = Alignment.CenterHorizontally) {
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
                            DropdownMenuItem(text = { Text("Add models in settings") }, onClick = {
                                models = false
                                actions.closeChat()
                                actions.selectTab(Tab.MORE)
                                actions.settings?.open(Page.MODELS)
                            })
                        }
                    },
                )
                StatusBanner(state)
                if (chat.syncing || chat.transcript.running) LinearProgressIndicator(Modifier.fillMaxWidth())
                else HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            }
        },
        bottomBar = {
            val approval = waiting.firstOrNull()
            if (approval == null) Composer(chat, draft, { draft = it }, actions)
            else ApprovalDock(approval, waiting.size, chat.transcript.running, actions)
        },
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
    // Hidden steps with no file to show take no room.
    val hidden = LocalToolCalls.current == ToolCalls.HIDDEN
    val rows = chatRows(items).filterNot { row ->
        hidden && row is ChatRow.Steps && row.tools.all { it.attachments.isEmpty() }
    }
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
            items(rows.asReversed(), key = { it.at }) { row ->
                when (row) {
                    is ChatRow.Said -> when (val item = row.item) {
                        is ChatItem.User -> UserBubble(item, actions)
                        is ChatItem.Reply -> MarkdownText(item.text)
                        is ChatItem.Shown -> ReplyCard(item.card, { answer, change -> actions.answerCard(chat.id, answer, change) })
                        else -> {}
                    }
                    is ChatRow.Steps -> Steps(row, chat.transcript.running, actions)
                    is ChatRow.Answered -> Answered(row.approval)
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
                color = jammy.mine,
                shape = RoundedCornerShape(20.dp, 20.dp, 6.dp, 20.dp),
                modifier = Modifier.widthIn(max = 520.dp),
            ) {
                SelectionContainer { Text(item.text, Modifier.padding(horizontal = 14.dp, vertical = 10.dp)) }
            }
        }
        for (attachment in item.attachments) AttachmentView(attachment, actions)
    }
}

@Composable
fun MarkdownText(text: String, body: TextStyle = MaterialTheme.typography.bodyLarge) {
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
                text = body,
                paragraph = body,
                ordered = body,
                bullet = body,
                list = body,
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
            .background(jammy.code, RoundedCornerShape(12.dp))
            .verticalScroll(rememberScrollState())
            .horizontalScroll(rememberScrollState()),
    ) {
        SelectionContainer {
            Text(text.take(4000), Modifier.padding(12.dp), color = jammy.onCode, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
        }
    }
}

/** A run of tool calls as one line, which opens to show each one and its output. */
@Composable
private fun Steps(row: ChatRow.Steps, running: Boolean, actions: Actions) {
    val tools = row.tools
    val show = LocalToolCalls.current
    if (show == ToolCalls.HIDDEN) {
        // Files a tool made still belong in the chat.
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            for (tool in tools) for (attachment in tool.attachments) AttachmentView(attachment, actions)
        }
        return
    }
    var open by rememberSaveable(tools.first().callId, show) { mutableStateOf(show == ToolCalls.EXPANDED) }
    val current = tools.lastOrNull { it.output == null }
    val failed = tools.count { stepFailed(it.output) }
    val refused = tools.filter { stepRefused(it.output) }
    val muted = MaterialTheme.colorScheme.onSurfaceVariant
    val label = when {
        row.waiting -> "Waiting for you"
        current != null && running -> toolWords(current.name).doing + "…"
        current != null && tools.size == 1 -> toolWords(current.name).doing + " was stopped"
        refused.size == tools.size && tools.size == 1 -> "Not allowed: " + toolWords(tools[0].name).ask
        refused.isNotEmpty() -> stepsSummary(tools.map { it.name }) + " (${refused.size} not allowed)"
        failed > 0 -> stepsSummary(tools.map { it.name }) + " ($failed didn't work)"
        else -> stepsSummary(tools.map { it.name })
    }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(
            Modifier.clickable { open = !open }.heightIn(min = 40.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            when {
                current != null && running -> CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp)
                failed > 0 || current != null -> Icon(JammyIcons.Failed, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.error)
                else -> Icon(JammyIcons.Done, null, Modifier.size(16.dp), tint = jammy.ok)
            }
            Text(label, Modifier.weight(1f, fill = false), style = MaterialTheme.typography.labelLarge, color = muted)
            Icon(if (open) Icons.Filled.KeyboardArrowUp else Icons.Filled.KeyboardArrowDown, if (open) "Hide steps" else "Show steps", Modifier.size(18.dp), tint = muted)
        }
        if (open) {
            for (tool in tools) Step(tool, startOpen = tools.size == 1 || show == ToolCalls.EXPANDED)
        }
        for (tool in tools) for (attachment in tool.attachments) AttachmentView(attachment, actions)
    }
}

@Composable
private fun Step(item: ChatItem.Tool, startOpen: Boolean) {
    var open by rememberSaveable(item.callId, startOpen) { mutableStateOf(startOpen) }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Column(Modifier.fillMaxWidth().clickable { open = !open }.padding(start = 24.dp)) {
            val name = when {
                stepRefused(item.output) -> "Not allowed: " + toolWords(item.name).ask
                stepFailed(item.output) -> toolWords(item.name).done + " (didn't work)"
                else -> toolWords(item.name).done
            }
            Text(name, style = MaterialTheme.typography.labelLarge)
            Text(
                item.summary,
                maxLines = if (open) 6 else 1,
                overflow = TextOverflow.Ellipsis,
                fontFamily = FontFamily.Monospace,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        if (open) CodeBlock(item.output ?: "No output yet.")
    }
}

@Composable
private fun Answered(item: ChatItem.Approval) {
    val what = toolWords(item.tool).ask.replaceFirstChar { it.lowercase() }
    Text(
        when (item.decision) {
            Decision.APPROVED -> "You allowed Jammy to $what"
            Decision.DENIED -> "You didn't allow Jammy to $what"
            else -> "The request to $what was cancelled"
        },
        style = MaterialTheme.typography.labelLarge,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
}

/** The question about the oldest waiting call, where the composer otherwise sits. */
@Composable
private fun ApprovalDock(item: ChatItem.Approval, count: Int, running: Boolean, actions: Actions) {
    val (main, rest) = approvalDetail(item.tool, item.preview)
    Surface(color = jammy.card, shape = RoundedCornerShape(topStart = 24.dp, topEnd = 24.dp), shadowElevation = 12.dp) {
        Column(
            Modifier.fillMaxWidth().navigationBarsPadding().heightIn(max = 460.dp).verticalScroll(rememberScrollState())
                .padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 12.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Icon(JammyIcons.Terminal, null, Modifier.size(20.dp), tint = MaterialTheme.colorScheme.primary)
                Text(toolWords(item.tool).ask + "?", Modifier.weight(1f), style = MaterialTheme.typography.titleMedium)
                if (count > 1) Text("1 of $count", style = MaterialTheme.typography.labelMedium)
                if (running) TextButton(onClick = actions::stop) { Text("Stop") }
            }
            if (item.reason.isNotEmpty()) Text(item.reason, style = MaterialTheme.typography.bodySmall)
            CodeBlock(main, Modifier.heightIn(max = 160.dp))
            for (line in rest) Text(line.take(1000), style = MaterialTheme.typography.bodySmall)
            Button(onClick = { actions.answer(item, true) }, Modifier.fillMaxWidth().height(52.dp)) { Text("Allow once") }
            OutlinedButton(onClick = { actions.answer(item, false) }, Modifier.fillMaxWidth().height(52.dp)) { Text("Don't allow") }
            runsWhere(item.tool)?.let {
                Text(it, Modifier.align(Alignment.CenterHorizontally), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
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
private fun Composer(chat: ChatState, draft: String, onDraft: (String) -> Unit, actions: Actions) {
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
        Surface(color = jammy.card, shape = RoundedCornerShape(28.dp), border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant)) {
            Row(Modifier.padding(horizontal = 4.dp), verticalAlignment = Alignment.Bottom) {
                IconButton(onClick = actions::attach, Modifier.padding(bottom = 4.dp)) { Icon(Icons.Filled.Add, "Attach files") }
                TextField(
                    draft, onDraft,
                    placeholder = { Text(if (running) "Add to what Jammy is doing" else "Message Jammy") },
                    maxLines = 6,
                    colors = bareField(),
                    modifier = Modifier.weight(1f),
                )
                // While a reply runs the button stops it, unless there is something to add.
                val stop = running && draft.isBlank() && chat.attachments.isEmpty()
                FilledIconButton(
                    onClick = {
                        if (stop) {
                            actions.stop()
                        } else if (actions.send(draft)) {
                            onDraft("")
                        }
                    },
                    enabled = stop || ready,
                    modifier = Modifier.padding(bottom = 4.dp),
                ) {
                    if (stop) Box(Modifier.size(14.dp).background(MaterialTheme.colorScheme.onPrimary, RoundedCornerShape(2.dp)))
                    else Icon(JammyIcons.Send, "Send")
                }
            }
        }
    }
}
