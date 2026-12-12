package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"html/template"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

//go:embed launcher.html
var launcherPage string

//go:embed mark.svg
var markSVG string

//go:embed fonts/Outfit-Regular.ttf
var fontRegular []byte

//go:embed fonts/Outfit-SemiBold.ttf
var fontSemiBold []byte

//go:embed fonts/Outfit-Bold.ttf
var fontBold []byte

var launcherTmpl = template.Must(template.New("launcher").Parse(launcherPage))

// launcherView is what the launcher shows besides its fixed content.
type launcherView struct {
	Version      string
	Build        string        // the build's number, shown as "1.0.0 (5)"; "" shows the version alone
	Lang         string        // the words' language: "es", or English otherwise
	Banner       string        // update line; empty hides it
	BannerAction string        // "download": the viewer fetches the update themselves
	Notes        []string      // what changed, right after updating itself: shown at once
	AllNotes     []string      // this version's notes, shown when the viewer clicks the version
	ShowNotes    bool          // show AllNotes at once (after an update)
	Recent       []recentRow   // the channels played here, newest first
	Lists        []channelList // the viewer's own channel lists
	Vpn          string        // the WARP mode chosen: "auto", "on" or "off"
	VpnInUse     bool          // connections go through WARP right now
	Engine       bool          // the engine for other apps is on
	EngineNote   string        // why it is off against the viewer's wish; empty hides it
	Upload       string        // sharing with peers: "normal", "limited" or "off"
	Stats        bool          // reports to canalpeer.com are on
}

// notesShown is set once the launcher has opened What's new by itself: the
// launcher comes back after each channel, and the notes are shown once a run.
var notesShown atomic.Bool

// launcherHTML is the whole launcher page: fonts and mark inline, so it shows
// without network and from any web view.
func launcherHTML(v launcherView) string {
	notes := v.AllNotes
	if len(notes) == 0 {
		notes = v.Notes
	}
	auto := (v.ShowNotes || len(v.Notes) > 0) && len(notes) > 0 && !notesShown.Swap(true)
	var b bytes.Buffer
	launcherTmpl.Execute(&b, struct {
		launcherView
		VersionLabel                        string
		NoteItems                           []noteItem
		AutoNotes                           bool
		Mark                                template.HTML
		FontRegular, FontSemiBold, FontBold string
		T                                   map[string]string
	}{v, versionLabel(v.Version, v.Build), noteItems(notes), auto, template.HTML(markSVG),
		base64.StdEncoding.EncodeToString(fontRegular),
		base64.StdEncoding.EncodeToString(fontSemiBold),
		base64.StdEncoding.EncodeToString(fontBold),
		launcherText(v.Lang)})
	return b.String()
}

// versionLabel is the version as the launcher shows it: "1.0.0 (5)" with a
// build number, as the iPhone does.
func versionLabel(version, build string) string {
	if build = strings.TrimSpace(build); build != "" {
		return version + " (" + build + ")"
	}
	return version
}

// noteItem is one line of What's new: a short title when the note starts
// with one, the rest, and an icon for what it is about.
type noteItem struct {
	Title, Text string
	Icon        template.HTML
}

// noteItems words a version's notes as the iPhone's WhatsNewSheet does:
// "Windows, Mac and Linux: " goes (these are this platform's notes), and a
// first sentence of up to 40 characters becomes the title.
func noteItems(lines []string) []noteItem {
	var out []noteItem
	for _, line := range lines {
		s := dropPlatform(strings.TrimSpace(line))
		if s == "" {
			continue
		}
		var it noteItem
		if dot := strings.Index(s, ". "); dot > 0 && utf8.RuneCountInString(s[:dot]) <= 40 {
			it.Title, s = capitalize(s[:dot]), strings.TrimSpace(s[dot+2:])
		}
		it.Text = capitalize(s)
		it.Icon = noteIcon(it.Title + " " + it.Text)
		out = append(out, it)
	}
	return out
}

// dropPlatform takes "Windows, Mac and Linux: " (or "Mac: "…) off a note.
func dropPlatform(s string) string {
	head, rest, ok := strings.Cut(s, ": ")
	if !ok || len(head) > 40 {
		return s
	}
	words := strings.FieldsFunc(strings.ToLower(head), func(r rune) bool { return r == ',' || r == '/' || unicode.IsSpace(r) })
	platform := false
	for _, w := range words {
		switch w {
		case "windows", "mac", "macos", "linux":
			platform = true
		case "and", "y", "&":
		default:
			return s
		}
	}
	if !platform {
		return s
	}
	return rest
}

func capitalize(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// noteIcons are simple line pictures (24×24, drawn in the text's colour), by
// what a note talks about; the first whose words the note has wins.
var noteIcons = []struct {
	words []string
	svg   string
}{
	{[]string{"primera", "first"}, `<path d="M12 3l1.8 4.7L18.5 9.5l-4.7 1.8L12 16l-1.8-4.7L5.5 9.5l4.7-1.8z"/><path d="M19 15l.8 2.2L22 18l-2.2.8L19 21l-.8-2.2L16 18l2.2-.8z"/>`},
	{[]string{"lista", "list"}, `<path d="M9 6h11M9 12h11M9 18h11"/><circle cx="4.5" cy="6" r="1"/><circle cx="4.5" cy="12" r="1"/><circle cx="4.5" cy="18" r="1"/>`},
	{[]string{"guía", "guide", "programme", "programa"}, `<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M3 10h18M8 3v4M16 3v4"/>`},
	{[]string{"panel", "player", "reproductor"}, `<rect x="3" y="5" width="18" height="12" rx="2"/><path d="M10 9l4 2-4 2z"/><path d="M8 21h8"/>`},
	{[]string{"versión", "version", "notas", "notes"}, `<circle cx="12" cy="12" r="9"/><path d="M12 11v6M12 7.5v.5"/>`},
	{[]string{"actualizaci", "update", "release"}, `<circle cx="12" cy="12" r="9"/><path d="M12 7v9M8 12.5l4 4 4-4"/>`},
	{[]string{"vpn", "warp"}, `<path d="M12 3l8 3v6c0 4.5-3.4 8-8 9-4.6-1-8-4.5-8-9V6z"/><path d="M9 12l2 2 4-4"/>`},
	{[]string{"tele", " tv", "chromecast", "dlna"}, `<rect x="3" y="5" width="18" height="12" rx="2"/><path d="M8 21h8M12 17v4"/>`},
}

// noteIconDefault is a tick in a circle.
const noteIconDefault = `<circle cx="12" cy="12" r="9"/><path d="M8 12.5l3 3 5-6"/>`

func noteIcon(s string) template.HTML {
	l := strings.ToLower(s)
	svg := noteIconDefault
	for _, k := range noteIcons {
		if containsAny(l, k.words) {
			svg = k.svg
			break
		}
	}
	return template.HTML(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + svg + `</svg>`)
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// repoURL is where Swarm's code lives, linked from the launcher's footer.
const repoURL = "https://github.com/imcanar/swarm"
