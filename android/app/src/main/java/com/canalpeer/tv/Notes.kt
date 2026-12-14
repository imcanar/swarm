package com.canalpeer.tv

import android.app.Activity
import android.content.Context
import java.util.Locale
import mobile.Mobile

/**
 * The notes show once after each update and never on a fresh install. [seen] is the
 * version that last ran here ("1.0.1 (3)" up to 1.0.1), null before it was stored;
 * [updated], whether this install replaced another.
 */
fun showNotes(seen: String?, version: String, updated: Boolean) = seen != version && (seen != null || updated)

// Not "notes_seen", which held a versionCode, an Int.
private const val NOTES_SEEN = "notes_seen_build"

/** What changed in this version, once after an update: viewers find new things without being told. */
fun Activity.offerNotes() {
    val prefs = getSharedPreferences("settings", Context.MODE_PRIVATE)
    val seen = prefs.getString(NOTES_SEEN, null)
    if (seen == BuildConfig.VERSION_NAME) return
    prefs.edit().putString(NOTES_SEEN, BuildConfig.VERSION_NAME).apply()
    val info = packageManager.getPackageInfo(packageName, 0)
    if (showNotes(seen, BuildConfig.VERSION_NAME, info.firstInstallTime != info.lastUpdateTime) && notes().isNotEmpty()) openNotes()
}

/** This version's notes, from core/changelog (the same text as the site and GitHub), in Spanish or English. */
private fun notes() = Mobile.notes(BuildConfig.VERSION_NAME, if (Locale.getDefault().language == "es") "es" else "en")

/** This version's notes: after an update, and whenever the viewer taps the version. */
fun Activity.openNotes() {
    val lines = notes().lines().filter { it.isNotEmpty() }
    dialog().setTitle(getString(R.string.whats_new, BuildConfig.VERSION_NAME))
        .setMessage(if (lines.isEmpty()) getString(R.string.no_notes) else lines.joinToString("\n\n") { "• $it" })
        .setPositiveButton(R.string.got_it, null)
        .show()
}
