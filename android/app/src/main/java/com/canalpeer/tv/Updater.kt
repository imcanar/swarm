package com.canalpeer.tv

import android.app.Activity
import android.app.AlertDialog
import android.app.Application
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.widget.Toast
import androidx.core.content.FileProvider
import android.util.Log
import java.io.File
import java.lang.ref.WeakReference
import java.net.InetSocketAddress
import java.net.Proxy
import java.net.URL
import kotlin.concurrent.thread
import mobile.Mobile

// Where the current version is announced: Swarm's GitHub releases, each with a
// latest.json beside its APK. A list, so a mirror can be added.
private val LATEST = listOf(
    "https://github.com/imcanar/swarm/releases/latest/download/latest.json",
)
private const val TIMEOUT_MS = 15_000

data class Release(val name: String, val code: Int, val urls: List<String>)

/** Android's versionCode for "major.minor.patch"; minor and patch stay below 100. */
fun versionCode(name: String): Int {
    val (major, minor, patch) = name.split('.').map(String::toInt)
    return major * 10_000 + minor * 100 + patch
}

/**
 * {"version": "x.y.z", "url": "https://…apk"}, or null for anything else. The
 * digits are bounded: a number versionCode cannot hold would throw on the thread
 * that checks for updates, at every launch.
 */
fun parseLatest(json: String): Release? {
    val version = Regex(""""version"\s*:\s*"(\d{1,4}\.\d{1,2}\.\d{1,2})"""").find(json)?.groupValues?.get(1) ?: return null
    val url = Regex(""""url"\s*:\s*"(https://[^"]+\.apk)"""").find(json)?.groupValues?.get(1) ?: return null
    return Release(version, versionCode(version), listOf(url))
}

/** The newest release any source announces, with the APK of every source that announces it. */
fun pickLatest(bodies: List<String?>): Release? {
    var best: Release? = null
    for (r in bodies.mapNotNull { it?.let(::parseLatest) }) {
        val b = best
        best = when {
            b == null || r.code > b.code -> r
            r.code == b.code -> b.copy(urls = b.urls + r.urls)
            else -> b
        }
    }
    return best
}

// Through the core's local SOCKS proxy while WARP is wanted, so the update check and
// download take the same route as everything else; direct otherwise.
private fun proxy(): Proxy {
    val addr = Mobile.proxyAddr()
    val proxy = if (addr.isEmpty()) Proxy.NO_PROXY
        else Proxy(Proxy.Type.SOCKS, InetSocketAddress("127.0.0.1", addr.substringAfterLast(':').toInt()))
    Log.i("canalpeer", "updater via $proxy")
    return proxy
}

private fun fetch(url: String) = URL(url).openConnection(proxy()).apply {
    connectTimeout = TIMEOUT_MS
    readTimeout = TIMEOUT_MS
}.getInputStream()

object Updater {
    private val main = Handler(Looper.getMainLooper())
    // One download per process, whatever happens to the screen that asked for it: a
    // rotation recreates the launcher, whose new banner follows the same download.
    private var downloading = false // main thread
    private var progress: (Int) -> Unit = {}
    private var done: (Boolean) -> Unit = {}
    // Android 10+ silently refuses an installer started from the background: it opens
    // from a screen of the app in front, now or when one next comes to the front.
    private var resumed: WeakReference<Activity>? = null // main thread
    private var ready: File? = null // downloaded and checked, its installer not opened yet
    private var hooked = false

    /** A download is running: its progress and end go to these callbacks from now on. Returns whether one is. */
    fun follow(onProgress: (Int) -> Unit, onDone: (Boolean) -> Unit): Boolean {
        if (!downloading) return false
        progress = onProgress
        done = onDone
        return true
    }

    /**
     * Calls back on the main thread with a newer release. No network bothers nobody, unless
     * the viewer asked: [onNone] gets whether the releases were reached, when there is none.
     */
    fun check(activity: Activity, onNone: (Boolean) -> Unit = {}, onNewer: (Release) -> Unit): Thread {
        hook(activity.application) // from onCreate: this screen's own resume is seen
        return thread { checkNow(activity, onNone, onNewer) }
    }

    private fun checkNow(activity: Activity, onNone: (Boolean) -> Unit, onNewer: (Release) -> Unit) {
        val bodies = arrayOfNulls<String>(LATEST.size)
        LATEST.mapIndexed { i, url ->
            thread {
                bodies[i] = try {
                    fetch(url).use { it.readBytes().decodeToString() }
                } catch (e: Exception) {
                    null
                }
            }
        }.forEach { it.join() }
        val latest = pickLatest(bodies.toList())
        activity.runOnUiThread { if (latest != null && latest.code > BuildConfig.VERSION_CODE) onNewer(latest) else onNone(latest != null) }
    }

    private fun hook(app: Application) {
        if (hooked) return
        hooked = true
        app.registerActivityLifecycleCallbacks(object : Application.ActivityLifecycleCallbacks {
            override fun onActivityResumed(a: Activity) {
                resumed = WeakReference(a)
                if (ready != null) openInstaller(a)
            }
            override fun onActivityPaused(a: Activity) {
                if (resumed?.get() === a) resumed = null
            }
            override fun onActivityCreated(a: Activity, b: Bundle?) {}
            override fun onActivityStarted(a: Activity) {}
            override fun onActivityStopped(a: Activity) {}
            override fun onActivitySaveInstanceState(a: Activity, b: Bundle) {}
            override fun onActivityDestroyed(a: Activity) {}
        })
    }

    /**
     * Asks, then downloads and opens the installer. [onProgress] gets 0-100 (-1 when the
     * size is unknown) while the APK downloads, on the main thread; [onDone] gets
     * whether the installer opened.
     */
    fun offer(activity: Activity, release: Release, onProgress: (Int) -> Unit = {}, onDone: (Boolean) -> Unit = {}) {
        if (activity.isFinishing || follow(onProgress, onDone)) return
        AlertDialog.Builder(activity)
            .setMessage(activity.getString(R.string.update_available, release.name, BuildConfig.VERSION_NAME))
            .setPositiveButton(R.string.update_install) { _, _ ->
                // Before Android 8 the global "unknown sources" switch rules, and it is
                // on: that is how Swarm itself got installed.
                if (Build.VERSION.SDK_INT < 26 || activity.packageManager.canRequestPackageInstalls()) {
                    if (follow(onProgress, onDone)) return@setPositiveButton // asked twice, from two screens
                    downloading = true
                    progress = onProgress
                    done = onDone
                    onProgress(0)
                    install(activity.applicationContext, release)
                } else {
                    explainPermission(activity) { onDone(false) }
                }
            }
            .setNegativeButton(R.string.update_later) { _, _ -> onDone(false) }
            .setOnCancelListener { onDone(false) }
            .show()
    }

    // The first update needs "install unknown apps" for Swarm. Say so before
    // sending a non-technical viewer into system settings.
    private fun explainPermission(activity: Activity, onDone: () -> Unit) {
        AlertDialog.Builder(activity)
            .setMessage(R.string.update_permission)
            .setPositiveButton(R.string.update_open_settings) { _, _ ->
                // Some TV builds have no such screen: the security one holds the switch there.
                try {
                    activity.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                        Uri.parse("package:${activity.packageName}")))
                } catch (e: ActivityNotFoundException) {
                    try {
                        activity.startActivity(Intent(Settings.ACTION_SECURITY_SETTINGS))
                    } catch (e: ActivityNotFoundException) {
                        Toast.makeText(activity, R.string.update_permission, Toast.LENGTH_LONG).show()
                    }
                }
                onDone()
            }
            .setNegativeButton(R.string.update_later) { _, _ -> onDone() }
            .setOnCancelListener { onDone() }
            .show()
    }

    // The application context: the screen that asked may be gone before the download ends.
    private fun install(app: Context, release: Release) = thread {
        val apk = try {
            File(app.cacheDir, "update.apk").delete() // where it was before it got a folder the provider shares
            val apk = File(File(app.cacheDir, "update").apply { mkdirs() }, "update.apk")
            // The first source that serves the APK; the next one if it is blocked.
            var error: Exception? = null
            for (url in release.urls) {
                error = try {
                    download(url, apk) { pct -> main.post { progress(pct) } }
                    null
                } catch (e: Exception) {
                    e
                }
                if (error == null) break
            }
            error?.let { throw it }
            // Android refuses another signature for this package, but would
            // install any other package as a new app from our own prompt.
            if (app.packageManager.getPackageArchiveInfo(apk.path, 0)?.packageName != app.packageName) {
                apk.delete()
                throw IllegalStateException("the download is not Swarm")
            }
            apk
        } catch (e: Exception) {
            main.post { Toast.makeText(app, R.string.update_failed, Toast.LENGTH_LONG).show() }
            null
        }
        main.post {
            if (apk == null) return@post finish(false)
            ready = apk
            // Nothing of the app in front: it opens at the next resume; the banner shows the download till then.
            resumed?.get()?.let(::openInstaller)
        }
    }

    // Main thread, from a resumed screen of the app.
    private fun openInstaller(a: Activity) {
        val apk = ready ?: return
        ready = null
        val opened = try {
            val uri = FileProvider.getUriForFile(a, "${a.packageName}.files", apk)
            a.startActivity(Intent(Intent.ACTION_VIEW)
                .setDataAndType(uri, "application/vnd.android.package-archive")
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION))
            true
        } catch (e: Exception) {
            Toast.makeText(a, R.string.update_failed, Toast.LENGTH_LONG).show()
            false
        }
        finish(opened)
    }

    private fun finish(opened: Boolean) {
        downloading = false
        done(opened)
        progress = {}
        done = {}
    }

    // Reports whole percents only, so the UI is posted ~100 times, not per buffer.
    private fun download(url: String, to: File, onProgress: (Int) -> Unit) {
        val conn = URL(url).openConnection(proxy()).apply {
            connectTimeout = TIMEOUT_MS
            readTimeout = TIMEOUT_MS
        }
        val total = conn.contentLengthLong
        conn.getInputStream().use { input ->
            to.outputStream().use { out ->
                val buf = ByteArray(64 * 1024)
                var done = 0L
                var shown = -2
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    out.write(buf, 0, n)
                    done += n
                    val pct = if (total > 0) (done * 100 / total).toInt() else -1
                    if (pct != shown) onProgress(pct).also { shown = pct }
                }
            }
        }
    }
}
