package main

import (
	"regexp"
	"strings"
	"testing"
)

// Notes read as the iPhone shows them: the platform goes, a short first
// sentence is the title, and each starts with a capital.
func TestNoteItems(t *testing.T) {
	got := noteItems([]string{
		"First version of Swarm. It plays AceStream channels peer to peer.",
		"Windows, Mac and Linux: channel lists in the home window, and a channel panel in the player.",
		"Windows, Mac y Linux: listas de canales en la ventana de inicio.",
		"Mac: the player. Opens faster.",
		"Updates come from Swarm's own releases on GitHub, which is a sentence much longer than forty. And more.",
		"Note: not a platform, kept.",
		"  ",
	})
	want := []struct{ title, text string }{
		{"First version of Swarm", "It plays AceStream channels peer to peer."},
		{"", "Channel lists in the home window, and a channel panel in the player."},
		{"", "Listas de canales en la ventana de inicio."},
		{"The player", "Opens faster."},
		{"", "Updates come from Swarm's own releases on GitHub, which is a sentence much longer than forty. And more."},
		{"", "Note: not a platform, kept."},
	}
	if len(got) != len(want) {
		t.Fatalf("%d items, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Title != w.title || got[i].Text != w.text {
			t.Errorf("item %d = %q / %q, want %q / %q", i, got[i].Title, got[i].Text, w.title, w.text)
		}
		if !strings.HasPrefix(string(got[i].Icon), "<svg") {
			t.Errorf("item %d has no icon", i)
		}
	}
	if got[0].Icon == got[4].Icon || got[1].Icon == got[5].Icon {
		t.Error("notes about different things share an icon")
	}
}

func TestVersionLabel(t *testing.T) {
	if got := versionLabel("1.0.0", "5"); got != "1.0.0 (5)" {
		t.Errorf("with a build: %q", got)
	}
	if got := versionLabel("1.0.0", ""); got != "1.0.0" {
		t.Errorf("without one: %q", got)
	}
}

// The version line opens this version's notes: a button, with its build.
func TestLauncherWhatsNew(t *testing.T) {
	notesShown.Store(false)
	defer notesShown.Store(false)
	page := launcherHTML(launcherView{Version: "1.0.0", Build: "5", AllNotes: []string{"Mac: the player. Opens <faster>."}})
	for _, want := range []string{`<button class="linkbtn ver" id="ver"`, "Version 1.0.0 (5)", "Swarm 1.0.0 (5)",
		`role="dialog"`, `aria-modal="true"`, ">What&#39;s new<", ">Got it<", "<b>The player</b>", "Opens &lt;faster&gt;."} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
	if !regexp.MustCompile(`if \(\s*false\s*\) showNotes\(true\)`).MatchString(page) {
		t.Error("notes opened by themselves without an update")
	}
	if strings.Contains(page, "Windows, Mac") || strings.Contains(page, "Mac: the player") {
		t.Error("the platform was left in the note")
	}
	// After an update they open by themselves; with no notes at all, never.
	if page := launcherHTML(launcherView{Version: "1.0.0", AllNotes: []string{"x"}, ShowNotes: true}); !regexp.MustCompile(`if \(\s*true\s*\) showNotes\(true\)`).MatchString(page) {
		t.Error("notes not opened after an update")
	}
	notesShown.Store(false)
	page = launcherHTML(launcherView{Version: "1.0.0", Lang: "es", ShowNotes: true})
	if !regexp.MustCompile(`if \(\s*false\s*\) showNotes\(true\)`).MatchString(page) || !strings.Contains(page, "Esta versión no tiene notas.") ||
		!strings.Contains(page, ">Novedades<") || !strings.Contains(page, ">Entendido<") || !strings.Contains(page, "Versión 1.0.0<") {
		t.Error("an empty What's new opened, or the Spanish one is wrong")
	}
}
