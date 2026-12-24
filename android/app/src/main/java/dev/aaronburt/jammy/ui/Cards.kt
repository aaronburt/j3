package dev.aaronburt.jammy.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material3.Button
import androidx.compose.material3.DatePicker
import androidx.compose.material3.DatePickerDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Slider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberDatePickerState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.net.Card
import dev.aaronburt.jammy.net.CardAnswer
import dev.aaronburt.jammy.net.CardField
import java.math.BigDecimal
import java.math.RoundingMode
import java.text.NumberFormat
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import kotlin.math.roundToInt

/** A field's value as it reads on a card: "£1,200", "3 rooms" or a date. */
fun fieldText(field: CardField, value: String): String = when (field.type) {
    "date" -> runCatching { LocalDate.parse(value).format(DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM)) }.getOrDefault(value)
    "pick" -> value
    else -> {
        val amount = value.toDoubleOrNull()?.let { NumberFormat.getNumberInstance().format(it) } ?: value
        val unit = field.unit
        when {
            unit.isEmpty() -> amount
            unit.length == 1 && Character.getType(unit[0]) == Character.CURRENCY_SYMBOL.toInt() -> unit + amount
            else -> "$amount $unit"
        }
    }
}

/** [n] in the field's range, written as the server reads it. */
private fun numberValue(field: CardField, n: Double): String =
    BigDecimal(n.coerceIn(field.min, field.max)).setScale(6, RoundingMode.HALF_UP).stripTrailingZeros().toPlainString()

/** One of Jammy's fixed cards. It holds the model's text only, drawn as plain text. */
@Composable
fun ReplyCard(card: Card, onAnswer: (CardAnswer, Boolean) -> Boolean, onGoal: Boolean = false) {
    var changing by rememberSaveable(card.id) { mutableStateOf(false) }
    val asking = card.state == "open" || (changing && card.canChange)
    Surface(
        color = if (onGoal) jammy.mine else jammy.card,
        shape = RoundedCornerShape(18.dp),
        border = if (onGoal) null else BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
        modifier = Modifier.fillMaxWidth().widthIn(max = 520.dp),
    ) {
        Column(
            Modifier.padding(horizontal = 16.dp, vertical = if (card.state.isEmpty() || asking) 16.dp else 10.dp),
            verticalArrangement = Arrangement.spacedBy(if (card.state.isEmpty() || asking) 12.dp else 2.dp),
        ) {
            val answer: (CardAnswer) -> Unit = { if (onAnswer(it, card.state == "answered")) changing = false }
            val cancel = if (changing) ({ changing = false }) else null
            when {
                card.kind == "summary" -> Summary(card)
                asking -> {
                    if (onGoal) Text("Jammy needs your answer", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.primary)
                    Text(card.title, style = MaterialTheme.typography.titleMedium)
                    if (card.detail.isNotEmpty()) Muted(card.detail)
                    if (card.kind == "question") Question(card, answer, cancel) else Form(card, answer, cancel)
                }
                else -> Answered(card, onGoal) { changing = true }
            }
        }
    }
}

@Composable
private fun Muted(text: String) =
    Text(text, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)

@Composable
private fun Question(card: Card, onAnswer: (CardAnswer) -> Unit, onCancel: (() -> Unit)?) {
    var own by rememberSaveable(card.id) { mutableStateOf(card.answer?.text.orEmpty()) }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        card.options.forEachIndexed { index, option ->
            Surface(
                onClick = { onAnswer(CardAnswer(card.id, option = index + 1)) },
                color = jammy.paper,
                shape = RoundedCornerShape(14.dp),
                border = BorderStroke(1.dp, MaterialTheme.colorScheme.outline),
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            ) {
                Column(Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.Center) {
                    Text(option.label, style = MaterialTheme.typography.titleSmall)
                    if (option.detail.isNotEmpty()) Muted(option.detail)
                }
            }
        }
    }
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedTextField(
            own, { own = it.take(4000) },
            placeholder = { Text("Or type your own answer") },
            shape = RoundedCornerShape(22.dp),
            maxLines = 4,
            modifier = Modifier.weight(1f),
        )
        if (own.isNotBlank()) {
            FilledIconButton(onClick = { onAnswer(CardAnswer(card.id, text = own.trim())) }) { Icon(JammyIcons.Send, "Send your answer") }
        }
    }
    if (onCancel != null) TextButton(onClick = onCancel) { Text("Cancel") }
}

private val answers = listSaver<List<String>, String>(save = { it }, restore = { it })

@Composable
private fun Form(card: Card, onAnswer: (CardAnswer) -> Unit, onCancel: (() -> Unit)?) {
    var values by rememberSaveable(card.id, stateSaver = answers) {
        mutableStateOf(card.answer?.values ?: card.fields.map { it.value })
    }
    card.fields.forEachIndexed { index, field ->
        Field(field, values.getOrElse(index) { field.value }) { next ->
            values = values.mapIndexed { i, old -> if (i == index) next else old }
        }
    }
    Muted(if (card.answer == null) "The answers shown are my guesses." else "These are your last answers.")
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Button(onClick = { onAnswer(CardAnswer(card.id, values = values)) }) { Text("Send answers") }
        if (onCancel != null) TextButton(onClick = onCancel) { Text("Cancel") }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun Field(field: CardField, value: String, onChange: (String) -> Unit) {
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            Text(field.label, Modifier.weight(1f), style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (field.type == "slider") Text(fieldText(field, value), style = MaterialTheme.typography.labelLarge)
        }
        val number = value.toDoubleOrNull() ?: field.min
        when (field.type) {
            "date" -> {
                var picking by rememberSaveable { mutableStateOf(false) }
                OutlinedButton(onClick = { picking = true }, Modifier.fillMaxWidth()) { Text(fieldText(field, value)) }
                if (picking) {
                    // The picker counts days from midnight UTC.
                    val picker = rememberDatePickerState(
                        initialSelectedDateMillis = runCatching { LocalDate.parse(value).atStartOfDay(ZoneOffset.UTC).toInstant().toEpochMilli() }.getOrNull(),
                    )
                    DatePickerDialog(
                        onDismissRequest = { picking = false },
                        confirmButton = {
                            TextButton(onClick = {
                                picker.selectedDateMillis?.let { onChange(Instant.ofEpochMilli(it).atZone(ZoneOffset.UTC).toLocalDate().toString()) }
                                picking = false
                            }) { Text("OK") }
                        },
                        dismissButton = { TextButton(onClick = { picking = false }) { Text("Cancel") } },
                    ) { DatePicker(picker) }
                }
            }
            "slider" -> Slider(
                value = number.toFloat(),
                onValueChange = {
                    val steps = ((it - field.min) / field.step).roundToInt()
                    onChange(numberValue(field, field.min + steps * field.step))
                },
                valueRange = field.min.toFloat()..field.max.toFloat(),
                modifier = Modifier.semantics { contentDescription = field.label },
            )
            "number" -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                StepButton("−", "Fewer ${field.label}", number > field.min) { onChange(numberValue(field, number - field.step)) }
                Text(fieldText(field, value), style = MaterialTheme.typography.titleMedium)
                StepButton("+", "More ${field.label}", number < field.max) { onChange(numberValue(field, number + field.step)) }
            }
            else -> FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                for (choice in field.choices) {
                    val on = choice == value
                    Surface(
                        onClick = { onChange(choice) },
                        color = if (on) MaterialTheme.colorScheme.primary else jammy.paper,
                        contentColor = if (on) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurface,
                        shape = RoundedCornerShape(14.dp),
                        border = if (on) null else BorderStroke(1.dp, MaterialTheme.colorScheme.outline),
                        modifier = Modifier.semantics { selected = on },
                    ) {
                        Text(choice, Modifier.padding(horizontal = 16.dp, vertical = 12.dp), style = MaterialTheme.typography.labelLarge)
                    }
                }
            }
        }
    }
}

@Composable
private fun StepButton(sign: String, label: String, enabled: Boolean, onClick: () -> Unit) {
    OutlinedButton(
        onClick = onClick,
        enabled = enabled,
        shape = CircleShape,
        contentPadding = PaddingValues(0.dp),
        modifier = Modifier.size(44.dp).semantics { contentDescription = label },
    ) { Text(sign, style = MaterialTheme.typography.titleLarge) }
}

@Composable
private fun Answered(card: Card, onGoal: Boolean, onChange: () -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(card.title, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        if (card.canChange) TextButton(onClick = onChange) { Text("Change") }
    }
    val answer = card.answer
    val values = answer?.values
    when {
        card.state != "answered" || answer == null ->
            Muted(if (card.state == "closed") "Replaced by a newer question" else "Answered in the chat")
        values != null -> Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            card.fields.forEachIndexed { index, field ->
                Column {
                    Muted(field.label)
                    Text(fieldText(field, values.getOrElse(index) { "" }), style = MaterialTheme.typography.titleSmall)
                }
            }
        }
        else -> Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(JammyIcons.Done, null, Modifier.size(18.dp), tint = jammy.ok)
            val muted: Color = MaterialTheme.colorScheme.onSurfaceVariant
            Text(buildAnnotatedString {
                withStyle(SpanStyle(color = muted)) { append(if (answer.text != null) "You wrote " else "You picked ") }
                withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) {
                    append(answer.text ?: card.options.getOrNull((answer.option ?: 0) - 1)?.label.orEmpty())
                }
            })
        }
    }
    if (onGoal) Muted("Jammy is carrying on with the goal now.")
}

@Composable
private fun Summary(card: Card) {
    var open by rememberSaveable(card.id) { mutableStateOf(false) }
    Text(card.title, style = MaterialTheme.typography.titleLarge)
    if (card.detail.isNotEmpty()) Text(card.detail)
    if (card.warning.isNotEmpty()) {
        Surface(color = jammy.paper, shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
            Text(
                buildAnnotatedString {
                    withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) { append("Check first: ") }
                    append(card.warning)
                },
                Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                style = MaterialTheme.typography.bodyMedium,
            )
        }
    }
    if (card.sections.isEmpty()) return
    if (open) {
        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
        for (section in card.sections) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(section.heading, style = MaterialTheme.typography.titleSmall)
                Text(section.text)
            }
        }
    }
    Row(Modifier.clickable { open = !open }.heightIn(min = 40.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(if (open) "Show less" else "Show more", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
        Icon(if (open) Icons.Filled.KeyboardArrowUp else Icons.Filled.KeyboardArrowDown, null, Modifier.size(18.dp), tint = MaterialTheme.colorScheme.primary)
    }
}
