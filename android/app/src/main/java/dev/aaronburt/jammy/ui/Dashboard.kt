package dev.aaronburt.jammy.ui

import android.app.Activity
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.view.WindowCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.aaronburt.jammy.settings.Page
import dev.aaronburt.jammy.update.UpdateOffer
import dev.aaronburt.jammy.Actions
import dev.aaronburt.jammy.AppState
import dev.aaronburt.jammy.R
import dev.aaronburt.jammy.Tab
import dev.aaronburt.jammy.net.Approval
import dev.aaronburt.jammy.net.Goal
import dev.aaronburt.jammy.net.PinnedApp
import dev.aaronburt.jammy.net.Suggestion
import java.time.LocalTime

/** Shown when the server writes no suggestions of its own. */
private val fallbackSuggestions = listOf(
    Suggestion("idea", "Check my system", "See what is taking up the space.", "What's using the most disk space in this workspace?"),
    Suggestion("idea", "Quiet tidy-up", "One small thing, and the rest tomorrow.", "Help me pick one small thing to finish tonight, and leave the rest for tomorrow."),
)

/** The web UI's greetings. */
private fun greeting(hour: Int) = when {
    hour >= 23 || hour < 5 -> "Night shift, Jammy reporting."
    hour < 12 -> "Good morning, what's next?"
    hour < 18 -> "What are we building?"
    else -> "Evening. Let's finish up."
}

/** Home: what needs the person, what Jammy is working on, and a box to ask for more. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun Dashboard(state: AppState, actions: Actions, modifier: Modifier) {
    var reviewing by rememberSaveable { mutableStateOf<String?>(null) }
    LightStatusIcons()
    val updates = actions.updates
    val update = updates?.state?.collectAsStateWithLifecycle()?.value
    // A goal with a question comes first, however many others there are.
    val goals = state.goals.filter { it.status == "active" }.sortedBy { it.question.isEmpty() }.take(3)
    LazyColumn(modifier, contentPadding = PaddingValues(bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        item(key = "header") { Header(state, actions) }
        items(state.approvals, key = { "approval-${it.id}" }) { approval ->
            NeedsYou(approval) { reviewing = approval.id }
        }
        if (updates != null && update != null && update.offerOnHome) {
            item(key = "update") {
                UpdateOffer(
                    update,
                    onUpdate = {
                        actions.selectTab(Tab.MORE)
                        actions.settings?.open(Page.UPDATES)
                        updates.update()
                    },
                    onLater = updates::later,
                )
            }
        }
        if (goals.isNotEmpty()) {
            item(key = "goals") {
                Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text("Goals in progress", Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
                    TextButton(onClick = { actions.selectTab(Tab.GOALS) }) { Text("All goals") }
                }
            }
            items(goals, key = { "goal-${it.id}" }) { goal -> GoalSummary(goal, actions) }
        }
        if (state.apps.isNotEmpty()) {
            item(key = "apps") { Text("Pinned apps", Modifier.padding(horizontal = 16.dp), style = MaterialTheme.typography.titleSmall) }
            items(state.apps.chunked(2), key = { row -> "apps-${row.first().id}" }) { row ->
                Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    for (app in row) AppTile(app, actions, Modifier.weight(1f))
                    if (row.size == 1) Spacer(Modifier.weight(1f))
                }
            }
        }
        val suggestions = state.intro.suggestions.takeIf { state.intro.enabled && it.isNotEmpty() } ?: fallbackSuggestions
        items(suggestions, key = { "suggestion-${it.kind}-${it.title}" }) { SuggestionCard(it, actions) }
        if (state.intro.enabled) {
            item(key = "more-suggestions") {
                TextButton(onClick = actions::moreSuggestions, enabled = !state.suggesting, modifier = Modifier.padding(horizontal = 8.dp)) {
                    Text(if (state.suggesting) "Thinking…" else "Suggest something else")
                }
            }
        }
    }
    val approval = state.approvals.firstOrNull { it.id == reviewing }
    if (approval != null) ReviewSheet(approval, actions) { reviewing = null }
}

@Composable
private fun SuggestionCard(suggestion: Suggestion, actions: Actions) {
    val (kind, pick) = when (suggestion.kind) {
        "chat" -> "Pick up where you left off" to { actions.openChat(suggestion.sessionId) }
        "app" -> "Your app" to { actions.openApp(suggestion.appId) }
        else -> "New idea" to { actions.setAsk(suggestion.prompt) }
    }
    Surface(
        onClick = pick,
        color = jammy.card,
        shape = RoundedCornerShape(20.dp),
        border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp),
    ) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(kind, color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.labelMedium)
            Text(suggestion.title, style = MaterialTheme.typography.titleMedium)
            if (suggestion.why.isNotEmpty()) {
                Text(suggestion.why, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
            }
        }
    }
}

/** The status bar sits on the plum header, so its icons are light while Home shows. */
@Composable
private fun LightStatusIcons() {
    val view = LocalView.current
    DisposableEffect(view) {
        val window = (view.context as? Activity)?.window
        val bars = window?.let { WindowCompat.getInsetsController(it, view) }
        val before = bars?.isAppearanceLightStatusBars
        bars?.isAppearanceLightStatusBars = false
        onDispose { if (before != null) bars.isAppearanceLightStatusBars = before }
    }
}

@Composable
private fun Header(state: AppState, actions: Actions) {
    Column(
        Modifier
            .fillMaxWidth()
            .background(jammy.header, RoundedCornerShape(bottomStart = 28.dp, bottomEnd = 28.dp))
            .padding(start = 20.dp, end = 12.dp, top = 8.dp, bottom = 20.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Image(painterResource(R.drawable.jar), contentDescription = null, Modifier.size(36.dp))
            Text("Jammy", Modifier.weight(1f), color = jammy.onHeader, style = MaterialTheme.typography.headlineSmall.copy(fontSize = MaterialTheme.typography.titleMedium.fontSize))
            IconButton(onClick = { actions.selectTab(Tab.MORE) }) { Icon(Icons.Filled.Settings, "Settings", tint = jammy.onHeader) }
        }
        Text(
            remember { greeting(LocalTime.now().hour) },
            Modifier.padding(end = 8.dp),
            color = jammy.onHeader,
            style = MaterialTheme.typography.headlineMedium,
        )
        Surface(shape = CircleShape, color = jammy.card, modifier = Modifier.fillMaxWidth().padding(end = 8.dp)) {
            Row(Modifier.padding(end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                TextField(
                    state.ask, actions::setAsk,
                    placeholder = { Text("Ask Jammy anything") },
                    maxLines = 4,
                    colors = bareField(),
                    keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences, imeAction = ImeAction.Send),
                    keyboardActions = KeyboardActions(onSend = { actions.startChat() }),
                    modifier = Modifier.weight(1f),
                )
                FilledIconButton(onClick = actions::startChat, enabled = state.ask.isNotBlank() && !state.starting) {
                    Icon(JammyIcons.Send, "Send")
                }
            }
        }
    }
}

/** A text field with no box of its own, for use inside a pill. */
@Composable
fun bareField() = TextFieldDefaults.colors(
    focusedContainerColor = Color.Transparent,
    unfocusedContainerColor = Color.Transparent,
    disabledContainerColor = Color.Transparent,
    focusedIndicatorColor = Color.Transparent,
    unfocusedIndicatorColor = Color.Transparent,
    disabledIndicatorColor = Color.Transparent,
)

@Composable
private fun NeedsYou(approval: Approval, onReview: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    Surface(color = colors.primary, shape = RoundedCornerShape(20.dp), modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp)) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(approval.title, style = MaterialTheme.typography.labelLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text("Jammy wants to ${toolWords(approval.tool).ask.replaceFirstChar { it.lowercase() }}", style = MaterialTheme.typography.titleMedium)
            Button(onClick = onReview, colors = ButtonDefaults.buttonColors(containerColor = colors.onPrimary, contentColor = colors.primary)) {
                Text("Review")
            }
        }
    }
}

/** A tappable card on the pink ground. */
@Composable
fun Panel(modifier: Modifier = Modifier, onClick: (() -> Unit)? = null, content: @Composable () -> Unit) {
    val shape = RoundedCornerShape(20.dp)
    Surface(
        color = jammy.card,
        shape = shape,
        modifier = modifier.clip(shape).then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier),
    ) { content() }
}

/** How far a goal's plan has got, one bar to a step. */
@Composable
fun Progress(goal: Goal) {
    if (goal.plan.isEmpty()) return
    val done = goal.plan.count { it.done }
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(if (goal.plan.size > 12) 1.dp else 4.dp)) {
        for (i in goal.plan.indices) {
            Box(
                Modifier.weight(1f).height(6.dp)
                    .background(if (i < done) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.primaryContainer, CircleShape),
            )
        }
    }
}

@Composable
private fun GoalSummary(goal: Goal, actions: Actions) {
    Panel(
        Modifier.fillMaxWidth().padding(horizontal = 16.dp),
        onClick = { if (goal.sessionId.isEmpty()) actions.selectTab(Tab.GOALS) else actions.openChat(goal.sessionId) },
    ) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(goal.title, Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
                if (goal.plan.isNotEmpty()) {
                    Text(
                        "${goal.plan.count { it.done }} of ${goal.plan.size}",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            Progress(goal)
            if (goal.question.isNotEmpty()) {
                Text("Asks: ${goal.question}", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.primary, maxLines = 3, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

@Composable
private fun AppTile(app: PinnedApp, actions: Actions, modifier: Modifier) {
    Panel(modifier, onClick = { actions.openApp(app.id) }) {
        Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Box(Modifier.size(36.dp).background(MaterialTheme.colorScheme.primaryContainer, RoundedCornerShape(11.dp)), Alignment.Center) {
                Text(
                    app.name.take(1).uppercase(),
                    color = MaterialTheme.colorScheme.primary,
                    style = MaterialTheme.typography.headlineSmall.copy(fontSize = MaterialTheme.typography.titleMedium.fontSize),
                )
            }
            Column(Modifier.weight(1f)) {
                Text(app.name, style = MaterialTheme.typography.labelLarge, maxLines = 2, overflow = TextOverflow.Ellipsis)
                if (app.schedule.isNotEmpty()) {
                    Text(
                        if (app.paused) "Refresh paused" else describeSchedule(app.schedule),
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ReviewSheet(approval: Approval, actions: Actions, onDismiss: () -> Unit) {
    val (main, rest) = approvalDetail(approval.tool, approval.preview)
    fun answer(approve: Boolean) {
        actions.answerInbox(approval.id, approve)
        onDismiss()
    }
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = jammy.card,
    ) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).navigationBarsPadding().padding(start = 20.dp, end = 20.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Image(painterResource(R.drawable.jar), contentDescription = null, Modifier.size(56.dp))
                Text("Can I ${toolWords(approval.tool).ask.replaceFirstChar { it.lowercase() }}?", style = MaterialTheme.typography.headlineSmall)
            }
            approval.reason?.takeIf { it.isNotEmpty() }?.let { Text(it) }
            CodeBlock(main)
            for (line in rest) Text(line.take(1000), style = MaterialTheme.typography.bodySmall)
            runsWhere(approval.tool)?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            TextButton(onClick = {
                onDismiss()
                actions.openChat(approval.sessionId)
            }) { Text("Asked by ${approval.title}. Open chat", maxLines = 2, overflow = TextOverflow.Ellipsis) }
            Button(onClick = { answer(true) }, Modifier.fillMaxWidth().height(52.dp)) { Text("Allow once") }
            OutlinedButton(onClick = { answer(false) }, Modifier.fillMaxWidth().height(52.dp)) { Text("Don't allow") }
        }
    }
}
