package main

import (
	"bufio"
	"bytes"
	"context"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Windows and macOS carry their own mpv (0.41). Linux plays with the
// distribution's, which may be years older: what it lacks is found out here.

// minMpv is the oldest mpv Swarm plays with: the controls draw with
// mp.create_osd_overlay and keepAwake sets stop-screensaver=always, both
// there by 0.33. Older, the app says so instead of a player without controls.
var minMpv = [3]int{0, 33, 0}

var txtOldMpv = l10n{
	"Swarm needs mpv %s or later, and this system has %s.\n\nUpdate mpv, or install it from Flathub (Discover on a Steam Deck).",
	"Swarm necesita mpv %s o posterior, y este sistema tiene %s.\n\nActualiza mpv o instálalo desde Flathub (Discover en una Steam Deck).",
}

var mpvVersionRE = regexp.MustCompile(`^mpv v?(\d+)\.(\d+)(?:\.(\d+))?`)

// parseMpvVersion reads mpv's "mpv 0.37.0 Copyright…", "mpv v0.38.0-12-gabc"
// or the mpv-version property; ok is false for anything else (a git build
// named by date, say), which is then taken for a recent one.
func parseMpvVersion(s string) (v [3]int, ok bool) {
	m := mpvVersionRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return v, false
	}
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1]) // a missing patch is 0
	}
	return v, true
}

func mpvOlder(a, b [3]int) bool { return slices.Compare(a[:], b[:]) < 0 }

func mpvVersionString(v [3]int) string {
	return strconv.Itoa(v[0]) + "." + strconv.Itoa(v[1]) + "." + strconv.Itoa(v[2])
}

// mpvOptional are options of mpvArgs an older mpv may not have; one it does
// not know stops it from starting at all ("option not found"), so those it
// does not list are left out. Everything else is old enough for minMpv.
var mpvOptional = map[string]bool{"focus-on": true, "wayland-app-id": true, "gpu-sw": true}

// parseMpvOptions reads --list-options: one "  --name  description" per line.
func parseMpvOptions(out []byte) map[string]bool {
	known := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) > 0 && strings.HasPrefix(f[0], "--") {
			known[strings.TrimPrefix(f[0], "--")] = true
		}
	}
	return known
}

// compatArgs leaves out the optional options this mpv does not know; with no
// list (nil: the probe failed, or not Linux) it keeps them all.
func compatArgs(args []string, known map[string]bool) []string {
	if known == nil {
		return args
	}
	var out []string
	for _, a := range args {
		name, _, _ := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if mpvOptional[name] && !known[name] {
			continue
		}
		out = append(out, a)
	}
	return out
}

// mpvInfo is what probeMpv learnt of the system's mpv.
type mpvInfo struct {
	version   [3]int
	versionOK bool
	options   map[string]bool // nil when unknown
}

var probed struct {
	sync.Once
	info mpvInfo
}

// probeMpv asks mpv its version and options, once per run, without a window.
// Flathub's starts a sandbox each time: hence the generous timeout.
func probeMpv(bin string) mpvInfo {
	probed.Do(func() {
		run := func(arg string) []byte {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			// The exit code is not mpv's word on the matter: what it printed is.
			out, _ := exec.CommandContext(ctx, bin, arg).Output()
			if ctx.Err() != nil {
				return nil // cut short: a partial list would drop options it has
			}
			return out
		}
		var version, options []byte
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); version = run("--version") }()
		go func() { defer wg.Done(); options = run("--list-options") }()
		wg.Wait()
		line, _, _ := strings.Cut(string(version), "\n")
		probed.info.version, probed.info.versionOK = parseMpvVersion(line)
		if len(options) > 0 {
			probed.info.options = parseMpvOptions(options)
		}
	})
	return probed.info
}

// loadfileIndex says whether this mpv's loadfile takes an index before its
// options (mpv 0.38); an older one takes the options third. A version not
// understood is taken for a recent one.
func loadfileIndex(version string) bool {
	v, ok := parseMpvVersion(version)
	return !ok || !mpvOlder(v, [3]int{0, 38, 0})
}

// systemClipboard is the clipboard's text from the desktop's own tools, for
// an mpv before 0.40, which has no clipboard property: Wayland's, then X11's.
func systemClipboard() string {
	for _, c := range [][]string{{"wl-paste", "--no-newline"}, {"xclip", "-o", "-selection", "clipboard"}, {"xsel", "--clipboard", "--output"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		out, err := exec.CommandContext(ctx, c[0], c[1:]...).Output()
		cancel()
		if err == nil && len(out) < 64<<10 { // a link, not a document
			return strings.TrimSpace(string(out))
		}
	}
	return ""
}
