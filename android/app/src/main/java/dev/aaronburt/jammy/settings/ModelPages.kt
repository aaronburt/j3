package dev.aaronburt.jammy.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import dev.aaronburt.jammy.ui.ConfirmDialog
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

private val reasoningLevels = listOf("auto" to "Auto", "low" to "Low", "medium" to "Medium", "high" to "High")

private fun list(text: String) = text.split(",", "\n").map { it.trim() }.filter { it.isNotEmpty() }.distinct()

/** A provider's model names: the ones typed in, then the ones it lists. */
internal fun SettingsState.modelsOf(provider: ProviderInfo): List<String> =
    (provider.models.orEmpty() + models[provider.name].orEmpty().map { it.id }).map { it.trim() }.filter { it.isNotEmpty() }.distinct()

/**
 * Every "provider/model", or with a [modality], those that take it in (or give
 * it out). A model the provider says nothing about is kept.
 */
internal fun SettingsState.modelRefs(modality: String? = null, output: Boolean = false): List<String> =
    settings?.providers.orEmpty().flatMap { provider ->
        val info = models[provider.name].orEmpty().associateBy { it.id }
        modelsOf(provider).filter { id ->
            val known = info[id]?.let { if (output) it.outputModalities else it.inputModalities }
            modality == null || known.isNullOrEmpty() || modality in known
        }.map { "${provider.name}/$it" }
    }

@Composable
fun ModelsPage(state: SettingsState, model: SettingsModel) {
    val settings = state.settings ?: return
    val providers = settings.providers.orEmpty()
    // The provider being edited; "" is a new one and null is none.
    var editing by rememberSaveable { mutableStateOf<String?>(null) }
    SectionTitle("Providers")
    for (provider in providers) {
        val facts = listOfNotNull(
            "default".takeIf { provider.name == settings.defaultProvider },
            provider.keyHint.ifEmpty { "no key" },
            provider.models?.takeIf { it.isNotEmpty() }?.joinToString(),
        )
        SettingRow(provider.name, facts.joinToString(" · ")) {
            model.clearNotes()
            editing = provider.name
        }
    }
    OutlinedButton(
        onClick = {
            model.clearNotes()
            editing = ""
        },
        modifier = Modifier.padding(horizontal = 16.dp),
    ) { Text("Add provider") }

    SectionTitle("Defaults")
    val names = providers.map { it.name }
    ChoiceRow(
        "Default provider",
        settings.defaultProvider,
        (names + settings.defaultProvider).distinct().map { it to it.ifEmpty { "None" } },
    ) { model.change { put("default_provider", it) } }
    val chosen = providers.firstOrNull { it.name == settings.defaultProvider }
    PickerRow("Default model", settings.defaultModel, chosen?.let { state.modelsOf(it) }.orEmpty(), "None") {
        model.change { put("default_model", it) }
    }
    ChoiceRow(
        "Reasoning effort",
        settings.reasoningEffort.ifEmpty { "auto" },
        reasoningLevels,
        note = "Auto lets the provider choose.",
    ) { model.change { put("reasoning_effort", it) } }
    TextRow(
        "Fallback order",
        settings.fallbacks.orEmpty().joinToString(),
        shown = settings.fallbacks.orEmpty().joinToString().ifEmpty { "None" },
        hint = "provider/model pairs, separated by commas.",
    ) { text -> model.change { put("fallbacks", buildJsonArray { list(text).forEach { add(JsonPrimitive(it)) } }) } }
    TextButton(onClick = model::refreshModels, enabled = !state.loadingModels, modifier = Modifier.padding(horizontal = 8.dp)) {
        Text(if (state.loadingModels) "Loading models…" else "Refresh model lists")
    }

    editing?.let { name ->
        ProviderDialog(state, model, providers.firstOrNull { it.name == name }) { editing = null }
    }
}

@Composable
private fun ProviderDialog(state: SettingsState, model: SettingsModel, existing: ProviderInfo?, onClose: () -> Unit) {
    var name by rememberSaveable { mutableStateOf(existing?.name.orEmpty()) }
    var baseUrl by rememberSaveable { mutableStateOf(existing?.baseUrl.orEmpty()) }
    var models by rememberSaveable { mutableStateOf(existing?.models.orEmpty().joinToString()) }
    var key by rememberSecret()
    var removing by rememberSaveable { mutableStateOf(false) }
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text(existing?.name ?: "Add provider") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Notes(state)
                if (existing == null) {
                    Field(name, { name = it }, label = "Name")
                    if (state.presets.isNotEmpty()) {
                        ChoiceRow("Start from a preset", name, state.presets.map { it.id to it.label.ifEmpty { it.id } }) { id ->
                            name = id
                            baseUrl = state.presets.firstOrNull { it.id == id }?.baseUrl.orEmpty()
                        }
                    }
                }
                Field(key, { key = it }, label = "API key", secret = true, placeholder = if (existing?.configured == true) "Saved. Type to replace" else null)
                Field(baseUrl, { baseUrl = it }, label = "Base URL", placeholder = "Provider's own", keyboard = KeyboardType.Uri)
                Field(models, { models = it }, label = "Models, separated by commas")
                if (existing != null) TextButton(onClick = { removing = true }) { Text("Delete provider") }
            }
        },
        confirmButton = {
            TextButton(
                enabled = !state.saving && name.isNotBlank(),
                onClick = { model.saveProvider(name.trim(), key.trim(), baseUrl.trim(), list(models), onClose) },
            ) { Text("Save") }
        },
        dismissButton = { TextButton(onClick = onClose) { Text("Cancel") } },
    )
    if (removing && existing != null) {
        ConfirmDialog("Delete ${existing.name}?", "Its key and models are removed from the server.", "Delete", {
            model.deleteProvider(existing.name)
            onClose()
        }) { removing = false }
    }
}

@Composable
fun MediaPage(state: SettingsState, model: SettingsModel) {
    val settings = state.settings ?: return
    val media = settings.media ?: Media()
    // The server replaces all of these together.
    fun save(next: Media) = model.change {
        put("media", buildJsonObject {
            put("vision", next.vision)
            put("ocr", next.ocr)
            put("audio_in", next.audioIn)
            put("audio_in_mode", next.audioInMode.ifEmpty { "transcription" })
            put("audio_out", next.audioOut)
            put("audio_out_voice", next.audioOutVoice)
        })
    }
    Hint("Specialist models for what the chat model cannot do, from any provider you have added.")
    PickerRow("Vision: images and screenshots", media.vision, state.modelRefs("image"), "Not set") { save(media.copy(vision = it)) }
    PickerRow("OCR: PDFs and scans", media.ocr, state.modelRefs("image"), "Not set") { save(media.copy(ocr = it)) }
    PickerRow("Audio in: hearing", media.audioIn, state.modelRefs("audio"), "Not set") { save(media.copy(audioIn = it)) }
    ChoiceRow(
        "Audio input mode",
        media.audioInMode.ifEmpty { "transcription" },
        listOf("transcription" to "Transcription endpoint", "chat_audio" to "Chat audio input"),
    ) { save(media.copy(audioInMode = it)) }
    PickerRow("Audio out: speech", media.audioOut, state.modelRefs("audio", output = true), "Not set") { save(media.copy(audioOut = it)) }
    TextRow("Default voice", media.audioOutVoice, shown = media.audioOutVoice.ifEmpty { "Not set" }) {
        save(media.copy(audioOutVoice = it))
    }
}
