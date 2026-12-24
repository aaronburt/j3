package dev.aaronburt.jammy.update

import java.io.File
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/** How long after a check coming back to the app checks again. */
private const val RECHECK_MILLIS = 6 * 60 * 60 * 1000L
private const val SHOWN_CHANGES = 8

data class Change(val commit: String, val subject: String)

/** A published release, as far as this app cares. [changes] is newest first. */
data class Release(
    val version: String,
    val size: Long,
    val apkUrl: String,
    val sumsUrl: String,
    val changes: List<Change>,
)

enum class UpdatePhase { IDLE, CHECKING, CURRENT, AVAILABLE, DOWNLOADING, INSTALLING, FAILED }

data class UpdateState(
    /** False in a build that no release made, which has nothing to compare with. */
    val enabled: Boolean = false,
    val current: String = "",
    val phase: UpdatePhase = UpdatePhase.IDLE,
    val release: Release? = null,
    val downloaded: Long = 0,
    /** What changed in the app since this build. */
    val changes: List<String> = emptyList(),
    val auto: Boolean = true,
    /** The version the person said "Later" to. */
    val dismissed: String = "",
    /** Android has to be told that Jammy may install apps. */
    val needsPermission: Boolean = false,
    val error: String? = null,
) {
    val offerOnHome get() = phase == UpdatePhase.AVAILABLE && release != null && release.version != dismissed
}

/** What Android and GitHub do for [UpdateModel]. */
interface UpdatePlatform {
    fun canInstall(): Boolean
    suspend fun latest(): Release?
    suspend fun download(release: Release, progress: (Long) -> Unit): File
    suspend fun install(apk: File)
}

interface UpdatePrefs {
    var auto: Boolean
    var dismissed: String
}

/** True if [other] is a later Major.Minor version than [current]. */
fun isNewer(other: String, current: String): Boolean {
    fun parts(v: String) = v.removePrefix("v").split('.').map { it.toIntOrNull() }
        .takeIf { it.size == 2 && null !in it }?.filterNotNull()
    val a = parts(other) ?: return false
    val b = parts(current) ?: return false
    return a[0] > b[0] || (a[0] == b[0] && a[1] > b[1])
}

/**
 * Updates the app from its own releases. [commit] is the last change to the app
 * that this build has: every release carries an APK, so only one with a
 * different commit is worth offering.
 */
class UpdateModel(
    private val scope: CoroutineScope,
    private val platform: UpdatePlatform,
    private val prefs: UpdatePrefs,
    current: String,
    private val commit: String,
    private val now: () -> Long = System::currentTimeMillis,
) {
    val enabled = commit.isNotEmpty()

    private val _state = MutableStateFlow(
        UpdateState(enabled = enabled, current = current, auto = prefs.auto, dismissed = prefs.dismissed),
    )
    val state: StateFlow<UpdateState> = _state.asStateFlow()

    private var work: Job? = null
    private var checkedAt: Long? = null

    /** True while a check, download or install is under way. */
    private val busy get() = _state.value.phase.let {
        it == UpdatePhase.CHECKING || it == UpdatePhase.DOWNLOADING || it == UpdatePhase.INSTALLING
    }

    /** The app came to the front. */
    fun onForeground() {
        // Back from Android's settings, where installing was allowed.
        if (_state.value.needsPermission && platform.canInstall()) return update()
        val last = checkedAt
        if (_state.value.auto && (last == null || now() - last >= RECHECK_MILLIS)) check()
    }

    fun check() {
        if (!_state.value.enabled || busy) return
        _state.update { it.copy(phase = UpdatePhase.CHECKING, error = null) }
        work = scope.launch {
            try {
                val release = platform.latest()
                checkedAt = now()
                val offered = release?.takeIf {
                    isNewer(it.version, _state.value.current) && it.changes.firstOrNull()?.commit.orEmpty() !in setOf("", commit)
                }
                _state.update { s ->
                    s.copy(
                        phase = if (offered == null) UpdatePhase.CURRENT else UpdatePhase.AVAILABLE,
                        release = offered,
                        changes = offered?.changes.orEmpty().takeWhile { it.commit != commit }.take(SHOWN_CHANGES).map { it.subject },
                        needsPermission = false,
                    )
                }
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                failed("Couldn't check for updates. Check your connection.")
            }
        }
    }

    fun update() {
        val release = _state.value.release ?: return check()
        if (busy) return
        if (!platform.canInstall()) {
            _state.update { it.copy(phase = UpdatePhase.AVAILABLE, needsPermission = true, error = null) }
            return
        }
        _state.update { it.copy(phase = UpdatePhase.DOWNLOADING, downloaded = 0, needsPermission = false, error = null) }
        work = scope.launch {
            try {
                val apk = platform.download(release) { done -> _state.update { it.copy(downloaded = done) } }
                _state.update { it.copy(phase = UpdatePhase.INSTALLING) }
                platform.install(apk)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                failed("Couldn't download the update. Nothing on the phone changed.")
            }
        }
    }

    fun cancel() {
        if (_state.value.phase != UpdatePhase.DOWNLOADING) return
        work?.cancel()
        _state.update { it.copy(phase = UpdatePhase.AVAILABLE) }
    }

    /** Android did not install it. A [reason] of null means the person said no. */
    fun installFailed(reason: String?) {
        if (reason == null) _state.update { it.copy(phase = UpdatePhase.AVAILABLE) }
        else failed("Android couldn't install the update: $reason")
    }

    fun later() {
        val version = _state.value.release?.version ?: return
        prefs.dismissed = version
        _state.update { it.copy(dismissed = version) }
    }

    fun setAuto(on: Boolean) {
        prefs.auto = on
        _state.update { it.copy(auto = on) }
    }

    private fun failed(message: String) = _state.update { it.copy(phase = UpdatePhase.FAILED, error = message) }
}
