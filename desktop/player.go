package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"canalpeer.com/core/mobile"
)

// The same copy as the Android app's strings.xml: change both together.
// Spanish replaces them at start (useLanguage).
var (
	txtIdle         = "Open an acestream:// link from your browser,\nor press Ctrl+V / ⌘V to paste one."
	txtResolving    = "Finding the channel…"
	txtSearching    = "Looking for peers… (%d connected)"
	txtUnsigned     = "This channel carries no signature: its video is not checked against the source."
	txtLoading      = "Loading…"
	txtStalled      = "The broadcast has stopped. Waiting for it to come back…"
	txtReconnecting = "Reconnecting… (%d connected)"
	txtPaused       = "Paused · press Space to resume"
	txtNotFound     = "This channel does not exist or is no longer broadcasting."
	txtNoNetwork    = "No internet connection."
	txtNoPeers      = "Nobody is broadcasting this channel right now."
	txtNoSpace      = "Not enough free disk space to play this movie."
	txtBadLink      = "This link is not valid."
	txtPressBack    = "Press Esc to go back, or open another link."
	txtInfo         = "%d connected · %d cuts · %d s buffered · v%s"
	txtLive         = "Live"
	txtBehind       = "−%d s"
	txtVpnFailed    = "WARP could not connect. Try Automatic or Off in Settings."
	txtViaWarp      = " · via WARP"
	txtUpload       = " · ↑ %.1f Mbps"
)

// Texts newer than lang.go's list (useLanguage): each carries its Spanish and
// picks it when shown, as uiLang is set once at start.
var (
	txtMiniOn   = l10n{"Floating window · press P to restore", "Ventana flotante · pulsa P para volver"}
	txtOnTV     = l10n{"Playing on %s · press T to bring it back", "Reproduciendo en %s · pulsa T para traerlo de vuelta"}
	txtTVFailed = l10n{"%s did not answer.", "%s no ha respondido."}
)

type l10n struct{ en, es string }

func (t l10n) String() string {
	if uiLang == "es" {
		return t.es
	}
	return t.en
}

const (
	seekStepMs = 5000
	liveMs     = 13_000 // the core never jumps nearer than ~12 s to the edge
	// recoverMs spaces the reloads after mpv loses the stream: a core whose
	// server is gone would otherwise answer every loadfile with another error.
	recoverMs = 1000
	// openWaitMs: a start-file lost with a full event queue must not leave the
	// player ignoring mpv for good.
	openWaitMs = 5000
	// movieTailSec: a movie that stops this near its end has ended; earlier,
	// the stream broke.
	movieTailSec = 10
	// miniGeometry is the mini player: 30% of the screen's width, in the
	// bottom right corner, clear of the taskbar or the Dock.
	miniGeometry = "30%-32-72"
	// playerGeometry is the window as it opens (mpv.go).
	playerGeometry = "60%"
	// miniAfterMs: macOS animates out of full screen, and a size set meanwhile is lost.
	miniAfterMs = 1000
	// osdFont is --osd-font-size (mpv.go); miniOsdFont, the mini player's.
	osdFont, miniOsdFont = 40, 24
)

// tvSender sends the channel playing to a TV on the network. nil hides the
// feature. TVs is asked every second, so it must answer from what discovery
// already found, without waiting on the network.
type tvSender interface {
	TVs() []string              // the names of the TVs found, in the order to show them
	Send(name, id string) error // play content id on the TV called name
	Stop(name string) error     // the TV called name stops playing
}

// stopping holds the sessions being stopped in the background, by channel:
// closing a swarm takes a moment, and the player must keep answering meanwhile.
var stopping = struct {
	sync.Mutex
	m map[string]chan struct{}
}{m: map[string]chan struct{}{}}

// stopLater stops s off the player's goroutine (the iPhone's do too).
func stopLater(id string, s session) {
	done := make(chan struct{})
	stopping.Lock()
	stopping.m[id] = done
	stopping.Unlock()
	go func() {
		s.Stop()
		stopping.Lock()
		if stopping.m[id] == done {
			delete(stopping.m, id)
		}
		stopping.Unlock()
		close(done)
	}()
}

// waitStopped returns once the last session of id has stopped, or after max:
// a movie's folder must be one session's at a time.
func waitStopped(id string, max time.Duration) {
	stopping.Lock()
	ch := stopping.m[id]
	stopping.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-time.After(max):
	}
}

// miniState is the window as it was before the mini player shrank it.
type miniState struct {
	on         bool
	pendingAt  int64 // when to shrink, once out of full screen; 0 when not waiting
	fullscreen bool
	ontop      any
	maximized  any
	scale      float64
	geometry   string
}

// offer is a newer release, announced on screen; "u" opens its download.
type offer struct{ text, url, version string }

// movieSeeks are the seconds each key moves a movie.
var movieSeeks = map[string]int{"back": -5, "forward": 5, "back60": -60, "forward60": 60}

type session interface {
	Status() *mobile.Status
	URL() string
	Jump(deltaMs, shownMs int64) int64
	Stop()
}

type mpvCtl interface {
	command(args ...any) error
	get(prop string) (any, error)
	observe(prop string) error
	events() <-chan mpvEvent
	showText(text string, ms int) error
}

// player ties the core session to mpv. Everything runs on run's goroutine;
// play may be called from anywhere.
type player struct {
	m     mpvCtl
	start func(id string) (session, error)
	// stopSession ends a session that is no longer shown; stopLater unless a test says otherwise.
	stopSession func(id string, s session)
	logPath     string
	version     string
	now         func() int64
	ticks       <-chan time.Time
	links       chan string
	update      func() // the "u" key; nil when there is nothing newer
	offers      chan offer
	offer       *offer // shown once, when playback first starts
	// done carries back to run what was waited for elsewhere (a TV's answer,
	// the clipboard), to apply there: the player's state is run's alone.
	done  chan func()
	ended chan struct{} // closed when run returns: nothing is applied any more
	// async runs slow work off run's goroutine; go f(), unless a test says otherwise.
	async func(f func())
	// clipboard reads it where mpv cannot (systemClipboard on Linux); nil elsewhere.
	clipboard  func() string
	mpvVersion string // mpv's own, once asked (loadfileIndex)

	s              session
	st             *mobile.Status
	loaded         bool
	everReady      bool
	buffering      bool
	bufferingSince int64
	paused         bool
	id             string // the channel playing
	cuts           *cutTracker
	lastReopen     int64
	failed         string // text of a failure shown instead of the stream
	opening        bool   // a loadfile was sent and mpv has not started that file yet
	openedAt       int64  // when
	recoverAt      int64  // the earliest the stream is reloaded again after a break
	mustRecover    bool   // a break came too soon after the last reload: the tick reloads
	saver          string // what stop-screensaver was last set to

	mini miniState // the floating mini player ("p")

	tv      tvSender // nil: no TVs, the button stays hidden
	onTV    string   // the TV playing the channel, "" when this window plays it
	tvShown string   // what the controls were last told about TVs
	sending bool     // a channel is on its way to a TV: no second one meanwhile

	vpn         string            // the WARP mode chosen: "auto", "on" or "off"
	setVpn      func(mode string) // hands a new mode to the core
	settingsDir string            // where the mode is saved
	vpnShown    string            // what the controls were last told

	panel     panelData // the channel panel last sent (panel.go)
	panelOpen bool      // on screen
	panelSent string    // it, as sent
	panelAt   int64     // when it was made
	panelVer  [3]int    // the guides, logos and statuses it was made with
}

func newPlayer(m mpvCtl, start func(string) (session, error), logPath string) *player {
	p := &player{m: m, start: start, stopSession: stopLater, logPath: logPath, links: make(chan string, 8), offers: make(chan offer, 1),
		done: make(chan func(), 8), ended: make(chan struct{}), async: func(f func()) { go f() },
		now: func() int64 { return time.Now().UnixMilli() }}
	p.cuts = newCutTracker(func() int64 { return p.now() })
	if runtime.GOOS == "linux" {
		p.clipboard = systemClipboard
	}
	return p
}

// play switches to link: the old channel stops, the new one starts. It never
// blocks: with links queued, the oldest goes (the newest wins a fast zap), and
// one sent while run is ending must not hang the caller.
func (p *player) play(link string) {
	for {
		select {
		case p.links <- link:
			return
		default:
		}
		select {
		case <-p.links:
		default:
		}
	}
}

// later runs slow off run's goroutine, then apply on it with slow's result.
func later[T any](p *player, slow func() T, apply func(T)) {
	p.async(func() {
		v := slow()
		select {
		case p.done <- func() { apply(v) }:
		case <-p.ended: // the window closed meanwhile
		}
	})
}

// run returns when mpv exits or ctx ends; the session is always stopped.
func (p *player) run(ctx context.Context) {
	defer close(p.ended)
	if p.ticks == nil {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		p.ticks = t.C
	}
	// Only what changes rarely is observed: time-pos changes every frame and
	// would flood the event channel. Everything else is read with get when needed.
	p.m.observe("paused-for-cache")
	p.m.observe("eof-reached") // the stream's end: --keep-open sends no end-file
	defer func() {
		if p.s != nil {
			p.stopSession(p.id, p.s)
			p.s = nil
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-p.m.events():
			if !ok {
				return
			}
			p.handle(e)
		case l := <-p.links:
			p.switchTo(l)
		case f := <-p.done:
			f()
		case o := <-p.offers:
			p.offer = &o
			if o.url != "" {
				p.update = func() { openInBrowser(o.url) }
			}
		case <-p.ticks:
			// Events and links that arrived first are handled before the tick.
			for drained := false; !drained; {
				select {
				case e, ok := <-p.m.events():
					if !ok {
						return
					}
					p.handle(e)
				case l := <-p.links:
					p.switchTo(l)
				case f := <-p.done:
					f()
				default:
					drained = true
				}
			}
			p.tick()
		}
	}
}

// changeVpn applies the mode chosen in the controls' panel: saved, handed to
// the core, and the channel playing starts again on the new route.
func (p *player) changeVpn(mode string) {
	if mode != "auto" && mode != "on" && mode != "off" || mode == p.vpn {
		return // unchanged: nothing to restart
	}
	p.vpn = mode
	saveVpn(p.settingsDir, mode)
	p.setVpn(mode)
	if p.id != "" && p.onTV == "" { // also a channel that failed to start: the new route may reach it
		if p.s != nil {
			p.stopSession(p.id, p.s)
			p.s = nil
		}
		p.switchTo(p.id)
	}
	p.tellVpn()
}

// tellVpn sends the controls the mode and whether WARP carries this channel,
// when that changed since the last time.
func (p *player) tellVpn() {
	inUse := p.s != nil && p.st != nil && p.st.Outbound == "warp"
	msg := fmt.Sprint(p.vpn, " ", inUse)
	if msg == p.vpnShown {
		return
	}
	p.vpnShown = msg
	p.m.command("script-message", "canalpeer-vpn", p.vpn, fmt.Sprint(inUse))
}

func (p *player) switchTo(link string) {
	id, err := mobile.Normalize(link)
	if err != nil {
		p.fail(txtBadLink)
		return
	}
	if p.onTV != "" { // the TV plays: a new channel goes there too
		p.toTV(p.onTV, id)
		return
	}
	if p.s != nil && id == p.id && (p.st == nil || p.st.Phase != "failed") {
		return // the channel already playing: clicking it again must not restart it (a failed one, it retries)
	}
	p.unload()
	p.id = id
	p.m.showText(txtResolving, 1500)
	waitStopped(id, 5*time.Second) // the same channel again: its last session goes first
	s, err := p.start(id)
	if err != nil {
		p.fail(txtNoNetwork)
		return
	}
	p.s = s
	p.sendPanel(true) // the panel marks the new channel
}

// unload stops what plays here: mpv's file and the core's session.
func (p *player) unload() {
	p.m.command("stop")
	p.m.command("set", "pause", "no")
	// A track picked at runtime outlives loadfile, which keeps it across the
	// reloads of one channel; the next channel starts on its own default.
	p.m.command("set", "aid", "auto")
	if p.s != nil {
		p.stopSession(p.id, p.s)
		p.s = nil
	}
	p.st = nil // the old channel's status says nothing of the next one
	p.failed, p.loaded, p.everReady, p.buffering = "", false, false, false
	p.opening, p.mustRecover, p.recoverAt = false, false, 0
	p.cuts = newCutTracker(func() int64 { return p.now() })
}

func (p *player) fail(text string) {
	p.failed = text + "\n\n" + txtPressBack
	p.m.showText(p.failed, 1500)
}

func (p *player) tick() {
	p.sendPanel(false)
	p.tellTVs()
	if p.mini.pendingAt != 0 && p.now() >= p.mini.pendingAt {
		p.shrink()
	}
	if p.opening && p.now()-p.openedAt > openWaitMs {
		p.opening = false
	}
	if p.s == nil {
		p.tellVpn()
		p.keepAwake(false)
		if p.onTV != "" {
			p.m.showText(fmt.Sprintf(txtOnTV.String(), p.onTV), 1500)
		} else if p.failed != "" {
			p.m.showText(p.failed, 1500)
		} else {
			p.m.showText(txtIdle, 1500)
		}
		return
	}
	p.st = p.s.Status()
	p.tellVpn()
	v, _ := p.m.get("pause")
	p.paused = v == true
	p.keepAwake(!p.paused && p.st.Phase != "failed")
	if p.st.Phase == "playing" && !p.loaded {
		p.load()
	}
	if p.mustRecover && p.loaded && !p.opening && p.now() >= p.recoverAt {
		p.recover()
	}
	if p.loaded && shouldReopen(p.st.Phase, p.st.QueuedMs, p.cuts.openForMs(), p.now()-p.lastReopen) {
		p.lastReopen = p.now()
		p.reopen(0)
	}
	p.render()
}

// keepAwake keeps the screen on while a channel plays or is on its way:
// mpv's own stop-screensaver lets it sleep through a long reconnect or search,
// which mpv counts as paused. A viewer's pause lets it sleep again. "always"
// is mpv 0.33's: an older mpv refuses it and keeps its default.
func (p *player) keepAwake(on bool) {
	want := "yes"
	if on {
		want = "always"
	}
	if want != p.saver {
		p.saver = want
		p.m.command("set", "stop-screensaver", want)
	}
}

// load opens the stream in mpv; the player shows nothing until the first frame.
func (p *player) load(opts ...any) {
	p.loaded = true
	// What mpv says until it starts this file is about the one before.
	p.opening, p.openedAt = true, p.now()
	p.m.command(append([]any{"loadfile", p.s.URL()}, opts...)...)
	if !p.buffering {
		p.buffering, p.bufferingSince = true, p.now()
	}
}

// broke: mpv lost the stream (an error, or an end a live stream never has).
// The viewer is never left on a frozen last frame: it reloads now, or at the
// next tick when the last reload was just now.
func (p *player) broke() {
	if p.now() < p.recoverAt {
		p.mustRecover = true
		return
	}
	p.recover()
}

func (p *player) recover() {
	p.mustRecover = false
	if p.s == nil || p.st != nil && p.st.Phase == "failed" {
		return // the failure says so; nothing to reload
	}
	p.recoverAt = p.now() + recoverMs
	p.m.command("set", "pause", "no") // --keep-open paused on the last frame
	if p.st != nil && p.st.Vod {
		// A movie is a file: reload it where it broke, not from the start.
		pos, _ := p.m.get("time-pos")
		at, _ := pos.(float64)
		start := fmt.Sprintf("start=%.3f", at)
		if !p.loadfileIndex() {
			p.load("replace", start)
			return
		}
		p.load("replace", -1, start)
		return
	}
	p.cuts.onError()
	p.reopen(0)
}

// loadfileIndex says whether mpv's loadfile wants an index before its options
// (mpvcompat.go), asked of mpv once.
func (p *player) loadfileIndex() bool {
	if p.mpvVersion == "" {
		v, _ := p.m.get("mpv-version")
		if p.mpvVersion, _ = v.(string); p.mpvVersion == "" {
			p.mpvVersion = "unknown"
		}
	}
	return loadfileIndex(p.mpvVersion)
}

// movieOver says whether a movie that reached its end really did: one that
// stops well before its length lost its stream. Without a length, mpv's word.
func (p *player) movieOver() bool {
	d, _ := p.m.get("duration")
	t, _ := p.m.get("time-pos")
	dur, _ := d.(float64)
	pos, _ := t.(float64)
	return dur <= 0 || pos >= dur-movieTailSec
}

// reopen moves the core to what is on screen plus deltaMs and reloads, so
// the player neither skips nor replays. It returns how far behind live it lands.
func (p *player) reopen(deltaMs int64) int64 {
	pos, _ := p.m.get("time-pos")
	shown, _ := pos.(float64)
	behind := p.s.Jump(deltaMs, int64(shown*1000))
	p.load()
	return behind
}

func (p *player) render() {
	st := p.st
	bufferingMs := int64(0)
	if p.buffering {
		bufferingMs = p.now() - p.bufferingSince
	}
	var text string
	switch overlayFor(st.Phase, p.paused, p.buffering, p.everReady, bufferingMs) {
	case OverlayFailed:
		switch st.Err {
		case "not_found":
			text = txtNotFound
		case "no_peers":
			text = txtNoPeers
		case "no_space":
			text = txtNoSpace
		case "vpn":
			text = txtVpnFailed
		default:
			text = txtNoNetwork
		}
		text += "\n\n" + txtPressBack
	case OverlayResolving:
		text = txtResolving
	case OverlaySearching:
		text = fmt.Sprintf(txtSearching, st.Peers) + via(st)
	case OverlayPaused:
		text = txtPaused
	case OverlayLoading:
		text = txtLoading
	case OverlayStalled:
		text = txtStalled
	case OverlayReconnecting:
		text = fmt.Sprintf(txtReconnecting, st.Peers) + via(st)
	default:
		return
	}
	p.m.showText(text, 1500)
}

func (p *player) ready() {
	if !p.everReady && p.offer != nil {
		p.m.showText(p.offer.text, 6000)
		p.offer = nil
	} else if !p.everReady && p.st != nil && p.st.Unsigned {
		p.m.showText(txtUnsigned, 6000) // once, when the picture first shows
	}
	p.buffering, p.everReady = false, true
	if cut := p.cuts.onReady(); cut != nil {
		p.logCut(cut)
	}
}

func (p *player) handle(e mpvEvent) {
	if p.opening {
		switch e.Name {
		case "start-file":
			p.opening = false
			return
		case "property-change", "playback-restart", "end-file":
			if e.Name != "property-change" || e.Property == "paused-for-cache" || e.Property == "eof-reached" {
				return // the file before ours: its end, its last frame, its stall
			}
		}
	}
	switch e.Name {
	case "property-change":
		if e.Property == "eof-reached" && e.Data == true && p.loaded {
			if p.st != nil && p.st.Vod && p.movieOver() {
				p.m.command("quit", mpvBackCode) // the movie ended
				return
			}
			p.broke()
			return
		}
		if e.Property == "paused-for-cache" {
			if e.Data == true {
				if !p.buffering {
					p.buffering, p.bufferingSince = true, p.now()
				}
				p.cuts.onBuffering()
			} else if e.Data == false && p.buffering && p.everReady {
				p.ready()
			}
		}
	case "playback-restart": // the first frame after a load is on screen
		if p.buffering {
			p.ready()
		}
	case "end-file":
		// Our own loadfile/stop end the old file with "stop"; eof or error means
		// the stream broke.
		if p.loaded && (e.Reason == "eof" || e.Reason == "error") {
			p.broke()
		}
	case "client-message":
		if len(e.Args) == 2 && e.Args[0] == "canalpeer" {
			p.key(e.Args[1])
		}
	}
}

func (p *player) key(k string) {
	switch k {
	case "back", "forward", "back60", "forward60":
		if p.s == nil || !p.loaded {
			return
		}
		if p.st != nil && p.st.Vod {
			// A movie is a file: mpv seeks in it with HTTP ranges.
			p.m.command("seek", movieSeeks[k], "relative+exact") // keyframes alone make ±5 s land 10-15 s off
			return
		}
		if k == "back60" || k == "forward60" {
			return // live keeps its ±5 s
		}
		delta := int64(seekStepMs)
		if k == "back" {
			delta = -delta
		}
		p.cuts.onSeek()
		behind := p.reopen(delta)
		if behind <= liveMs {
			p.m.showText(txtLive, 1500)
		} else {
			p.m.showText(fmt.Sprintf(txtBehind, behind/1000), 1500)
		}
	case "pause":
		p.m.command("cycle", "pause")
	case "audio":
		p.m.command("osd-msg", "cycle", "audio") // osd-msg: mpv says which track it is
	case "fullscreen":
		if p.mini.on || p.mini.pendingAt != 0 {
			p.leaveMini()
			p.m.command("set", "fullscreen", "yes")
			return
		}
		p.m.command("cycle", "fullscreen")
	case "mini":
		if p.mini.on || p.mini.pendingAt != 0 {
			p.leaveMini()
		} else {
			p.enterMini()
		}
	case "tv":
		p.chooseTV()
	case "esc":
		// Asked, not remembered: a dropped event must not turn Esc into quit.
		if p.mini.on || p.mini.pendingAt != 0 {
			p.leaveMini()
		} else if fs, _ := p.m.get("fullscreen"); fs == true {
			p.m.command("set", "fullscreen", "no")
		} else {
			p.m.command("quit", mpvBackCode)
		}
	case "stop":
		p.m.command("quit", mpvBackCode)
	case "info":
		if p.s == nil {
			return
		}
		st := p.s.Status()
		cache, _ := p.m.get("demuxer-cache-duration")
		secs, _ := cache.(float64)
		p.m.showText(fmt.Sprintf(txtInfo, st.Peers, p.cuts.count(), (st.QueuedMs/1000)+int64(secs), p.version)+
			fmt.Sprintf(txtUpload, float64(st.UpBps)*8/1e6)+via(st), 4000)
	case "paste":
		if v, err := p.m.get("clipboard/text"); err == nil && v != nil {
			if s, ok := v.(string); ok {
				p.switchTo(s)
			}
		} else if err != nil && p.clipboard != nil { // an mpv before 0.40 (Linux): the desktop's own
			later(p, p.clipboard, func(s string) {
				if s != "" {
					p.switchTo(s)
				}
			})
		}
	case "update":
		if p.update != nil {
			p.update()
		}
	case "vpn-state": // the controls just loaded: whatever was sent before is lost
		p.vpnShown, p.tvShown = "", ""
		p.tellVpn()
		p.tellTVs()
		p.tellMini()
	case "channels-state": // the same, for the channel panel
		p.sendPanel(true)
	case "channels-open", "channels-close":
		p.panelShown(k == "channels-open")
	case "chan-next":
		p.zap(1)
	case "chan-prev":
		p.zap(-1)
	default:
		if mode, ok := strings.CutPrefix(k, "vpn "); ok {
			p.changeVpn(mode)
		} else if id, ok := strings.CutPrefix(k, "play "); ok {
			p.switchTo(id)
		} else if name, ok := strings.CutPrefix(k, "tv "); ok {
			p.toTV(name, p.id)
		}
	}
}

// via names the route when it is WARP; direct goes unsaid.
func via(st *mobile.Status) string {
	if st.Outbound == "warp" {
		return txtViaWarp
	}
	return ""
}

func (p *player) logCut(c *Cut) {
	if p.logPath == "" {
		return
	}
	line := map[string]any{"start": c.StartMs, "ms": c.DurationMs, "reason": c.Reason}
	if p.st != nil {
		line["peers"], line["phase"] = p.st.Peers, p.st.Phase
	}
	b, _ := json.Marshal(line)
	f, err := os.OpenFile(p.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(append(b, '\n'))
}

// enterMini floats the window: small, in a corner, over every other window
// (the desktop's answer to the iPhone's Picture in Picture). Out of full
// screen first; the size waits for that to finish.
func (p *player) enterMini() {
	m := &p.mini
	m.ontop, _ = p.m.get("ontop")
	fs, _ := p.m.get("fullscreen")
	m.fullscreen = fs == true
	if m.fullscreen {
		p.m.command("set", "fullscreen", "no")
		m.pendingAt = p.now() + miniAfterMs
		return
	}
	p.shrink()
}

// shrink saves the window's size and makes it the mini player.
func (p *player) shrink() {
	m := &p.mini
	m.pendingAt = 0
	m.maximized, _ = p.m.get("window-maximized")
	// current-window-scale is the size the viewer left the window at (mpv
	// 0.37); window-scale, on an older mpv, the last one asked for.
	m.scale = 0
	if v, err := p.m.get("current-window-scale"); err == nil {
		m.scale, _ = v.(float64)
	}
	if m.scale <= 0 {
		v, _ := p.m.get("window-scale")
		m.scale, _ = v.(float64)
	}
	g, _ := p.m.get("geometry")
	m.geometry, _ = g.(string)
	if m.maximized == true {
		p.m.command("set", "window-maximized", "no")
	}
	p.m.command("set", "geometry", miniGeometry)
	p.m.command("set", "ontop", "yes")
	// The messages keep their size in points: in the small window a two-line
	// one ran under the title bar.
	p.m.command("set", "osd-font-size", miniOsdFont)
	m.on = true
	p.tellMini()
	p.m.showText(txtMiniOn.String(), 2500)
}

// leaveMini puts the window back as it was: on top or not, its size, centred
// (mpv cannot say where it was), maximized or in full screen again.
func (p *player) leaveMini() {
	m := &p.mini
	if m.pendingAt != 0 { // still leaving full screen: nothing shrank yet
		m.pendingAt = 0
		if m.fullscreen {
			p.m.command("set", "fullscreen", "yes")
		}
		return
	}
	if !m.on {
		return
	}
	m.on = false
	p.m.command("set", "osd-font-size", osdFont)
	if ontop, ok := m.ontop.(bool); ok {
		p.m.command("set", "ontop", yesNo(ontop))
	}
	geometry := m.geometry
	if geometry == "" {
		geometry = playerGeometry // as mpv opened it
	}
	p.m.command("set", "geometry", geometry)
	if m.scale > 0 {
		// mpv resizes only when the option changes: if it already holds this
		// scale (left so by the last restore), a hair more makes it change.
		scale := m.scale
		if v, _ := p.m.get("window-scale"); v != nil {
			if cur, ok := v.(float64); ok && math.Abs(cur-scale) < 1e-4 {
				scale += 1e-3
			}
		}
		p.m.command("set", "window-scale", scale)
	}
	if m.maximized == true {
		p.m.command("set", "window-maximized", "yes")
	}
	if m.fullscreen {
		p.m.command("set", "fullscreen", "yes")
	}
	p.tellMini()
}

// tellMini tells the controls whether the window is the mini player: they
// draw fewer buttons then.
func (p *player) tellMini() {
	p.m.command("script-message", "canalpeer-mini", yesNo(p.mini.on))
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// tellTVs sends the controls the TVs to send to and the one playing, when
// that changed: the button shows only with a TV to send to.
func (p *player) tellTVs() {
	if p.tv == nil {
		return
	}
	names := p.tv.TVs()
	if names == nil {
		names = []string{}
	}
	b, _ := json.Marshal(map[string]any{"tvs": names, "on": p.onTV})
	if s := string(b); s != p.tvShown {
		p.tvShown = s
		p.m.command("script-message", "canalpeer-tvs", s)
	}
}

// chooseTV is the TV button and "t": back from the TV when one plays, else
// straight to the only TV, or the controls' list to choose among several.
func (p *player) chooseTV() {
	if p.tv == nil {
		return
	}
	if p.onTV != "" {
		p.backFromTV()
		return
	}
	switch names := p.tv.TVs(); len(names) {
	case 0:
	case 1:
		p.toTV(names[0], p.id)
	default:
		p.m.command("script-message", "canalpeer-tv-choose")
	}
}

// toTV plays id on the TV called name. The TV takes the channel: this window
// stops it and says where it went, as the iPhone does. A TV may take seconds
// to answer (tv.go): the player keeps running meanwhile, and another send
// before the answer is dropped.
func (p *player) toTV(name, id string) {
	if p.tv == nil || id == "" || p.sending || !slices.Contains(p.tv.TVs(), name) {
		return
	}
	p.sending = true
	tv := p.tv
	later(p, func() error { return tv.Send(name, id) }, func(err error) {
		p.sending = false
		if err != nil {
			p.m.showText(fmt.Sprintf(txtTVFailed.String(), name), 3000)
			return
		}
		if p.onTV == "" {
			p.unload()
		}
		p.id, p.onTV = id, name
		p.m.showText(fmt.Sprintf(txtOnTV.String(), name), 1500)
		p.tellTVs()
		p.sendPanel(true)
	})
}

// backFromTV stops the TV and plays the channel here again at once; the
// TV's answer only matters when it is a failure.
func (p *player) backFromTV() {
	name := p.onTV
	p.onTV = ""
	tv := p.tv
	later(p, func() error { return tv.Stop(name) }, func(err error) {
		if err != nil {
			p.m.showText(fmt.Sprintf(txtTVFailed.String(), name), 3000)
		}
	})
	p.tellTVs()
	if p.id != "" {
		p.switchTo(p.id)
	}
}
