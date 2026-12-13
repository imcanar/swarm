package com.canalpeer.tv

import android.app.Activity
import android.content.Context
import java.util.Locale
import mobile.Mobile

/** The version as the viewer sees it, with its build number, so two builds of one version are told apart. */
val versionLabel = "${BuildConfig.VERSION_NAME} (${BuildConfig.BUILD_NUMBER})"

/**
 * The notes show once after each update, a new version or a new build of it, and
 * never on a fresh install. [seen] is the label that last ran here, null before
 * builds had one; [updated], whether this install replaced another.
 */
fun showNotes(seen: String?, label: String, updated: Boolean) = seen != label && (seen != null || updated)

// Not "notes_seen", which held a versionCode, an Int.
private const val NOTES_SEEN = "notes_seen_build"

/** What changed in this version, once after an update: viewers find new things without being told. */
fun Activity.offerNotes() {
    val prefs = getSharedPreferences("settings", Context.MODE_PRIVATE)
    val seen = prefs.getString(NOTES_SEEN, null)
    if (seen == versionLabel) return
    prefs.edit().putString(NOTES_SEEN, versionLabel).apply()
    val info = packageManager.getPackageInfo(packageName, 0)
    if (showNotes(seen, versionLabel, info.firstInstallTime != info.lastUpdateTime) && notes().isNotEmpty()) openNotes()
}

/** This version's notes, from core/changelog (the same text as the site and GitHub), in Spanish or English. */
private fun notes() = Mobile.notes(BuildConfig.VERSION_NAME, if (Locale.getDefault().language == "es") "es" else "en")

/** This version's notes: after an update, and whenever the viewer taps the version. */
fun Activity.openNotes() {
    val lines = notes().lines().filter { it.isNotEmpty() }
    dialog().setTitle(getString(R.string.whats_new, versionLabel))
        .setMessage(if (lines.isEmpty()) getString(R.string.no_notes) else lines.joinToString("\n\n") { "• $it" })
        .setPositiveButton(R.string.got_it, null)
        .show()
}
