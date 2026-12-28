import AVKit
import MediaPlayer
import Mobile
import MobileVLCKit
import SwiftUI

private let seekStepMs: Int64 = 5_000
private let liveMs: Int64 = 13_000 // the core never jumps nearer than ~12 s to the edge
private let maxMisses = 10 // times VLC may give up on a stream it has never played

struct PlayerScreen: View {
    let id: String
    @EnvironmentObject private var app: AppModel
    @StateObject private var model = PlayerModel()
    @ObservedObject private var tv = TVScreen.shared // a TV mirrored over AirPlay
    @AppStorage("picture") private var picture = Picture.fit
    @State private var current = "" // the channel playing: the panel and a swipe change it
    @State private var panel = false
    @State private var controls = true
    @State private var info = false
    @State private var landscape = false
    @State private var settings = false
    @State private var audio = false
    @State private var sending = false
    @State private var sentTo: TV?
    @State private var scrub: Double? // the movie bar while a finger moves it
    @State private var hideTask: Task<Void, Never>?
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()
            if let tv = sentTo {
                PlayingOn(tv: tv) { dismiss() }
            } else {
                if tv.connected {
                    // The picture is on the TV; this phone is its remote. The card
                    // sits above the middle, where the play button does not cover it.
                    OnTVCard().frame(maxHeight: .infinity, alignment: .center).offset(y: -130)
                } else {
                    // A UIKit view takes the touches before SwiftUI sees them: taps go to the screen.
                    VideoView(sink: model.sink, picture: model.pip ? .fit : picture).ignoresSafeArea().allowsHitTesting(false)
                }
                if let message {
                    Text(message).font(.outfit(.body)).multilineTextAlignment(.center)
                        .padding(.horizontal, 18).padding(.vertical, 12)
                        .background(Color.panel.opacity(0.9), in: RoundedRectangle(cornerRadius: 8))
                        .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.line, lineWidth: 1))
                        .foregroundStyle(Color.text)
                        .padding(24)
                }
                if controls { GeometryReader { g in controlsLayer(wide: g.size.width > g.size.height) }.transition(.opacity) }
                if panel {
                    ChannelPanel(list: app.panelList(for: current), current: current) { zap(to: $0) } close: {
                        withAnimation(.easeInOut(duration: 0.2)) { panel = false }
                    }
                    .transition(.move(edge: .trailing))
                }
            }
        }
        .contentShape(Rectangle())
        .onTapGesture { if panel { withAnimation { panel = false } } else { show(!controls) } }
        // A swipe up or down changes to the next or previous channel of the list.
        .gesture(DragGesture(minimumDistance: 40).onEnded { g in
            guard !panel, sentTo == nil, abs(g.translation.height) > abs(g.translation.width) * 1.5 else { return }
            zap(g.translation.height < 0 ? 1 : -1)
        })
        // VoiceOver's actions for what a swipe does.
        .accessibilityAction(named: t("next_channel")) { zap(1) }
        .accessibilityAction(named: t("prev_channel")) { zap(-1) }
        .statusBarHidden(!controls)
        .persistentSystemOverlays(controls ? .automatic : .hidden)
        .sheet(isPresented: $settings) {
            // Same channel, new route: the session restarts, as Stop and play again would.
            SettingsView(inUse: model.warp) {
                MobileSetVpn($0, dataDir)
                model.restart()
            }
        }
        .sheet(isPresented: $sending) {
            SendSheet(id: current) { to in
                // The TV took the channel: this phone's player stops and says where it went.
                sending = false
                model.stop()
                model.onTV(false)
                model.giveBackAudio()
                UIApplication.shared.isIdleTimerDisabled = false // nothing to watch here: the phone may lock
                sentTo = to
            }
        }
        .confirmationDialog(t("audio_track"), isPresented: $audio, titleVisibility: .visible) {
            ForEach(model.audioTracks) { track in
                Button(track.name) { model.chooseAudio(track.id) }
            }
        }
        .onAppear {
            UIApplication.shared.isIdleTimerDisabled = true
            current = id
            model.onTV(tv.connected)
            model.start(id, title: titleOf(id))
            show(true)
        }
        .onChange(of: tv.connected) { on in
            guard sentTo == nil else { return }
            model.onTV(on)
            show(true)
            // The TV went while the app was away: nothing shows the picture now.
            if !on && UIApplication.shared.applicationState == .background && !model.pip { dismiss() }
        }
        // The panel's list stays fresh while it plays: its guide and signal.
        // With the panel closed only the channel playing shows its programme.
        .task(id: "\(panel) \(current)") {
            let a = app
            await a.watch(only: panel ? nil : current) { a.panelList(for: current) }
        }
        .onDisappear {
            UIApplication.shared.isIdleTimerDisabled = false
            model.stop()
            model.onTV(false)
            model.close()
            if landscape { rotate(false) }
        }
        // Leaving the app ends the stream, unless the picture goes on in its
        // Picture in Picture window: nothing else downloads or uploads in the
        // background. A TV mirrored over AirPlay shows the phone's home screen
        // once the app leaves, so it does not count. iOS opens the window as
        // the app leaves; the check waits for it. A channel sent to a TV plays
        // there, not here: its screen (and its Stop) stays.
        .onChange(of: scenePhase) { phase in
            guard phase == .background, sentTo == nil else { return }
            // The window may take a moment to open on a busy phone: while iOS can
            // still open it, wait longer before ending the stream.
            func check(_ tries: Int) {
                DispatchQueue.main.asyncAfter(deadline: .now() + 1) {
                    guard UIApplication.shared.applicationState == .background, !model.pip, sentTo == nil else { return }
                    if tries > 0 && model.pipPossible { return check(tries - 1) }
                    dismiss()
                }
            }
            check(3)
        }
        .onReceive(app.links) { open($0) }
        .onChange(of: model.ended) { if $0 { dismiss() } } // the movie ended, or its window was closed
    }

    /// A channel's name as its list has it, else its id's ends.
    private func titleOf(_ cid: String) -> String {
        app.panelList(for: cid)?.channels.first { $0.id == cid }?.title ?? shortId(cid)
    }

    private var title: String { titleOf(current.isEmpty ? id : current) }

    /// The channels the arrows and swipes go through: the panel's list, as it shows them.
    private var neighbours: [ListChannel] {
        guard let l = app.panelList(for: current), l.channels.count > 1 else { return [] }
        return app.groups(l).flatMap(\.items)
    }

    // The channel's name, and what it shows now when the guide knows.
    private var nowPlaying: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(title).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.ink).lineLimit(1)
            if let n = app.now[current] {
                Text(n.t + (n.n.map { " · " + t("guide_next", $0, hhmm(n.ns ?? 0)) } ?? ""))
                    .font(.outfit(.caption)).foregroundStyle(Color.muted).lineLimit(1)
            }
        }
    }

    /// Plays the channel step places from this one in the list, wrapping round.
    private func zap(_ step: Int) {
        guard sentTo == nil else { return } // the TV plays it: nothing here to change
        let all = neighbours
        guard !all.isEmpty else { return }
        let i = all.firstIndex { $0.id == current } ?? (step > 0 ? -1 : 0)
        zap(to: all[((i + step) % all.count + all.count) % all.count].id)
    }

    /// A link opened while this screen is up: its channel plays here, even after
    /// one sent to a TV, which plays on.
    private func open(_ id: String) {
        settings = false
        sending = false
        audio = false
        model.leavePip()
        if sentTo != nil {
            sentTo = nil
            current = "" // the link may be for the very channel sent
            model.onTV(tv.connected)
        }
        zap(to: id)
    }

    private func zap(to next: String) {
        guard next != current else { return }
        current = next
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        model.change(to: next, title: titleOf(next))
        show(true)
    }

    // Paused with the controls up, Play is right there: the message would hide it.
    private var message: String? {
        if model.paused && model.overlay == nil { return controls ? nil : t("paused") }
        return model.overlay
    }

    private func controlsLayer(wide: Bool) -> some View {
        ZStack {
            Color.bg.opacity(0.45).ignoresSafeArea().allowsHitTesting(false)
            // While a message is up (finding, loading, failed) there is nothing to seek: the message wins.
            if message == nil {
                HStack(spacing: 56) {
                    button("gobackward.5", t("back5")) { model.jump(-seekStepMs) }
                    button(model.paused ? "play.fill" : "pause.fill", t(model.paused ? "play" : "pause"), size: 44) { model.togglePause() }
                    button("goforward.5", t("forward5")) { model.jump(seekStepMs) }
                }
            }
            VStack(spacing: 8) {
                HStack(spacing: 0) {
                    button("xmark", t("stop")) { dismiss() }
                    if let toast = model.toast {
                        Spacer()
                        Text(toast).font(.outfit(.callout, .semibold)).foregroundStyle(Color.accent)
                        Spacer()
                    } else {
                        nowPlaying.frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 8)
                    }
                    if (app.panelList(for: current)?.channels.count ?? 0) > 1 { // as neighbours
                        button("list.bullet", t("channels")) { withAnimation(.easeInOut(duration: 0.2)) { panel = true } }
                    }
                    // Live channels and movies alike: shown once there is a choice to make.
                    if model.audioTracks.count > 1 { button("waveform", t("audio_track")) { audio = true } }
                    if wide || tv.connected { // upright the picture is always whole; a TV is always wide
                        button("rectangle.arrowtriangle.2.outward", t("picture")) {
                            picture = picture.next
                            model.say(t("picture_" + picture.rawValue))
                        }
                        .accessibilityValue(t("picture_" + picture.rawValue))
                    }
                    button("airplayvideo", t("send_to_tv")) { sending = true }
                    // What is used less waits in a menu: the bar fits a narrow phone.
                    Menu {
                        Button { info.toggle() } label: { Label(t("info_button"), systemImage: info ? "info.circle.fill" : "info.circle") }
                        Button { settings = true } label: { Label(t("settings"), systemImage: "gearshape") }
                    } label: {
                        Image(systemName: "ellipsis.circle").font(.system(size: 24)).frame(width: 48, height: 56)
                    }
                    .foregroundStyle(Color.ink)
                    .accessibilityLabel(t("settings"))
                    button(landscape ? "arrow.down.right.and.arrow.up.left" : "arrow.up.left.and.arrow.down.right",
                           t("fullscreen")) { rotate(!landscape) }
                }
                Spacer()
                if info {
                    InfoLine(stats: model.stats, cuts: model.cuts, warp: model.warp, pip: model.pipPossible)
                }
                if model.vod && model.durationMs > 0 { movieBar }
            }
            .padding()
        }
    }

    // A movie is a file: the player seeks in it by itself.
    private var movieBar: some View {
        HStack(spacing: 12) {
            Text(clock(Int64(scrub ?? Double(model.positionMs))))
            Slider(value: Binding(get: { scrub ?? Double(model.positionMs) }, set: { scrub = $0 }),
                   in: 0...Double(model.durationMs)) { editing in
                show(true)
                guard !editing, let to = scrub else { return }
                model.seek(Int64(to))
                scrub = nil
            }
            .tint(.accent)
            Text(clock(model.durationMs))
        }
        .font(.outfit(.footnote).monospacedDigit()).foregroundStyle(Color.ink)
    }

    private func button(_ symbol: String, _ label: String, size: CGFloat = 24, action: @escaping () -> Void) -> some View {
        Button {
            action()
            show(true) // any touch keeps the controls up a while longer
        } label: {
            Image(systemName: symbol).font(.system(size: size)).frame(width: 48, height: 56)
        }
        .foregroundStyle(Color.ink)
        .accessibilityLabel(label)
    }

    // Landscape whatever the phone's rotation lock says; back to following the phone after.
    private func rotate(_ on: Bool) {
        landscape = on
        AppDelegate.orientations = on ? .landscape : .allButUpsideDown
        // The phone's scene: with a TV mirrored there is the TV's too.
        guard let scene = UIApplication.shared.connectedScenes
            .compactMap({ $0 as? UIWindowScene })
            .first(where: { $0.session.role == .windowApplication }) else { return }
        scene.keyWindow?.rootViewController?.setNeedsUpdateOfSupportedInterfaceOrientations()
        scene.requestGeometryUpdate(.iOS(interfaceOrientations: on ? .landscapeRight : .portrait))
    }

    private func show(_ visible: Bool) {
        withAnimation(.easeInOut(duration: 0.2)) { controls = visible }
        hideTask?.cancel()
        guard visible else { return }
        hideTask = Task {
            try? await Task.sleep(nanoseconds: 4_000_000_000)
            guard !Task.isCancelled, !model.paused, !tv.connected else { return } // on the TV the phone is the remote
            withAnimation(.easeInOut(duration: 0.2)) { controls = false }
        }
    }
}

/// clock formats a movie position as 1:02:03 or 2:03.
private func clock(_ ms: Int64) -> String {
    let s = max(0, ms) / 1000
    return s >= 3600 ? String(format: "%lld:%02lld:%02lld", s / 3600, s / 60 % 60, s % 60)
        : String(format: "%lld:%02lld", s / 60, s % 60)
}

struct VideoView: UIViewRepresentable {
    let sink: FrameSink
    let picture: Picture

    func makeUIView(context: Context) -> SampleView { SampleView(sink.layer) }

    func updateUIView(_ uiView: SampleView, context: Context) { uiView.picture = picture }
}

struct AudioTrack: Identifiable, Equatable {
    let id: Int32
    let name: String
}

/// What changes every second, apart from the player's model: only the info
/// line redraws with it, not the whole screen over the picture.
final class PlayerStats: ObservableObject {
    @Published var peers: Int64 = 0
    @Published var bufferedMs: Int64 = 0
    @Published var upBps: Int64 = 0
}

private struct InfoLine: View {
    @ObservedObject var stats: PlayerStats
    let cuts: Int64
    let warp: Bool
    let pip: Bool

    var body: some View {
        Text(t("info", stats.peers, cuts, stats.bufferedMs / 1000, appVersion)
            + String(format: " · ↑ %.1f Mbps", Double(stats.upBps) * 8 / 1e6)
            + (warp ? " · " + t("via_warp") : "")
            + (pip ? " · PiP ✓" : " · PiP ✗"))
            .font(.outfit(.footnote).monospacedDigit()).foregroundStyle(Color.muted)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

final class PlayerModel: NSObject, ObservableObject, VLCMediaPlayerDelegate {
    let sink = FrameSink()
    let vlc: VLCMediaPlayer
    private var pipController: AVPictureInPictureController?
    @Published var pip = false // the picture plays in its floating window
    @Published var pipPossible = false // iOS would open the window now (shown in the info line)
    private var pipWatch: NSKeyValueObservation?
    @Published var overlay: String? = t("resolving")
    let stats = PlayerStats()
    @Published var cuts: Int64 = 0 // times the picture stopped after it had started
    @Published var warp = false // this session's swarm goes through WARP
    @Published var vod = false // a movie: it has a length and an end
    @Published var positionMs: Int64 = 0
    @Published var durationMs: Int64 = 0
    @Published var ended = false
    @Published var paused = false
    @Published var toast: String?
    @Published var audioTracks: [AudioTrack] = []

    private var id = ""
    private var title = "Swarm"
    private var session: MobileSession?
    private var timer: Timer?
    private var opened = false
    private var openedAt = 0 // bumps on every open, so a stale reopen does nothing
    private var shownMs: Int64 = 0 // playback time since the player last opened the stream
    private var lastTime: Int64 = -1 // the player's clock at the last poll
    private var everReady = false // the picture has moved at least once
    private var stalledAt: Date? // since when the picture stands still, unpaused
    private var misses = 0 // times VLC gave up on this channel before it ever played
    private var cutCounted = false
    private var seeking = false // the viewer jumped: the stall that follows is theirs, not a cut
    private var audioChoice: Int32? // kept across reopens, which reset the player's own
    private var toastTask: Task<Void, Never>?
    private var restoring = false // the viewer is going back to the app from the window
    // The stream playing, for VLC's video thread to read its aspect from:
    // that thread must not touch the player, which the main thread changes.
    private let mediaLock = NSLock()
    private var mediaNow: VLCMedia?
    /// Sessions stop here, side by side: a stop waits for its swarm to close, and
    /// one waiting its turn would go on downloading beside the new channel.
    private static let stops = DispatchQueue(label: "swarm.session-stop", qos: .userInitiated, attributes: .concurrent)

    override init() {
        // The player draws into the sink, whose layer can leave the app in
        // Picture in Picture. VLCMediaPlayer takes over the libvlc player.
        let library = VLCLibrary.shared()
        if let player = libvlc_media_player_new(OpaquePointer(library.instance)) {
            sink.attach(player)
            vlc = VLCMediaPlayer(libVLCInstance: UnsafeMutableRawPointer(player), andLibrary: library)
        } else {
            vlc = VLCMediaPlayer()
        }
        super.init()
        // A call or Siri takes the sound away; when it gives it back, the
        // player picks up again (and the window can open again).
        NotificationCenter.default.addObserver(self, selector: #selector(audioInterrupted(_:)),
                                               name: AVAudioSession.interruptionNotification, object: nil)
        sink.aspect = { [weak self] in
            guard let self else { return nil }
            mediaLock.lock()
            let media = mediaNow
            mediaLock.unlock()
            return media.flatMap(Self.sampleAspect)
        }
        guard AVPictureInPictureController.isPictureInPictureSupported() else { return }
        let c = AVPictureInPictureController(contentSource: .init(sampleBufferDisplayLayer: sink.layer, playbackDelegate: self))
        c.canStartPictureInPictureAutomaticallyFromInline = true
        c.delegate = self
        pipController = c
        pipWatch = c.observe(\.isPictureInPicturePossible, options: [.initial, .new]) { [weak self] c, _ in
            let possible = c.isPictureInPicturePossible
            DispatchQueue.main.async { self?.pipPossible = possible }
        }
    }

    /// The screen closed: this player's window must never open again. A new
    /// screen makes its own; an old one left able to start would compete with it.
    func close() {
        giveBackAudio()
        pipWatch = nil
        guard let c = pipController else { return }
        c.canStartPictureInPictureAutomaticallyFromInline = false
        if c.isPictureInPictureActive { c.stopPictureInPicture() }
        c.delegate = nil
        pipController = nil
    }

    /// The picture goes back from its window into the app, which a link just opened.
    func leavePip() {
        guard pip else { return }
        restoring = true // not closed by the viewer: the stream goes on
        pipController?.stopPictureInPicture()
    }

    /// iOS opens the window only for an app playing sound: the session is
    /// turned on again whenever the player starts, as VLC turns it off when it stops.
    private func activateAudio() {
        try? AVAudioSession.sharedInstance().setActive(true)
    }

    /// VLC hands the sound back when it stops, but only if it ever played: after
    /// a channel that never did, the music it interrupted is told here to go on.
    /// On the main thread, so it never lands after the next player's activateAudio.
    func giveBackAudio() {
        guard !everReady else { return }
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    /// Sends the pictures to the TV too, or stops. On the TV, leaving the app
    /// must not pull the picture into Picture in Picture.
    func onTV(_ on: Bool) {
        sink.external = on ? TVScreen.shared.layer : nil
        if !on { TVScreen.shared.clear() }
        TVScreen.shared.playing = on
        pipController?.canStartPictureInPictureAutomaticallyFromInline = !on
    }

    @objc private func audioInterrupted(_ n: Notification) {
        guard let raw = n.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
              AVAudioSession.InterruptionType(rawValue: raw) == .ended else { return }
        DispatchQueue.main.async { [self] in
            guard session != nil, opened, !paused else { return }
            activateAudio()
            // A live channel resumes at what was on screen; a movie where it was.
            if vod { vlc.play() } else { reopen() }
        }
    }

    func start(_ id: String, title: String? = nil) {
        if session != nil { // one session at a time, whatever calls this twice
            stop()
            reset() // else the new one counts as already open, and never is
            positionMs = 0
        }
        self.id = id
        if let title { self.title = title }
        let o = MobileOptions()
        o.contentID = id
        o.cacheDir = cacheDir
        o.dataDir = dataDir
        o.vpn = vpnMode
        var err: NSError?
        session = MobileStart(o, &err)
        guard session != nil, err == nil else { return fail(t("err_network")) }
        vlc.delegate = self
        activateAudio()
        pipController?.invalidatePlaybackState()
        // .common: it keeps ticking while a finger is on the screen (the movie bar, a list).
        let tick = Timer(timeInterval: 1, repeats: true) { [weak self] _ in self?.poll() }
        RunLoop.main.add(tick, forMode: .common)
        timer = tick
        remote(on: true)
    }

    // The player goes first: one that stopped reading must not keep the core's server busy.
    func stop() {
        remote(on: false)
        timer?.invalidate()
        timer = nil
        vlc.delegate = nil
        vlc.stop()
        sink.hold()
        setMedia(nil)
        // Closing the swarm takes a moment: not on the main thread, which draws.
        if let s = session { Self.stops.async { s.stop() } }
        session = nil
        openedAt += 1
    }

    /// The channel cannot play: everything stops, the screen says why and the
    /// phone may lock. With the app away nobody can read it, and its window
    /// would stay open in black: the player ends, as leaving would have ended it.
    private func fail(_ text: String) {
        stop()
        opened = false // nothing to pause, jump in or reopen
        giveBackAudio()
        overlay = text
        UIApplication.shared.isIdleTimerDisabled = false
        // The window may be about to open on this: it opens only for a playing picture.
        pipController?.invalidatePlaybackState()
        if UIApplication.shared.applicationState == .background { ended = true }
        if pip { pipController?.stopPictureInPicture() }
    }

    private func setMedia(_ m: VLCMedia?) {
        mediaLock.lock()
        mediaNow = m
        mediaLock.unlock()
    }

    // What the last session showed and how it cut say nothing of the next one.
    // A movie goes on where it was: positionMs stays.
    func restart() {
        stop()
        reset()
        start(id)
    }

    /// Plays another channel: a new session, as leaving and opening it would.
    func change(to id: String, title: String) {
        stop()
        reset()
        audioChoice = nil
        audioTracks = []
        vod = false
        positionMs = 0
        durationMs = 0
        stats.peers = 0
        stats.bufferedMs = 0
        ended = false
        start(id, title: title)
    }

    private func reset() {
        opened = false
        everReady = false
        stalledAt = nil
        lastTime = -1
        shownMs = 0
        misses = 0
        cuts = 0
        paused = false
        overlay = t("resolving")
    }

    // Pausing keeps downloading into the core's queue, so resuming leaves a bigger buffer.
    func togglePause() {
        guard opened else { return }
        if paused { vlc.play() } else { vlc.pause() }
        paused.toggle()
        nowPlaying()
        pipController?.invalidatePlaybackState()
    }

    // Back replays what the core kept; forward drops buffer toward live.
    func jump(_ deltaMs: Int64) {
        guard opened else { return }
        if vod { return seek(positionMs + deltaMs) }
        seeking = true
        let behind = reopen(deltaMs)
        paused = false
        pipController?.invalidatePlaybackState()
        say(behind <= liveMs ? t("live") : t("behind_live", behind / 1000))
    }

    func seek(_ toMs: Int64) {
        // A movie whose length VLC does not know yet is not clamped to 0.
        positionMs = durationMs > 0 ? max(0, min(durationMs, toMs)) : max(0, toMs)
        seeking = true
        vlc.time = VLCTime(int: Int32(positionMs))
    }

    func chooseAudio(_ id: Int32) {
        audioChoice = id
        vlc.currentAudioTrackIndex = id
    }

    /// Every assignment to a published property redraws the screen, the same value too.
    private func set<T: Equatable>(_ key: ReferenceWritableKeyPath<PlayerModel, T>, _ value: T) {
        if self[keyPath: key] != value { self[keyPath: key] = value }
    }

    private func poll() {
        guard let s = session, let st = s.status() else { return }
        stats.peers = st.peers
        stats.bufferedMs = st.queuedMs
        stats.upBps = st.upBps
        set(\.warp, st.outbound == "warp")
        set(\.vod, st.vod)
        if st.phase == "failed" {
            let text = switch st.err {
            case "not_found": t("err_not_found")
            case "no_peers": t("err_no_peers")
            case "no_space": t("err_no_space")
            case "vpn": t("err_vpn")
            default: t("err_network")
            }
            return fail(text)
        }
        // VLC turns Auto-Lock back on whenever it pauses or stops: a paused
        // channel would lock the phone, and the locked app would end it.
        UIApplication.shared.isIdleTimerDisabled = true
        if st.phase == "playing" && !opened {
            opened = true
            open(s.url(), startMs: positionMs) // only a movie restarted on another route has one
            nowPlaying()
        }
        let time = Int64(vlc.time.intValue)
        if vlc.isPlaying { shownMs = time }
        if vod {
            // Until it moves the clock says 0, or the last stream's time: the
            // place to resume at must outlast that.
            if everReady && time > 0 { set(\.positionMs, time) }
            set(\.durationMs, Int64(vlc.media?.length.intValue ?? 0))
        }
        // The picture stands still when the player's clock does: VLC reports
        // "playing" all through a stall.
        if !opened || paused || time != lastTime {
            if opened && time > lastTime && lastTime >= 0 { // a reopen sets the clock back first
                everReady = true
                seeking = false
            }
            stalledAt = nil
            cutCounted = false
        } else if stalledAt == nil {
            stalledAt = Date()
        }
        lastTime = time
        let stalledMs = stalledAt.map { Int64(Date().timeIntervalSince($0) * 1000) } ?? 0
        if st.phase == "playing" && cannotPlay(st, stalledMs) { return fail(t("err_unplayable")) }
        // Not for sub-second hiccups: the message would alarm more than the blip.
        if stalledMs > 2_000 && everReady && !seeking && !cutCounted {
            cutCounted = true
            cuts += 1
        }
        audio()
        set(\.overlay, message(st, stalledMs))
    }

    /// The data arrives and VLC makes nothing of it, only while nothing has
    /// played: after that it is a cut, and the channel is always tried again.
    /// A slow channel is never this: VLC waits for its data without an error,
    /// neither leaving it in the core nor getting through this much of it.
    private func cannotPlay(_ st: MobileStatus, _ stalledMs: Int64) -> Bool {
        if everReady { return false }
        if misses >= maxMisses { return true }
        return stalledMs > 60_000 && (st.queuedMs > 20_000 || (vlc.media?.numberOfReadBytesOnInput ?? 0) > 64 << 20)
    }

    private func message(_ st: MobileStatus, _ stalledMs: Int64) -> String? {
        let via = warp ? " · " + t("via_warp") : ""
        switch st.phase {
        case "resolving": return t("resolving")
        case "searching": return t("searching", st.peers) + via
        default: break
        }
        if paused { return nil }
        // Before loading: a channel that had already stopped when it was opened never gets ready.
        if st.phase == "stalled" && (!everReady || stalledMs > 0) { return t("stalled") }
        if !everReady { return t("loading") }
        // Only while the picture is actually stopped.
        if stalledMs > 2_000 || (stalledMs > 0 && st.phase == "reconnecting") { return t("reconnecting", st.peers) + via }
        return nil
    }

    // The tracks the player found, without its "Disable" entry.
    private func audio() {
        let ids = vlc.audioTrackIndexes as? [NSNumber] ?? []
        let names = vlc.audioTrackNames as? [String] ?? []
        let tracks = zip(ids, names).filter { $0.0.int32Value >= 0 }.map { AudioTrack(id: $0.0.int32Value, name: $0.1) }
        if tracks != audioTracks { audioTracks = tracks }
        if let choice = audioChoice, vlc.currentAudioTrackIndex != choice, tracks.contains(where: { $0.id == choice }) {
            vlc.currentAudioTrackIndex = choice
        }
    }

    private func open(_ url: String, startMs: Int64 = 0) {
        guard let u = URL(string: url) else { return }
        openedAt += 1
        let media = VLCMedia(url: u)
        // The server is the core on this same device: silence means the broadcast
        // is late, not a broken link, so give it a generous buffer.
        media.addOptions(["network-caching": 10_000])
        if startMs > 0 { media.addOptions(["start-time": startMs / 1000]) }
        setMedia(media)
        vlc.media = media
        vlc.play()
    }

    // Every reopen goes through here: the core first moves to what is on screen
    // (plus deltaMs), so the player neither skips nor replays. Returns how far
    // behind the newest data playback resumes.
    @discardableResult
    private func reopen(_ deltaMs: Int64 = 0) -> Int64 {
        guard let s = session else { return 0 }
        if vlc.isPlaying { shownMs = Int64(vlc.time.intValue) }
        vlc.stop() // close the stream first, so the old connection reads nothing more
        let behind = s.jump(deltaMs, shownMs: shownMs)
        shownMs = 0
        open(s.url())
        return behind
    }

    // Never leave the viewer on an error: resume the local stream at what was on
    // screen. A channel that never played is given up on after a while (poll).
    func mediaPlayerStateChanged(_ aNotification: Notification) {
        // A late event of the channel before (VLC stops it on a queue of its
        // own) says nothing of this one, which has not opened yet.
        guard opened else { return }
        // The new channel plays: what arrives now is its pictures, and the
        // window learns it plays (it opens only for a playing picture).
        if vlc.state == .playing {
            sink.release()
            activateAudio()
            if !paused { pipController?.invalidatePlaybackState() }
        }
        guard vlc.state == .error || vlc.state == .ended else { return }
        if vod && vlc.state == .ended && everReady { // one that never played did not end
            ended = true
            return
        }
        let gen = openedAt
        DispatchQueue.main.asyncAfter(deadline: .now() + 1) { [weak self] in
            guard let self, self.openedAt == gen, !self.paused, let s = self.session else { return }
            if !self.everReady { self.misses += 1 } // here, once per try: one failure can bring two events
            // A movie is a file, with no live edge to move in the core.
            if self.vod { self.open(s.url(), startMs: self.positionMs) } else { self.reopen() }
        }
    }

    // The video track's sample aspect ratio, as the stream states it.
    private static func sampleAspect(_ media: VLCMedia) -> (Int, Int)? {
        let tracks = media.tracksInformation as? [[String: Any]] ?? []
        guard let v = tracks.first(where: { $0[VLCMediaTracksInformationType] as? String == VLCMediaTracksInformationTypeVideo }),
              let num = (v[VLCMediaTracksInformationSourceAspectRatio] as? NSNumber)?.intValue,
              let den = (v[VLCMediaTracksInformationSourceAspectRatioDenominator] as? NSNumber)?.intValue else { return nil }
        return (num, den)
    }

    func say(_ text: String) {
        toast = text
        toastTask?.cancel()
        toastTask = Task { @MainActor in
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            if !Task.isCancelled { toast = nil }
        }
    }

    // Headphones, Control Center and Bluetooth remotes: play/pause and ±5 s.
    private func remote(on: Bool) {
        let c = MPRemoteCommandCenter.shared()
        let cmds = [c.playCommand, c.pauseCommand, c.togglePlayPauseCommand, c.skipForwardCommand, c.skipBackwardCommand]
        cmds.forEach { $0.removeTarget(nil) }
        guard on else {
            MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
            return
        }
        c.skipForwardCommand.preferredIntervals = [NSNumber(value: seekStepMs / 1000)]
        c.skipBackwardCommand.preferredIntervals = [NSNumber(value: seekStepMs / 1000)]
        c.playCommand.addTarget { [weak self] _ in
            if self?.paused == true { self?.togglePause() }
            return .success
        }
        c.pauseCommand.addTarget { [weak self] _ in
            if self?.paused == false { self?.togglePause() }
            return .success
        }
        c.togglePlayPauseCommand.addTarget { [weak self] _ in self?.togglePause(); return .success }
        c.skipForwardCommand.addTarget { [weak self] _ in self?.jump(seekStepMs); return .success }
        c.skipBackwardCommand.addTarget { [weak self] _ in self?.jump(-seekStepMs); return .success }
    }

    private func nowPlaying() {
        MPNowPlayingInfoCenter.default().nowPlayingInfo = [
            MPMediaItemPropertyTitle: title,
            MPNowPlayingInfoPropertyIsLiveStream: !vod,
            MPNowPlayingInfoPropertyPlaybackRate: paused ? 0.0 : 1.0,
        ]
    }
}

/// The channels of the list playing, over the right of the picture: tap one to
/// change to it, as the desktop player's panel.
struct ChannelPanel: View {
    let list: ChannelList?
    let current: String
    let play: (String) -> Void
    let close: () -> Void
    @EnvironmentObject private var app: AppModel

    var body: some View {
        GeometryReader { geo in
            HStack(spacing: 0) {
                Spacer(minLength: 0)
                VStack(spacing: 0) {
                    HStack {
                        Text(list?.name ?? t("channels")).font(.outfit(.headline, .semibold)).foregroundStyle(Color.ink).lineLimit(1)
                        Spacer()
                        Button(action: close) { Image(systemName: "xmark").frame(width: 44, height: 44) }
                            .foregroundStyle(Color.muted)
                            .accessibilityLabel(t("close"))
                    }
                    .padding(.leading, 16)
                    if let list {
                        ScrollViewReader { proxy in
                            List {
                                ForEach(app.groups(list)) { g in
                                    Section {
                                        ForEach(g.items) { c in
                                            ChannelRow(channel: c, now: app.now[c.id], live: app.live[c.id], fav: false)
                                                .contentShape(Rectangle())
                                                .onTapGesture { play(c.id) }
                                                .onAppear { app.appeared(c.id) }
                                                .onDisappear { app.disappeared(c.id) }
                                                .listRowBackground(c.id == current ? Color.accent.opacity(0.18) : Color.clear)
                                                .listRowSeparatorTint(Color.line)
                                                .id(c.id)
                                        }
                                    } header: {
                                        if !g.key.isEmpty {
                                            Text(g.name).font(.outfit(.footnote, .semibold)).foregroundStyle(Color.muted).textCase(nil)
                                        }
                                    }
                                }
                            }
                            .listStyle(.plain)
                            .scrollContentBackground(.hidden)
                            .onAppear { proxy.scrollTo(current, anchor: .center) }
                        }
                    } else {
                        Text(t("panel_no_list")).font(.outfit(.body)).foregroundStyle(Color.muted).padding(24)
                        Spacer()
                    }
                }
                .frame(width: min(380, geo.size.width * 0.9))
                .background(Color.panel.opacity(0.97).ignoresSafeArea())
                .overlay(alignment: .leading) { Rectangle().fill(Color.line).frame(width: 1).ignoresSafeArea() }
            }
        }
    }
}

// MARK: Picture in Picture

// The floating window's play and pause, and its ±interval buttons, are the player's own.
extension PlayerModel: AVPictureInPictureSampleBufferPlaybackDelegate {
    func pictureInPictureController(_ c: AVPictureInPictureController, setPlaying playing: Bool) {
        DispatchQueue.main.async { if playing == self.paused { self.togglePause() } }
    }

    // Live: the window shows no timeline. A movie's position is the player's,
    // not the layer's, so it is left out there too.
    func pictureInPictureControllerTimeRangeForPlayback(_ c: AVPictureInPictureController) -> CMTimeRange {
        CMTimeRange(start: .negativeInfinity, duration: .positiveInfinity)
    }

    func pictureInPictureControllerIsPlaybackPaused(_ c: AVPictureInPictureController) -> Bool {
        paused || session == nil // nothing plays after a failure
    }

    func pictureInPictureController(_ c: AVPictureInPictureController, didTransitionToRenderSize size: CMVideoDimensions) {}

    func pictureInPictureController(_ c: AVPictureInPictureController, skipByInterval interval: CMTime,
                                    completion: @escaping () -> Void) {
        DispatchQueue.main.async {
            self.jump(Int64(interval.seconds * 1000))
            completion()
        }
    }
}

extension PlayerModel: AVPictureInPictureControllerDelegate {
    func pictureInPictureControllerWillStartPictureInPicture(_ c: AVPictureInPictureController) {
        pip = true
    }

    // No window while the app is away: nothing shows the picture, so the stream ends.
    func pictureInPictureController(_ c: AVPictureInPictureController, failedToStartPictureInPictureWithError error: Error) {
        pip = false
        if UIApplication.shared.applicationState == .background { ended = true }
    }

    // The player screen never left: going back to the app finds it as it was.
    func pictureInPictureController(_ c: AVPictureInPictureController,
                                    restoreUserInterfaceForPictureInPictureStopWithCompletionHandler done: @escaping (Bool) -> Void) {
        restoring = true
        done(true)
    }

    // Closed from the window while the app is away: the stream ends, as leaving would have ended it.
    func pictureInPictureControllerDidStopPictureInPicture(_ c: AVPictureInPictureController) {
        pip = false
        if !restoring && UIApplication.shared.applicationState != .active { ended = true }
        restoring = false
    }
}
