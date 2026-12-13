// Command swarm is the Swarm desktop player: the shared core joins the
// swarm on this machine and a bundled mpv shows the stream.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"canalpeer.com/core/changelog"
	"canalpeer.com/core/lists"
	"canalpeer.com/core/mobile"
)

// version is the repo's VERSION, shared by every app; set at build with
// -ldflags "-X main.version=…" (scripts/package-desktop.sh).
var version = "0.0.0"

// build counts the packaged builds (desktop/BUILD_NUMBER), set with
// -X main.build by scripts/package-desktop.sh; empty for go run and tests.
var build = ""

// displayVersion is the version as the viewer sees it: "1.0.0 (5)".
func displayVersion() string {
	if build == "" {
		return version
	}
	return version + " (" + build + ")"
}

func main() {
	if selfTest(os.Args, version) { // the version before this one checking it runs
		return
	}
	runMain(func() { os.Exit(app()) })
}

func app() int {
	useLanguage(systemLanguage())
	// Windows starts a new process per clicked link: hand it to the open window.
	instance := instancePath()
	handed, primary, err := joinInstance(instance, linkArg())
	if err == nil && !primary {
		return 0 // the link, if any, went to the open window
	}
	data := dataDir()
	bin, err := mpvBinary(data)
	if err != nil {
		alert(txtCannotPrepare + "\n\n" + err.Error())
		return 1
	}
	if err := preflight(bin); err != nil {
		alert(err.Error())
		return 1
	}
	// nil: every option of mpvArgs is there (the bundled mpv). Linux plays
	// with the distribution's, of any age.
	var mpvOptions map[string]bool
	if runtime.GOOS == "linux" {
		info := probeMpv(bin)
		if info.versionOK && mpvOlder(info.version, minMpv) {
			alert(fmt.Sprintf(txtOldMpv.String(), mpvVersionString(minMpv), mpvVersionString(info.version)))
			return 1
		}
		mpvOptions = info.options
	}
	if exe, err := os.Executable(); err == nil {
		ensureRegistered(exe, data)
	}
	if logf := openLog(data); logf != nil {
		log.SetOutput(logf)
	}

	conf, script := filepath.Join(data, "input.conf"), filepath.Join(data, "controls.lua")
	for path, b := range map[string][]byte{conf: inputConf, script: controlsLua} {
		if err := os.WriteFile(path, b, 0o600); err != nil { // a full disk, say
			log.Print(err)
			alert(txtCannotPrepare + "\n\n" + err.Error())
			return 1
		}
	}
	// The route first: the update check and Sync already go through WARP when it is on.
	lists.Version = version
	settings := loadSettings(data)
	mobile.SetVpn(settings.Vpn, data)
	mobile.SetUpload(uploadKBps(settings.Upload))
	mobile.SetStats(settings.statsOn())
	// The engine for other apps lives as long as the app.
	engine := &engineSwitch{dir: data, stop: mobile.StopEngine, start: func() error {
		return mobile.StartEngine(&mobile.Options{CacheDir: data, DataDir: data})
	}}
	engine.resume()
	defer engine.stop()
	if version != "0.0.0" { // a development build is not an install
		mobile.ReportOpen(map[string]string{"darwin": "mac", "windows": "windows", "linux": "linux"}[runtime.GOOS], version, settings.Vpn, data)
	}
	mobile.Sync(data)
	up := &appUpdate{}

	// Silent self-update: download and stage now, swap in when the app ends.
	target, canUpdate := selfUpdateTarget(runtime.GOOS)
	if canUpdate {
		cleanupAfterUpdate(target, runtime.GOOS)
	}
	if runtime.GOOS == "windows" {
		if exe, err := os.Executable(); err == nil {
			removeLegacyMpv(filepath.Dir(exe)) // 1.0.x kept mpv next to the exe; this one carries it
		}
	}
	var notes []string // what changed, on the launcher after updating itself
	if b, err := os.ReadFile(filepath.Join(data, "updated-to")); err == nil {
		os.Remove(filepath.Join(data, "updated-to"))
		up.set(offer{text: fmt.Sprintf(txtUpdatedTo, strings.TrimSpace(string(b)))})
		notes = changelog.Notes(version, uiLang, "desktop")
	}
	updates := &updateCheck{
		version: version, data: data, canUpdate: canUpdate, up: up,
		check: checkForUpdate,
		prepare: func(v string, urls []string, sig string) (*staged, error) {
			return prepareUpdate(v, updatePlatform(runtime.GOOS, runtime.GOARCH), urls, sig, filepath.Join(data, "update", "next"), runtime.GOOS)
		},
	}
	updates.start()

	links := make(chan string, 8)
	for _, ch := range []<-chan string{urlEvents(), handed} {
		go func() {
			for u := range ch {
				links <- u
			}
		}()
	}
	first := linkArg()
	if runtime.GOOS == "darwin" {
		// A link that started the app arrives as an Apple Event just after launch:
		// wait for it, so the launcher is not shown on the way to the player.
		select {
		case first = <-links:
		case <-time.After(700 * time.Millisecond):
		}
	}
	tvs := newTVFinder() // Send to TV: browses the LAN once the player first asks
	// What's new opens by itself once per new version or build, as on the
	// iPhone; the version line opens it again.
	allNotes := changelog.Notes(version, uiLang, "desktop")
	showNotes := len(allNotes) > 0 && (notes != nil || notesDue(data, displayVersion()))
	play := func(link string, links <-chan string) ending {
		return playOnce(bin, mpvOptions, link, links, conf, script, data, displayVersion(), up, tvs)
	}
	var launch launchFunc
	if open := webViewOpener(data); open != nil {
		view := func() launcherView {
			text, url := up.banner()
			v := launcherView{Version: version, Build: build, Lang: uiLang, Banner: text,
				AllNotes: allNotes, ShowNotes: showNotes}
			if url != "" {
				v.BannerAction = "download"
			}
			v.Recent = recentRows(mobile.History(data), time.Now())
			v.Lists = loadLists(data)
			s := loadSettings(data)
			v.Vpn, v.VpnInUse = s.Vpn, mobile.VpnInUse()
			v.Engine, v.EngineNote = s.Engine, engine.note()
			v.Upload, v.Stats = s.Upload, s.statsOn()
			return v
		}
		download := func() {
			if _, url := up.banner(); url != "" {
				openInBrowser(url)
			}
		}
		// The notice ships next to the player (Windows) or in the bundle's Resources (macOS).
		notices := filepath.Join(filepath.Dir(bin), "THIRD-PARTY-NOTICES.txt")
		if runtime.GOOS == "darwin" {
			notices = filepath.Join(filepath.Dir(bin), "..", "..", "..", "THIRD-PARTY-NOTICES.txt")
		}
		if exe, err := os.Executable(); err == nil && runtime.GOOS == "linux" { // mpv is the system's; the notice is in the tarball
			notices = filepath.Join(filepath.Dir(exe), "THIRD-PARTY-NOTICES.txt")
		}
		forget := func(id string) { mobile.Forget(data, id) }
		setVpn := func(mode string) {
			saveVpn(data, mode)
			mobile.SetVpn(mode, data)
		}
		launch = makeLaunch(open, view, download, func() { openInBrowser(notices) }, func() { openInBrowser(repoURL) }, forget, setVpn,
			func(mode string) string { return engine.set(mode == "on") },
			func(req string) string {
				if r, ok := updates.reply(req); ok {
					return r
				}
				return listsReply(data, req)
			},
			func(kv string) {
				key, value, _ := strings.Cut(kv, "=")
				if !saveSetting(data, key, value) {
					return
				}
				s := loadSettings(data)
				mobile.SetUpload(uploadKBps(s.Upload))
				mobile.SetStats(s.statsOn())
			})
	}
	runFlow(first, links, launch, play)
	// A link opened from now on waits for this instance to end, then opens a
	// new window: not one started while the update below swaps the install.
	busyInstance(instance)
	if s := up.staged(); s != nil {
		if err := applyUpdate(s, target, data, runtime.GOOS); err != nil {
			log.Print("update: ", err)
		}
	}
	releaseInstance(instance)
	return 0
}

// playOnce runs one mpv window for link until it ends, and says how it ended.
func playOnce(bin string, mpvOptions map[string]bool, link string, links <-chan string, conf, script, data, version string, up *appUpdate, tvs *tvFinder) ending {
	ipc := ipcPath(bin)
	defer os.Remove(ipc) // mpv killed leaves its socket behind
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // mpv must not outlive its viewing
	m, cmd, child, err := startMpv(ctx, bin, compatArgs(mpvArgs(ipc, conf, script), mpvOptions), ipc)
	if err != nil {
		log.Print("mpv: ", err)
		alert(txtCannotStart + "\n\n" + err.Error())
		return endQuit
	}
	defer child() // after the Wait below: mpv has ended
	release := killOnExit(func() { cmd.Process.Kill() })
	defer release()
	var p *player
	p = newPlayer(m, func(id string) (session, error) {
		return mobile.Start(&mobile.Options{ContentID: id, CacheDir: data, DataDir: data, Vpn: p.vpn})
	}, filepath.Join(data, "cuts.jsonl"))
	p.version = version
	p.tv = tvs
	p.vpn, p.settingsDir = loadSettings(data).Vpn, data
	p.setVpn = func(mode string) { mobile.SetVpn(mode, data) }
	up.attach(p)
	defer up.attach(nil)
	if link != "" {
		p.play(link)
	}
	done := make(chan struct{})
	go func() {
		p.run(ctx)
		close(done)
	}()
	// ponytail: a link arriving in the instant mpv exits is lost; clicking it again plays it.
	for running := true; running; {
		select {
		case l := <-links:
			p.play(l)
		case <-done:
			running = false
		}
	}
	m.close()
	// A connection that broke with mpv still alive would wait forever.
	waited := make(chan struct{})
	go func() { cmd.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(3 * time.Second):
		cmd.Process.Kill()
		<-waited
	}
	switch code := exitCode(cmd); code {
	case mpvBackCode:
		return endBack
	case 0:
		return endQuit
	default:
		// mpv crashed, or was killed above: the launcher, not the app gone.
		log.Printf("mpv ended with %d", code)
		return endBack
	}
}

func exitCode(cmd *exec.Cmd) int {
	if cmd.ProcessState == nil {
		return -1
	}
	return cmd.ProcessState.ExitCode()
}

// notesDue says whether this version's notes are new to the viewer: the
// version shown last differs. A fresh install has nothing new to read.
func notesDue(dir, shown string) bool {
	p := filepath.Join(dir, "notes-seen")
	b, err := os.ReadFile(p)
	os.WriteFile(p, []byte(shown), 0o600)
	return err == nil && strings.TrimSpace(string(b)) != shown
}

func dataDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	// The user's alone: it holds what they watched, their lists and the log.
	// Earlier versions made it 0755.
	dir := filepath.Join(base, "Swarm")
	os.MkdirAll(dir, 0o700)
	if runtime.GOOS != "windows" {
		os.Chmod(dir, 0o700)
	}
	return dir
}

// ipcPath is where mpv takes its commands: somewhere only this user reaches
// (mpvIPCPath), as whoever reaches it controls the player.
func ipcPath(bin string) string {
	if runtime.GOOS != "windows" && filepath.Base(bin) == flatpakWrapper { // Flatpak gives mpv a /tmp of its own
		return filepath.Join(filepath.Dir(bin), fmt.Sprintf("mpv-%d.sock", os.Getpid()))
	}
	return mpvIPCPath()
}

// mpvBinary is the mpv shipped inside the app (CANALPEER_MPV overrides it for
// development): inside the bundle on macOS, carried in the exe on Windows,
// the distribution's own on Linux, or Flathub's where there is none (a Steam
// Deck's system is read-only: Discover is how mpv gets there).
func mpvBinary(data string) (string, error) {
	if p := os.Getenv("CANALPEER_MPV"); p != "" {
		return p, nil
	}
	if runtime.GOOS == "windows" {
		return embeddedMpv()
	}
	if runtime.GOOS == "linux" {
		if p, err := exec.LookPath("mpv"); err == nil {
			return p, nil
		}
		if p, ok := flatpakMpv(data); ok {
			return p, nil
		}
		return "", errors.New("Swarm plays video with mpv, which is not installed.\n\nInstall it from your distribution, for example:\n\nsudo apt install mpv\n\nor install mpv from Flathub (Discover on a Steam Deck).")
	}
	exe, _ := os.Executable()
	return filepath.Join(filepath.Dir(exe), "..", "Resources", "Swarm.app", "Contents", "MacOS", "mpv"), nil
}

// linkArg is the acestream:// link Windows passes as an argument, if any;
// anything else on the command line is not ours to interpret.
func linkArg() string {
	for _, a := range os.Args[1:] {
		if strings.HasPrefix(strings.ToLower(a), "acestream:") {
			return a
		}
	}
	return ""
}

const flatpakWrapper = "mpv-flatpak"

// flatpakMpv writes into data a script that runs Flathub's mpv as a plain mpv
// would run, and returns its path; false without that mpv. The sandbox is given
// data: the scripts mpv loads and its control socket are there.
func flatpakMpv(data string) (string, bool) {
	if exec.Command("flatpak", "info", "io.mpv.Mpv").Run() != nil {
		return "", false
	}
	path := filepath.Join(data, flatpakWrapper)
	quoted := "'" + strings.ReplaceAll(data, "'", `'\''`) + "'"
	script := "#!/bin/sh\nexec flatpak run --filesystem=" + quoted + " io.mpv.Mpv \"$@\"\n"
	if os.WriteFile(path, []byte(script), 0o700) != nil {
		return "", false
	}
	return path, true
}
