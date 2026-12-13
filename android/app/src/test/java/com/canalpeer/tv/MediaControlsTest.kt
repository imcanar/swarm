package com.canalpeer.tv

import android.media.session.PlaybackState
import org.junit.Assert.assertEquals
import org.junit.Test

class MediaControlsTest {
    private val channel = MediaNow("One", "", PlaybackState.STATE_PLAYING, canZap = false, durationMs = 0)

    private fun offers(now: MediaNow, action: Long) = mediaActions(now) and action != 0L

    @Test fun aChannelDoesNotSeek() {
        assertEquals(true, offers(channel, PlaybackState.ACTION_PLAY_PAUSE))
        assertEquals(false, offers(channel, PlaybackState.ACTION_SEEK_TO))
        assertEquals(true, offers(channel.copy(durationMs = 60_000), PlaybackState.ACTION_SEEK_TO))
    }

    @Test fun nextAndPreviousNeedAList() {
        assertEquals(false, offers(channel, PlaybackState.ACTION_SKIP_TO_NEXT))
        assertEquals(true, offers(channel.copy(canZap = true), PlaybackState.ACTION_SKIP_TO_NEXT))
        assertEquals(true, offers(channel.copy(canZap = true), PlaybackState.ACTION_SKIP_TO_PREVIOUS))
    }
}
