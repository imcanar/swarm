package com.canalpeer.tv

import android.app.Activity
import android.media.MediaMetadata
import android.media.session.MediaSession
import android.media.session.PlaybackState

/** What the player is doing, as the system's controls show it. [durationMs] is a movie's, 0 for a channel. */
data class MediaNow(
    val title: String,
    val show: String,
    val state: Int, // PlaybackState.STATE_*
    val canZap: Boolean,
    val durationMs: Long,
)

/** What the system's controls offer: a movie seeks, and the list's other channels are next and previous. */
fun mediaActions(now: MediaNow): Long {
    var a = PlaybackState.ACTION_PLAY or PlaybackState.ACTION_PAUSE or PlaybackState.ACTION_PLAY_PAUSE or
        PlaybackState.ACTION_STOP or PlaybackState.ACTION_REWIND or PlaybackState.ACTION_FAST_FORWARD
    if (now.canZap) a = a or PlaybackState.ACTION_SKIP_TO_NEXT or PlaybackState.ACTION_SKIP_TO_PREVIOUS
    if (now.durationMs > 0) a = a or PlaybackState.ACTION_SEEK_TO
    return a
}

/**
 * The player as Android knows it: a headset's buttons, a remote's media keys and the
 * buttons of the picture in picture window reach [callback]. Main thread only.
 */
class MediaControls(activity: Activity, callback: MediaSession.Callback) {
    private val session = MediaSession(activity, "Swarm").apply {
        setCallback(callback)
        @Suppress("DEPRECATION") // always on since Android 8; Android 7 (older Fire TVs) asks for them
        setFlags(MediaSession.FLAG_HANDLES_MEDIA_BUTTONS or MediaSession.FLAG_HANDLES_TRANSPORT_CONTROLS)
    }
    private var told: MediaNow? = null

    /** Tells the system what changed; the position only then, as it counts on from there by itself. */
    fun show(now: MediaNow, positionMs: Long) {
        if (now == told) return
        val playing = now.state == PlaybackState.STATE_PLAYING
        session.setPlaybackState(PlaybackState.Builder()
            .setActions(mediaActions(now))
            .setState(now.state, if (now.durationMs > 0) positionMs else PlaybackState.PLAYBACK_POSITION_UNKNOWN, if (playing) 1f else 0f)
            .build())
        val before = told
        told = now
        if (before != null && before.copy(state = now.state, canZap = now.canZap) == now) return
        session.setMetadata(MediaMetadata.Builder()
            .putString(MediaMetadata.METADATA_KEY_TITLE, now.title)
            .putString(MediaMetadata.METADATA_KEY_ARTIST, now.show)
            .putLong(MediaMetadata.METADATA_KEY_DURATION, if (now.durationMs > 0) now.durationMs else -1) // -1: live
            .build())
    }

    fun active(on: Boolean) {
        session.isActive = on
    }

    fun release() = session.release()
}
