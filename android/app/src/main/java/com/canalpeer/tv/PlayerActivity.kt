package com.canalpeer.tv

import android.app.Activity
import android.app.AlertDialog
import android.app.PictureInPictureParams
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Rect
import android.media.AudioManager
import android.media.session.MediaSession
import android.media.session.PlaybackState
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import android.util.Rational
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.widget.FrameLayout
import android.widget.ImageButton
import android.widget.LinearLayout
import android.widget.PopupMenu
import android.widget.SeekBar
import android.widget.TextView
import android.net.Uri
import android.view.GestureDetector
import android.view.MotionEvent
import android.widget.Toast
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks
import androidx.annotation.OptIn
import androidx.annotation.RequiresApi
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlaybackException
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.analytics.AnalyticsListener
import androidx.media3.exoplayer.mediacodec.MediaCodecSelector
import androidx.media3.exoplayer.source.ProgressiveMediaSource
import androidx.media3.exoplayer.util.EventLogger
import androidx.media3.ui.AspectRatioFrameLayout
import androidx.media3.ui.DefaultTimeBar
import androidx.media3.ui.PlayerView
import androidx.media3.ui.TimeBar
import androidx.core.graphics.Insets
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import java.io.File
import java.lang.ref.WeakReference
import java.util.Locale
import java.util.concurrent.Executors
import mobile.Mobile
import mobile.Options
import mobile.Session
import mobile.Status

private const val TAG = "canalpeer"
private const val SEEK_STEP_MS = 5_000L
private const val MOVIE_STEP_MS = 60_000L
private const val LIVE_MS = 13_000L // the core never jumps nearer than ~12 s to the edge

// The core's sessions start and stop here, one at a time and off the main thread:
// a stop waits for the session's goroutines (a movie's torrent client too), which
// on a slow TV stick would freeze the screen. Shared by every player, so a new
// player's start waits for the stop of the one it replaced.
private val core = Executors.newSingleThreadExecutor()

// Media3's renderer errors, decoder selection and time bar are "unstable" API: this
// player uses them on purpose and is rebuilt against each Media3 update.
@OptIn(UnstableApi::class)
class PlayerActivity : Activity() {
    private val main = Handler(Looper.getMainLooper())
    private val later = Handler(Looper.getMainLooper()) // never cleared with main: a started session must be adopted or stopped
    private var starts = 0 // the session start that may still land; main thread
    private var asking = false // the notifications prompt is up: not the viewer leaving
    private lateinit var statusView: TextView
    private lateinit var infoView: TextView
    private lateinit var view: PlayerView
    private var session: Session? = null
    private var player: ExoPlayer? = null
    private var last: Status? = null
    private var buffering = false
    private var bufferingSince = 0L
    private var everReady = false
    private var cuts = CutTracker { System.currentTimeMillis() }
    private val shown = PlayClock { System.currentTimeMillis() }
    private val controls = Controls { System.currentTimeMillis() }
    private var touch = false // phones and tablets get the iPhone's controls; TVs open them with OK
    private lateinit var controlsView: View
    private val audio by lazy { getSystemService(AudioManager::class.java) }
    private var fullscreen = false
    private var updateWaiting = false
    private var videoDecoder = "" // shown in the info line: support asks for it
    private val failedDecoders = mutableSetOf<String>()
    private lateinit var settings: SettingsPanel
    private val onEngine = { settings.refresh() } // the setting went back to Off behind the panel
    private lateinit var sendSheet: SendSheet
    private var contentId = "" // what Send to TV sends
    private lateinit var panel: ChannelPanel
    private lateinit var media: MediaControls
    private val watched = object : Lists.Watch {
        override val list get() = Lists.panelList(contentId)
        override val visible get() = panel.visible
        override val only get() = contentId.takeIf { !panel.isOpen }
    }
    private val onLists = {
        renderNow()
        panel.render()
    }

    private val poll = object : Runnable {
        override fun run() {
            val s = session ?: return
            val st = s.status()
            last = st
            if (st.phase == "playing" && player == null) startPlayer(s.url())
            sendSheet.render() // a movie is known once resolved
            unstick(st)
            render()
            if (st.phase != "failed") main.postDelayed(this, 1000)
        }
    }

    private val listener = object : Player.Listener {
        override fun onIsPlayingChanged(isPlaying: Boolean) = shown.playing(isPlaying)

        override fun onTracksChanged(tracks: Tracks) = renderControls()

        override fun onPlaybackStateChanged(state: Int) {
            if (state == Player.STATE_IDLE) return // stop() on reopen: the cut goes on
            if (state == Player.STATE_ENDED && last?.vod == true) return leave() // the movie ended
            if (state == Player.STATE_BUFFERING && !buffering) bufferingSince = System.currentTimeMillis()
            buffering = state == Player.STATE_BUFFERING
            if (state == Player.STATE_READY) everReady = true
            when (state) {
                Player.STATE_BUFFERING -> cuts.onBuffering()
                Player.STATE_READY -> cuts.onReady()?.let(::logCut)
            }
            render()
        }

        // Never leave the viewer on an error: reopen the local stream and carry on.
        override fun onPlayerError(error: PlaybackException) {
            // The video decoder broke mid-stream: the reopen below picks the next one.
            if (error is ExoPlaybackException && error.type == ExoPlaybackException.TYPE_RENDERER &&
                MimeTypes.isVideo(error.rendererFormat?.sampleMimeType) && videoDecoder.isNotEmpty()) {
                Log.w(TAG, "video decoder $videoDecoder failed; trying the next one")
                failedDecoders += videoDecoder
            }
            cuts.onError()
            if (!buffering) bufferingSince = System.currentTimeMillis()
            buffering = true
            render()
            main.postDelayed({
                if (last?.phase != "failed") player?.let { reopen(it) }
            }, 1000)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_player)
        applySharing() // before the report
        Mobile.reportOpen(if (touchDevice(packageManager)) "android" else "android-tv", BuildConfig.VERSION_NAME, vpnMode, historyDir())
        statusView = findViewById(R.id.status)
        infoView = findViewById(R.id.info)
        view = findViewById(R.id.player)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        controlsView = findViewById(R.id.controls)
        touch = touchDevice(packageManager)
        settings = SettingsPanel(this, findViewById(android.R.id.content),
            { settingRows(onVpn = ::switchVpn, onDecoding = { redecode() }, onAsk = { asking = true }) },
            { if (last?.outbound == "warp") getString(R.string.vpn_in_use) else null })
        sendSheet = SendSheet(this, findViewById(android.R.id.content), ::playingOn)
        Lists.init(this)
        panel = ChannelPanel(this, findViewById(android.R.id.content), { contentId }, ::zapTo)
        media = MediaControls(this, mediaKeys)
        useCutout()
        setUpControls()
        // The small window opens from where the picture is, which a rotation moves.
        view.videoSurfaceView?.addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ -> updatePip() }
        // One player at a time: a link opened from another app while one plays (in
        // picture in picture, say) replaces it instead of playing both.
        current?.get()?.finish()
        current = WeakReference(this)
        // A link may open the player straight, the launcher never seen: the route is set before the update check.
        Mobile.setVpn(vpnMode, historyDir())
        // Back returns to whatever opened the link; only a waiting update sends the viewer to the launcher.
        Updater.check(this) { updateWaiting = true }
    }

    override fun onStart() {
        super.onStart()
        TvReceiver.start(this)
        EngineService.observe(onEngine)
        media.active(true)
        startSession()
        // The panel's list stays fresh while it plays: its guide and signal.
        Lists.observe(onLists)
        Lists.watch(watched)
    }

    /** Plays the channel [step] places from this one in its list, wrapping round. */
    private fun zap(step: Int) {
        zapTarget(neighbours(Lists.panelList(contentId)), contentId, step)?.let(::zapTo)
    }

    // Another channel, in this same player: as a channel sent from a phone.
    private fun zapTo(id: String) {
        if (id == contentId) return
        setIntent(Intent(intent).setData(Uri.parse(aceLink(id))))
        sendSheet.close()
        restartSession()
        // The new channel's name shows, unless the panel covers it. A TV says it in a toast
        // instead: its controls would take the arrows the next change needs, and put the
        // focus on Stop, where the next OK would close the player.
        if (!panel.isOpen) {
            if (touch) controls.touched() else {
                seekToast?.cancel()
                seekToast = Toast.makeText(this, nowName(), Toast.LENGTH_SHORT).also { it.show() }
            }
        }
        renderNow()
        panel.render()
    }

    // The channel's name as its list has it, else its id's ends.
    private fun nowName() = Lists.panelList(contentId)?.channels?.firstOrNull { it.id == contentId }?.let { title(it) } ?: shortId(contentId)

    // The channel's name, and what it shows now.
    private fun renderNow() {
        val row = findViewById<View>(R.id.nowRow)
        row.visibility = if (Lists.lists.isEmpty() || contentId.isEmpty()) View.GONE else View.VISIBLE
        if (row.visibility != View.VISIBLE) return
        findViewById<TextView>(R.id.nowName).text = nowName()
        val show = findViewById<TextView>(R.id.nowShow)
        val n = Lists.now[contentId]
        show.text = n?.let { nowLine(it) }
        show.visibility = if (n == null) View.GONE else View.VISIBLE
    }

    // A channel sent from a phone while this one plays: switch to it here.
    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        sendSheet.close() // it would send the old channel
        restartSession()
    }

    private fun startSession() {
        contentId = ""
        val id = try {
            Mobile.normalize(intent.dataString ?: "")
        } catch (e: Exception) {
            showFailure(getString(R.string.err_bad_link))
            return
        }
        contentId = id
        renderNow()
        Lists.poke() // its programme: with the panel closed, only one channel's is asked
        val options = Options().apply {
            contentID = id
            cacheDir = this@PlayerActivity.cacheDir.absolutePath
            dataDir = historyDir()
            vpn = vpnMode
        }
        val mine = ++starts
        core.execute {
            val s = try {
                Mobile.start(options)
            } catch (e: Exception) {
                Log.e(TAG, "start failed", e)
                later.post { if (mine == starts) showFailure(getString(R.string.err_network)) }
                return@execute
            }
            later.post {
                if (mine != starts) return@post core.execute { s.stop() } // stopped or replaced meanwhile
                session = s
                main.post(poll)
            }
        }
    }

    @Deprecated("Back is the only way out on a TV remote")
    override fun onBackPressed() = if (panel.isOpen) panel.close() else when (backAction(!touch && controlsShown(), updateWaiting)) {
        Back.HIDE_CONTROLS -> {
            controls.hide()
            render()
        }
        Back.LAUNCHER -> leave()
        Back.CALLER -> finish()
    }

    fun leave() = toLauncher()

    // The TV took the channel, or a DLNA TV is to get it from this phone: this phone's
    // player stops (the core's stream has one reader) and says where it went.
    private fun playingOn(t: Target) {
        stopPlayback()
        if (t.kind == Kind.DLNA) DlnaSendService.start(this, contentId, t)
        startActivity(PlayingOnActivity.intent(this, t))
        finish()
    }

    // Home while watching on a phone keeps the channel in a small window. Closing that
    // window stops the activity, and onStop ends the stream as always. From Android 12 on
    // the system opens it by itself (updatePip).
    override fun onUserLeaveHint() {
        super.onUserLeaveHint()
        if (asking) return // the system's notifications prompt opened over the player
        sendSheet.close() // discovery and its multicast lock stop in the small window
        if (player != null && Build.VERSION.SDK_INT < 31) enterPip()
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        asking = false
    }

    // Phones only: on a TV the remote can hardly get back from the small window.
    private fun pipAllowed() = Build.VERSION.SDK_INT >= 26 && touch &&
        packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)

    private fun enterPip() {
        if (Build.VERSION.SDK_INT < 26 || !pipAllowed() || isInPictureInPictureMode) return
        settings.close() // it would cover the whole small window
        showPicture(Picture.FIT) // before the window shrinks, not after
        enterPictureInPictureMode(pipParams())
    }

    @RequiresApi(26)
    private fun pipParams(): PictureInPictureParams = PictureInPictureParams.Builder().setAspectRatio(Rational(16, 9)).apply {
        val picture = Rect()
        if (view.videoSurfaceView?.getGlobalVisibleRect(picture) == true) setSourceRectHint(picture)
        if (Build.VERSION.SDK_INT >= 31) setAutoEnterEnabled(player != null)
    }.build()

    // Android 12 and later open the small window as the viewer leaves, the picture
    // shrinking into it, while a channel plays: not once it stopped or went to a TV.
    private fun updatePip() {
        if (Build.VERSION.SDK_INT >= 31 && pipAllowed() && !isInPictureInPictureMode) setPictureInPictureParams(pipParams())
    }

    override fun onPictureInPictureModeChanged(inPip: Boolean, config: Configuration) {
        super.onPictureInPictureModeChanged(inPip, config)
        if (inPip) { // whatever is over the picture would cover the whole small window
            settings.close()
            sendSheet.close()
            panel.close()
            statusView.visibility = View.GONE
            infoView.visibility = View.GONE
        } else updatePip() // what changed while it was small: a channel may have stopped
        render()
    }

    override fun onDestroy() {
        super.onDestroy()
        if (current?.get() === this) current = null
        media.release()
    }

    // Leaving the screen ends the stream: nothing downloads or uploads in the background.
    override fun onStop() {
        super.onStop()
        sendSheet.close()
        stopPlayback()
        media.active(false)
        finish()
        TvReceiver.stop()
        EngineService.unobserve(onEngine)
        Lists.unobserve(onLists)
        Lists.unwatch(watched)
    }

    // The player goes first: a paused player that stopped reading must not keep the server busy.
    private fun stopPlayback() {
        main.removeCallbacksAndMessages(null)
        later.removeCallbacks(vpnSwitch)
        // Left (or restarted) before a new route settled: it applies all the same, as in the launcher.
        if (vpnPending) {
            vpnPending = false
            Mobile.setVpn(vpnMode, historyDir())
        }
        player?.release()
        player = null
        updatePip()
        starts++ // a start still on its way is stopped as it lands
        session?.let { s -> core.execute { s.stop() } }
        session = null
    }

    // Same channel, new route: the session restarts, as Stop and play again would. Once
    // the choice settles: arrowing across Auto, On and Off on a TV passes through On.
    private var vpnPending = false
    private val vpnSwitch = Runnable {
        vpnPending = false
        Mobile.setVpn(vpnMode, historyDir())
        restartSession()
    }

    private fun switchVpn(@Suppress("UNUSED_PARAMETER") mode: String) {
        vpnPending = true
        later.removeCallbacks(vpnSwitch)
        later.postDelayed(vpnSwitch, 800)
    }

    private fun restartSession() {
        stopPlayback()
        // Another channel: what the last one showed and how it cut say nothing of it.
        shown.reset()
        cuts = CutTracker { System.currentTimeMillis() }
        last = null
        everReady = false
        buffering = false
        startSession()
        render()
    }

    // The decoder order is read when the player re-prepares (startPlayer's selector).
    private fun redecode() {
        player?.let {
            it.stop()
            cuts.onSeek() // a re-prepare the viewer asked for, not a cut
            reopen(it)
        }
    }

    private fun controlsShown() = controlsView.visibility == View.VISIBLE

    private fun openPanel() {
        controls.hide()
        render()
        panel.open()
    }

    // TV: the controls open on the centre button, or on Stop while a message covers it.
    private fun showControls() {
        controls.touched()
        render()
        val centre = findViewById<View>(R.id.centre)
        findViewById<View>(if (centre.visibility == View.VISIBLE) R.id.playPause else R.id.stop).requestFocus()
    }

    // The player view holds focus and would swallow keys before onKeyDown.
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (sendSheet.isOpen && event.keyCode == KeyEvent.KEYCODE_BACK) {
            if (event.action == KeyEvent.ACTION_DOWN) sendSheet.close()
            return true
        }
        // The settings panel takes the keys (Back included) while open; OK presses its options.
        // The remote's media keys still play and pause.
        if (settings.isOpen && event.keyCode !in MEDIA_KEYS) {
            controls.touched()
            if (event.action == KeyEvent.ACTION_DOWN && settings.onKey(event.keyCode)) return true
            return super.dispatchKeyEvent(event)
        }
        // The channel panel: the arrows and OK move through it and pick a channel; Back closes it.
        if (panel.isOpen && event.keyCode !in MEDIA_KEYS) return super.dispatchKeyEvent(event)
        // TV with the controls up: the arrows and OK move between and press them, as
        // anywhere in Android; every key keeps them up a while longer.
        if (!touch && controlsShown() && event.keyCode in NAV_KEYS) {
            controls.touched()
            val handled = super.dispatchKeyEvent(event)
            renderControls()
            return handled
        }
        val handled = when (event.keyCode) {
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, KeyEvent.KEYCODE_MEDIA_PAUSE, KeyEvent.KEYCODE_MEDIA_PLAY,
            KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_MENU,
            KeyEvent.KEYCODE_DPAD_LEFT, KeyEvent.KEYCODE_DPAD_RIGHT,
            KeyEvent.KEYCODE_MEDIA_REWIND, KeyEvent.KEYCODE_MEDIA_FAST_FORWARD,
            KeyEvent.KEYCODE_CHANNEL_UP, KeyEvent.KEYCODE_CHANNEL_DOWN, KeyEvent.KEYCODE_GUIDE -> true
            // A movie seeks a minute; a channel changes to the next or previous of its list.
            KeyEvent.KEYCODE_DPAD_UP, KeyEvent.KEYCODE_DPAD_DOWN -> last?.vod == true || !touch
            else -> false
        }
        if (!handled) return super.dispatchKeyEvent(event)
        if (event.action != KeyEvent.ACTION_DOWN || event.repeatCount > 0) return true
        when (event.keyCode) {
            // Pausing keeps downloading into the core's queue, so resuming leaves a bigger buffer.
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> {
                player?.let { it.playWhenReady = !it.playWhenReady }
                pausedFromRemote()
            }
            KeyEvent.KEYCODE_MEDIA_PAUSE -> {
                player?.playWhenReady = false
                pausedFromRemote()
            }
            KeyEvent.KEYCODE_MEDIA_PLAY -> player?.playWhenReady = true
            KeyEvent.KEYCODE_MENU -> openMenu()
            KeyEvent.KEYCODE_DPAD_LEFT, KeyEvent.KEYCODE_MEDIA_REWIND -> jump(-SEEK_STEP_MS)
            KeyEvent.KEYCODE_DPAD_RIGHT, KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> jump(SEEK_STEP_MS)
            KeyEvent.KEYCODE_DPAD_DOWN -> if (last?.vod == true) jump(-MOVIE_STEP_MS) else zap(-1)
            KeyEvent.KEYCODE_DPAD_UP -> if (last?.vod == true) jump(MOVIE_STEP_MS) else zap(1)
            KeyEvent.KEYCODE_CHANNEL_UP -> zap(1)
            KeyEvent.KEYCODE_CHANNEL_DOWN -> zap(-1)
            KeyEvent.KEYCODE_GUIDE -> openPanel()
            else -> if (touch) toggleInfo() else showControls() // OK: on a TV, the controls
        }
        render()
        return true
    }

    // TV: pausing brings the controls up; Play takes the focus, so the next OK resumes.
    private fun pausedFromRemote() {
        if (!touch && paused() && !settings.isOpen) showControls()
    }

    // What a headset, the system or the small window's buttons ask: what the keys above do.
    private val mediaKeys = object : MediaSession.Callback() {
        override fun onPlay() {
            player?.playWhenReady = true
            render()
        }

        override fun onPause() {
            player?.playWhenReady = false
            pausedFromRemote()
            render()
        }

        override fun onSkipToNext() = zap(1)
        override fun onSkipToPrevious() = zap(-1)
        override fun onFastForward() = jump(SEEK_STEP_MS)
        override fun onRewind() = jump(-SEEK_STEP_MS)

        override fun onSeekTo(pos: Long) {
            if (last?.vod != true) return
            cuts.onSeek()
            player?.seekTo(pos)
        }

        // From the small window the viewer is in another app: the launcher would cover it.
        override fun onStop() = if (isInPictureInPictureMode) finish() else leave()
    }

    private fun renderMedia() {
        val p = player
        val movie = last?.vod == true && p != null && p.duration != C.TIME_UNSET
        media.show(MediaNow(
            title = nowName(),
            show = Lists.now[contentId]?.title ?: "",
            state = when {
                last?.phase == "failed" -> PlaybackState.STATE_ERROR
                p == null -> PlaybackState.STATE_BUFFERING
                paused() -> PlaybackState.STATE_PAUSED
                buffering -> PlaybackState.STATE_BUFFERING
                else -> PlaybackState.STATE_PLAYING
            },
            canZap = (Lists.panelList(contentId)?.channels?.size ?: 0) > 1, // as neighbours
            durationMs = if (movie) p.duration else 0,
        ), p?.currentPosition ?: 0)
    }

    private var seekToast: Toast? = null

    // Back replays what the core kept; forward drops buffer toward live.
    private fun jump(deltaMs: Long) {
        val p = player ?: return
        if (session == null) return
        if (last?.vod == true) {
            // A movie is a file: ExoPlayer seeks in it with HTTP ranges.
            val end = if (p.duration == C.TIME_UNSET) Long.MAX_VALUE else p.duration // unknown before it loads
            val to = (p.currentPosition + deltaMs).coerceIn(0L, end)
            cuts.onSeek()
            p.seekTo(to)
            if (!touch) { // the remote has no bar to look at: say where it landed
                seekToast?.cancel()
                seekToast = Toast.makeText(this, "${clock(to)} / ${clock(p.duration)}", Toast.LENGTH_SHORT).also { it.show() }
            }
            return
        }
        p.stop() // close the stream first, so the old connection reads nothing more
        cuts.onSeek()
        val behind = reopen(p, deltaMs)
        seekToast?.cancel()
        seekToast = Toast.makeText(this,
            if (behind <= LIVE_MS) getString(R.string.live) else getString(R.string.behind_live, behind / 1000),
            Toast.LENGTH_SHORT).also { it.show() }
    }

    private fun audioOptions(p: Player) = p.currentTracks.groups.filter { it.type == C.TRACK_TYPE_AUDIO }
        .flatMap { g -> (0 until g.length).filter(g::isTrackSupported).map { g to it } }

    // The remote's MENU: the picture format, or a list where there is a choice of audio too.
    private fun openMenu() {
        if ((player?.let { audioOptions(it).size } ?: 0) < 2) return nextPicture()
        AlertDialog.Builder(this)
            .setItems(arrayOf(getString(R.string.picture), getString(R.string.audio_track))) { _, i ->
                if (i == 0) nextPicture() else chooseAudio()
            }
            .show()
    }

    private fun nextPicture() {
        picture = picture.next()
        renderControls()
        seekToast?.cancel()
        seekToast = Toast.makeText(this, when (picture) {
            Picture.FIT -> R.string.picture_fit
            Picture.FILL -> R.string.picture_fill
            Picture.STRETCH -> R.string.picture_stretch
        }, Toast.LENGTH_SHORT).also { it.show() }
    }

    private fun chooseAudio() {
        val p = player ?: return
        val options = audioOptions(p)
        if (options.size < 2) {
            Toast.makeText(this, R.string.single_audio, Toast.LENGTH_SHORT).show()
            return
        }
        val labels = options.mapIndexed { i, (g, t) ->
            val f = g.getTrackFormat(t)
            val name = f.label ?: f.language?.let { Locale.forLanguageTag(it).displayLanguage }?.takeIf { it.isNotBlank() }
                ?: getString(R.string.track_n, i + 1)
            when (f.channelCount) {
                6 -> "$name · 5.1"
                8 -> "$name · 7.1"
                else -> name
            }
        }.toTypedArray()
        val current = options.indexOfFirst { (g, t) -> g.isTrackSelected(t) }
        AlertDialog.Builder(this)
            .setTitle(R.string.audio_track)
            .setSingleChoiceItems(labels, current) { d, i ->
                val (g, t) = options[i]
                p.trackSelectionParameters = p.trackSelectionParameters.buildUpon()
                    .setOverrideForType(TrackSelectionOverride(g.mediaTrackGroup, t))
                    .build()
                d.dismiss()
            }
            .show()
    }

    private fun startPlayer(url: String) {
        // min == max keeps ExoPlayer reading continuously, so the Go pipe never fills.
        val load = DefaultLoadControl.Builder()
            .setBufferDurationsMs(10_000, 10_000, 5_000, 5_000)
            .build()
        // Video: hardware first, software if it fails to start (an emulator's did), or
        // the other way round when the viewer chose it in the settings. Read on every
        // prepare, so a change in the panel applies on the next re-prepare.
        val decoders = MediaCodecSelector { mime, secure, tunneling ->
            val all = MediaCodecSelector.DEFAULT.getDecoderInfos(mime, secure, tunneling)
            if (MimeTypes.isVideo(mime)) decoderOrder(all, softwareVideo, { it.name in failedDecoders }) { it.softwareOnly } else all
        }
        // FFmpeg only for what the device can't decode (MP2, and AC3/DTS on some).
        val renderers = DefaultRenderersFactory(this)
            .setExtensionRendererMode(DefaultRenderersFactory.EXTENSION_RENDERER_MODE_ON)
            .setMediaCodecSelector(decoders)
            .setEnableDecoderFallback(true)
        // Calls and other apps' sound take the audio; unplugged headphones pause it.
        val p = ExoPlayer.Builder(this, renderers).setLoadControl(load)
            .setAudioAttributes(AudioAttributes.Builder().setUsage(C.USAGE_MEDIA)
                .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE).build(), true)
            .setHandleAudioBecomingNoisy(true)
            .build()
        p.addAnalyticsListener(object : AnalyticsListener {
            override fun onVideoDecoderInitialized(t: AnalyticsListener.EventTime, name: String, initializedMs: Long, durationMs: Long) {
                videoDecoder = name
                Log.i(TAG, "video decoder $name")
            }
        })
        // The server is the core on this same device: silence means the broadcast is
        // late, not a broken link. The default 8 s read timeout made ExoPlayer reopen
        // the stream and throw away its buffer during a 20 s source stall (measured).
        val http = DefaultHttpDataSource.Factory().setReadTimeoutMs(5 * 60_000)
        val source = ProgressiveMediaSource.Factory(http)
            .createMediaSource(MediaItem.fromUri(url))
        p.addListener(listener)
        if (BuildConfig.DEBUG) p.addAnalyticsListener(EventLogger())
        p.setMediaSource(source)
        p.playWhenReady = true
        p.prepare()
        view.player = p
        player = p
        ping.reset()
        updatePip()
    }

    private var lastUnstick = 0L

    private val ping = Ping { SystemClock.uptimeMillis() }

    private fun unansweredMs(): Long {
        val p = player ?: return 0
        return ping.unansweredMs { answered -> p.createMessage { _, _ -> answered() }.send() }
    }

    private fun unstick(st: Status) {
        val p = player ?: return
        val now = System.currentTimeMillis()
        if (!shouldReopen(st.phase, st.queuedMs, cuts.openForMs(), now - lastUnstick)) return
        lastUnstick = now
        Log.w(TAG, "player stuck for ${cuts.openForMs()} ms with ${st.queuedMs} ms queued; reopening")
        p.stop()
        reopen(p)
    }

    // Every re-prepare goes through here: the core first moves to what is on screen
    // (plus deltaMs), so the player neither skips nor replays. Returns how far
    // behind the newest data playback resumes.
    private fun reopen(p: ExoPlayer, deltaMs: Long = 0): Long {
        val behind = session?.jump(deltaMs, shown.shownMs()) ?: 0
        shown.reset()
        p.prepare()
        return behind
    }

    private fun setUpControls() {
        fun button(id: Int, action: () -> Unit) = findViewById<View>(id).setOnClickListener {
            action()
            controls.touched()
            render()
        }
        view.setOnClickListener {
            if (panel.isOpen) panel.close() else if (controls.visible(paused())) controls.hide() else controls.touched()
            render()
        }
        // A swipe up or down changes to the next or previous channel of the list, as on the iPhone.
        val swipes = GestureDetector(this, object : GestureDetector.SimpleOnGestureListener() {
            override fun onFling(e1: MotionEvent?, e2: MotionEvent, vx: Float, vy: Float): Boolean {
                val dy = e2.y - (e1?.y ?: return false)
                val dx = e2.x - e1.x
                if (panel.isOpen || last?.vod == true || kotlin.math.abs(dy) < 40 * resources.displayMetrics.density ||
                    kotlin.math.abs(dy) < kotlin.math.abs(dx) * 1.5f) return false
                zap(if (dy < 0) 1 else -1)
                return true
            }
        })
        @Suppress("ClickableViewAccessibility") // the click stays the view's own; swipes only add to it
        view.setOnTouchListener { _, e -> swipes.onTouchEvent(e) }
        findViewById<View>(R.id.channelsButton).setOnClickListener { openPanel() }
        button(R.id.back5) { jump(-SEEK_STEP_MS) }
        button(R.id.forward5) { jump(SEEK_STEP_MS) }
        button(R.id.playPause) { player?.let { it.playWhenReady = !it.playWhenReady } }
        button(R.id.stop) { leave() }
        button(R.id.infoButton) { toggleInfo() }
        findViewById<View>(R.id.settingsButton).let { gear -> button(R.id.settingsButton) { settings.open(returnTo = gear) } }
        if (touch) {
            findViewById<View>(R.id.settingsButton).visibility = View.GONE
            findViewById<View>(R.id.infoButton).visibility = View.GONE
            findViewById<View>(R.id.moreButton).visibility = View.VISIBLE
            button(R.id.moreButton) { more() }
            // The info line closes where it is, not only from the menu.
            infoView.setCompoundDrawablesRelativeWithIntrinsicBounds(0, 0, R.drawable.ic_close, 0)
            infoView.setOnClickListener { toggleInfo() }
        }
        button(R.id.fullscreen) { setFullscreen(!fullscreen) }
        if (touch) { // phones send; a TV is where channels go
            findViewById<View>(R.id.sendButton).visibility = View.VISIBLE
            button(R.id.sendButton) { if (contentId.isNotEmpty()) sendSheet.open(contentId) { last.let { dlnaBlock(it?.phase, it?.vod == true) } } }
        }
        if (pipAllowed()) {
            findViewById<View>(R.id.pipButton).visibility = View.VISIBLE
            button(R.id.pipButton) { enterPip() }
        }
        // A TV is always full screen. Volume stays: many boxes' remotes have no volume
        // keys for the box itself (a viewer missed it); on a device whose volume Android
        // fixes (some send it over HDMI), the bar could not move anything.
        if (!touch) findViewById<View>(R.id.fullscreen).visibility = View.GONE
        if (audio.isVolumeFixed) findViewById<View>(R.id.volumeRow).visibility = View.GONE
        button(R.id.audioButton) { chooseAudio() }
        button(R.id.pictureButton) { nextPicture() }
        button(R.id.volumeButton) { audio.adjustStreamVolume(AudioManager.STREAM_MUSIC, AudioManager.ADJUST_TOGGLE_MUTE, 0) }
        findViewById<SeekBar>(R.id.volumeBar).apply {
            max = audio.getStreamMaxVolume(AudioManager.STREAM_MUSIC)
            setOnSeekBarChangeListener(object : SeekBar.OnSeekBarChangeListener {
                override fun onProgressChanged(bar: SeekBar, value: Int, fromUser: Boolean) {
                    if (!fromUser) return
                    audio.setStreamVolume(AudioManager.STREAM_MUSIC, value, 0)
                    controls.touched()
                }
                override fun onStartTrackingTouch(bar: SeekBar) = controls.touched()
                override fun onStopTrackingTouch(bar: SeekBar) {
                    controls.touched()
                    renderControls()
                }
            })
        }
        findViewById<DefaultTimeBar>(R.id.timeBar).addListener(object : TimeBar.OnScrubListener {
            override fun onScrubStart(timeBar: TimeBar, position: Long) = controls.touched()
            override fun onScrubMove(timeBar: TimeBar, position: Long) = controls.touched()
            override fun onScrubStop(timeBar: TimeBar, position: Long, canceled: Boolean) {
                if (!canceled) player?.let {
                    cuts.onSeek()
                    it.seekTo(position)
                }
                controls.touched()
                renderControls()
            }
        })
        layBottom()
        if (touch) controls.touched() // a phone shows them at first; a TV waits for OK
        renderControls()
    }

    // The channel's name over the volume, or beside it on a phone in landscape.
    private fun layBottom() {
        val beside = touch && resources.configuration.orientation == Configuration.ORIENTATION_LANDSCAPE
        findViewById<LinearLayout>(R.id.nowAndVolume).orientation = if (beside) LinearLayout.HORIZONTAL else LinearLayout.VERTICAL
        findViewById<View>(R.id.nowRow).apply {
            layoutParams = (layoutParams as LinearLayout.LayoutParams).apply {
                width = if (beside) 0 else LinearLayout.LayoutParams.MATCH_PARENT
                weight = if (beside) 1f else 0f
            }
        }
    }

    override fun onConfigurationChanged(config: Configuration) {
        super.onConfigurationChanged(config)
        layBottom()
        renderControls() // the picture format is for sideways only
    }

    // What is used less, as on the iPhone.
    private fun more() {
        val anchor = findViewById<View>(R.id.moreButton)
        PopupMenu(this, anchor).apply {
            menu.add(R.string.info_button).setOnMenuItemClickListener { toggleInfo(); true }
            menu.add(R.string.settings).setOnMenuItemClickListener { settings.open(returnTo = anchor); render(); true }
        }.show()
    }

    private fun toggleInfo() {
        infoView.visibility = if (infoView.visibility == View.VISIBLE) View.GONE else View.VISIBLE
    }

    private fun paused() = player?.playWhenReady == false

    private var cutout = Insets.NONE // the camera's side of the window, unless a system bar covers it

    // A phone's window reaches both ends of the screen. Everything in it stays clear of the
    // camera, except a picture that fills the screen (showPicture).
    private fun useCutout() {
        if (Build.VERSION.SDK_INT < 28 || !touch) return
        window.attributes = window.attributes.apply {
            layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
        }
        val content = findViewById<ViewGroup>(android.R.id.content)
        content.clipToPadding = false
        content.clipChildren = false
        content.setBackgroundColor(Color.BLACK) // beside the camera
        ViewCompat.setOnApplyWindowInsetsListener(window.decorView) { v, i ->
            val c = i.getInsets(WindowInsetsCompat.Type.displayCutout())
            val bars = i.getInsets(WindowInsetsCompat.Type.systemBars())
            cutout = Insets.of(if (bars.left == 0) c.left else 0, if (bars.top == 0) c.top else 0,
                if (bars.right == 0) c.right else 0, if (bars.bottom == 0) c.bottom else 0)
            content.setPadding(cutout.left, cutout.top, cutout.right, cutout.bottom)
            renderControls()
            ViewCompat.onApplyWindowInsets(v, i.inset(cutout)) // Android 11 would pad for the camera again
        }
    }

    private fun showPicture(p: Picture) {
        view.resizeMode = when (p) {
            Picture.FIT -> AspectRatioFrameLayout.RESIZE_MODE_FIT
            Picture.FILL -> AspectRatioFrameLayout.RESIZE_MODE_ZOOM
            Picture.STRETCH -> AspectRatioFrameLayout.RESIZE_MODE_FILL // Media3's "fill" deforms
        }
        val over = if (p == Picture.FIT) Insets.NONE else cutout
        val lp = view.layoutParams as FrameLayout.LayoutParams
        if (lp.leftMargin == -over.left && lp.topMargin == -over.top && lp.rightMargin == -over.right && lp.bottomMargin == -over.bottom) return
        lp.setMargins(-over.left, -over.top, -over.right, -over.bottom)
        view.layoutParams = lp
    }

    private fun renderControls() {
        val portrait = touch && resources.configuration.orientation == Configuration.ORIENTATION_PORTRAIT
        showPicture(shownPicture(picture, isInPictureInPictureMode, portrait))
        findViewById<View>(R.id.pictureButton).visibility = if (portrait) View.GONE else View.VISIBLE
        // A picture in picture window is too small to touch anything in.
        val on = (controls.visible(paused()) || settings.isOpen) && !isInPictureInPictureMode
        controlsView.visibility = if (on) View.VISIBLE else View.GONE
        main.removeCallbacks(hideCheck)
        if (!on) return // drawn each second: what does not show is filled in when it does
        // While a message is up (finding, loading, failed) there is nothing to seek: the message wins.
        findViewById<View>(R.id.centre).visibility = if (statusView.visibility == View.VISIBLE) View.GONE else View.VISIBLE
        findViewById<ImageButton>(R.id.playPause).apply {
            setImageResource(if (paused()) R.drawable.ic_play else R.drawable.ic_pause)
            contentDescription = getString(if (paused()) R.string.play else R.string.pause)
        }
        // Read back every time: the side buttons change it too.
        val volume = audio.getStreamVolume(AudioManager.STREAM_MUSIC)
        val muted = audio.isStreamMute(AudioManager.STREAM_MUSIC) || volume == 0
        findViewById<SeekBar>(R.id.volumeBar).progress = if (muted) 0 else volume
        findViewById<ImageButton>(R.id.volumeButton).apply {
            setImageResource(if (muted) R.drawable.ic_volume_off else R.drawable.ic_volume)
            contentDescription = getString(if (muted) R.string.unmute else R.string.mute)
        }
        findViewById<ImageButton>(R.id.fullscreen).setImageResource(
            if (fullscreen) R.drawable.ic_fullscreen_exit else R.drawable.ic_fullscreen)
        val p = player
        // Live channels and movies alike: shown once there is a choice to make.
        findViewById<View>(R.id.audioButton).visibility =
            if (p != null && audioOptions(p).size > 1) View.VISIBLE else View.GONE
        val movie = last?.vod == true && p != null && p.duration != C.TIME_UNSET
        findViewById<View>(R.id.progress).visibility = if (movie) View.VISIBLE else View.GONE
        if (movie && p != null) {
            findViewById<DefaultTimeBar>(R.id.timeBar).apply {
                setDuration(p.duration)
                setPosition(p.currentPosition)
                setBufferedPosition(p.bufferedPosition)
            }
            findViewById<TextView>(R.id.position).text = clock(p.currentPosition)
            findViewById<TextView>(R.id.duration).text = clock(p.duration)
        }
        // Hide on time even when nothing else redraws the screen.
        main.postDelayed(hideCheck, HIDE_AFTER_MS + 100)
    }

    private val hideCheck = Runnable { renderControls() }

    // Landscape whatever the rotation lock says, without the system bars; back to following the phone after.
    private fun setFullscreen(on: Boolean) {
        fullscreen = on
        requestedOrientation = if (on) ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE else ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
        WindowCompat.getInsetsController(window, window.decorView).apply {
            systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            if (on) hide(WindowInsetsCompat.Type.systemBars()) else show(WindowInsetsCompat.Type.systemBars())
        }
    }

    private fun render() {
        renderControls()
        renderMedia()
        val st = last ?: return
        val bufferingMs = if (buffering) System.currentTimeMillis() - bufferingSince else 0L
        val via = if (st.outbound == "warp") " · " + getString(R.string.via_warp) else ""
        val overlay = overlayFor(st.phase, paused(), buffering, everReady, bufferingMs, unansweredMs())
        // Paused with the controls up, Play is right there: the message would hide it.
        when (if (overlay == Overlay.PAUSED && controlsShown()) Overlay.NONE else overlay) {
            Overlay.FAILED -> showFailure(getString(when (st.err) {
                "not_found" -> R.string.err_not_found
                "no_peers" -> R.string.err_no_peers
                "no_space" -> R.string.err_no_space
                "vpn" -> R.string.err_vpn
                else -> R.string.err_network
            }))
            Overlay.HUNG -> showFailure(getString(R.string.err_hung))
            Overlay.RESOLVING -> show(getString(R.string.resolving))
            Overlay.SEARCHING -> show(getString(R.string.searching, st.peers) + via)
            Overlay.PAUSED -> show(getString(R.string.paused))
            Overlay.LOADING -> show(getString(R.string.loading))
            Overlay.STALLED -> show(getString(R.string.stalled))
            Overlay.RECONNECTING -> show(getString(R.string.reconnecting, st.peers) + via)
            Overlay.NONE -> statusView.visibility = View.GONE
        }
        val bufferedMs = st.queuedMs + (player?.totalBufferedDuration ?: 0L)
        infoView.text = getString(R.string.info, st.peers, cuts.count, bufferedMs / 1000, BuildConfig.VERSION_NAME) +
            " · ↑ %.1f Mbps".format(st.upBps * 8 / 1e6) + via +
            if (videoDecoder.isEmpty()) "" else "\n$videoDecoder"
        settings.refresh() // the "in use now" line follows the route
        renderControls() // after the message, which decides whether the centre buttons show
    }

    private fun show(text: String) {
        if (isInPictureInPictureMode) return // the picture is the whole window
        statusView.text = text
        statusView.visibility = View.VISIBLE
    }

    private fun showFailure(text: String) = show(text + "\n\n" + getString(R.string.press_back))

    private fun logCut(cut: Cut) {
        if (!BuildConfig.DEBUG) return // read with adb run-as, which only a debug build allows
        val st = last
        val line = """{"start":${cut.startMs},"ms":${cut.durationMs},"reason":"${cut.reason}",""" +
            """"peers":${st?.peers ?: 0},"phase":"${st?.phase ?: ""}"}"""
        File(filesDir, "cuts.jsonl").appendText(line + "\n")
    }
}

private val MEDIA_KEYS = setOf(KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, KeyEvent.KEYCODE_MEDIA_PAUSE, KeyEvent.KEYCODE_MEDIA_PLAY)

private val NAV_KEYS = setOf(KeyEvent.KEYCODE_DPAD_UP, KeyEvent.KEYCODE_DPAD_DOWN, KeyEvent.KEYCODE_DPAD_LEFT,
    KeyEvent.KEYCODE_DPAD_RIGHT, KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER)

/** Set by the launcher on the player it opens: then the launcher is right under it. */
const val EXTRA_FROM_LAUNCHER = "from_launcher"

// Stop lands on the launcher, also when a browser or a list app opened the player
// (then the player sits in their task, or alone in its own, and finishing it would
// return there). Updates are offered there. NEW_TASK and CLEAR_TOP reach Swarm's own
// task and the launcher already in it; NO_USER_ACTION: this is not the viewer
// leaving for another app, so no picture in picture.
fun Activity.toLauncher() {
    if (isTaskRoot || !intent.getBooleanExtra(EXTRA_FROM_LAUNCHER, false)) {
        startActivity(Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or
            Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_NO_USER_ACTION))
    }
    finish()
}

// The player on screen, so a new link replaces it.
private var current: WeakReference<PlayerActivity>? = null

// Stop sent from a phone: as the Stop button.
fun leaveCurrentPlayer() = current?.get()?.leave()

// clock formats a movie position as 1:02:03 or 2:03.
private fun clock(ms: Long): String {
    val t = maxOf(0L, ms) / 1000
    return if (t >= 3600) "%d:%02d:%02d".format(t / 3600, t / 60 % 60, t % 60) else "%d:%02d".format(t / 60, t % 60)
}
