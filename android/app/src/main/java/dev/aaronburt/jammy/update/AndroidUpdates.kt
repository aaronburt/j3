package dev.aaronburt.jammy.update

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.os.Build
import android.provider.Settings
import androidx.core.content.edit
import androidx.core.net.toUri
import java.io.File
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.withContext

/** What Android says about an install, until the app has dealt with it. */
sealed interface InstallEvent {
    /** Android wants the person to agree. Only a visible activity can show that. */
    data class Confirm(val prompt: Intent) : InstallEvent
    data class Failed(val reason: String?) : InstallEvent
}

val installEvents = MutableStateFlow<InstallEvent?>(null)

class InstallReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        installEvents.value = when (val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)) {
            PackageInstaller.STATUS_SUCCESS -> null
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                val prompt = if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)
                else @Suppress("DEPRECATION") intent.getParcelableExtra(Intent.EXTRA_INTENT)
                prompt?.let { InstallEvent.Confirm(it) } ?: InstallEvent.Failed("it did not say how to confirm")
            }
            PackageInstaller.STATUS_FAILURE_ABORTED -> InstallEvent.Failed(null)
            else -> InstallEvent.Failed(intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE) ?: "status $status")
        }
    }
}

/** The page where the person allows Jammy to install apps. */
fun allowInstallsIntent(context: Context) =
    Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, "package:${context.packageName}".toUri())

class AndroidUpdates(private val context: Context, private val releases: GitHubReleases = GitHubReleases()) : UpdatePlatform {
    override fun canInstall() = context.packageManager.canRequestPackageInstalls()

    override suspend fun latest() = releases.latest()

    override suspend fun download(release: Release, progress: (Long) -> Unit) =
        releases.download(release, File(context.cacheDir, "update.apk"), progress)

    /** Android itself refuses an APK that is not signed with this app's key. */
    override suspend fun install(apk: File) = withContext(Dispatchers.IO) {
        val installer = context.packageManager.packageInstaller
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL)
        params.setAppPackageName(context.packageName)
        // Honoured once Jammy has installed itself before; until then Android asks.
        if (Build.VERSION.SDK_INT >= 31) params.setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED)
        val id = installer.createSession(params)
        try {
            installer.openSession(id).use { session ->
                session.openWrite("jammy.apk", 0, apk.length()).use { output ->
                    apk.inputStream().use { it.copyTo(output) }
                    session.fsync(output)
                }
                // Mutable, because Android adds the outcome to it. It names our own receiver.
                val flags = PendingIntent.FLAG_UPDATE_CURRENT or if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
                val outcome = PendingIntent.getBroadcast(context, id, Intent(context, InstallReceiver::class.java), flags)
                session.commit(outcome.intentSender)
            }
        } catch (e: Exception) {
            runCatching { installer.abandonSession(id) }
            throw e
        }
    }
}

class PreferenceUpdatePrefs(context: Context) : UpdatePrefs {
    private val prefs = context.getSharedPreferences("jammy-update", Context.MODE_PRIVATE)

    override var auto: Boolean
        get() = prefs.getBoolean("auto", true)
        set(value) = prefs.edit { putBoolean("auto", value) }

    override var dismissed: String
        get() = prefs.getString("dismissed", "").orEmpty()
        set(value) = prefs.edit { putString("dismissed", value) }
}
