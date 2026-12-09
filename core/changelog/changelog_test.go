package changelog

import (
	"strings"
	"testing"
)

// The real changelog must stay valid: both languages, item for item, no version twice.
func TestEveryEntryHasBothLanguages(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range All() {
		if seen[e.Version] {
			t.Errorf("%s twice", e.Version)
		}
		seen[e.Version] = true
		if len(e.En) == 0 || len(e.En) != len(e.Es) {
			t.Errorf("%s: %d English items, %d Spanish", e.Version, len(e.En), len(e.Es))
		}
	}
}

// The rest checks the rules on a fixed history, so it holds as versions are added.
func fixture(t *testing.T) {
	saved := entries
	t.Cleanup(func() { entries = saved })
	entries = []Entry{
		{Version: "1.2.0", En: []string{"Unreleased"}, Es: []string{"Sin publicar"}},
		{Version: "1.1.0", Date: "2027-02-01", En: []string{
			"Faster start for everyone",
			"Android: sound fix",
			"Windows, Mac and Linux: a single file",
			"iPhone: lists",
		}, Es: []string{
			"Arranque más rápido para todos",
			"Android: arreglo del sonido",
			"Windows, Mac y Linux: un solo archivo",
			"iPhone: listas",
		}},
		{Version: "1.0.0", Date: "2027-01-01", Desktop: "0.9.0", En: []string{"First version"}, Es: []string{"Primera versión"}},
	}
}

func TestNotesInTheViewersLanguage(t *testing.T) {
	fixture(t)
	es := Notes("1.0.0", "es", "android")
	en := Notes("1.0.0", "fr", "android") // no French notes: English
	if len(es) != 1 || es[0] != "Primera versión" || len(en) != 1 || en[0] != "First version" {
		t.Fatalf("es %q en %q", es, en)
	}
	if Notes("9.9.9", "en", "") != nil {
		t.Fatal("notes for an unknown version")
	}
}

// Each app sees its own items: "Android…" only on Android, "Windows…"/"Mac…"
// only on the computer, "iPhone…" only on the iPhone.
func TestNotesForEachApp(t *testing.T) {
	fixture(t)
	for platform, want := range map[string][]string{
		"android": {"Faster start for everyone", "Android: sound fix"},
		"desktop": {"Faster start for everyone", "Windows, Mac and Linux: a single file"},
		"ios":     {"Faster start for everyone", "iPhone: lists"},
	} {
		if got := Notes("1.1.0", "en", platform); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: %q", platform, got)
		}
	}
	if n := Notes("1.1.0", "en", ""); len(n) != 4 {
		t.Fatalf("the site and GitHub get every item: %q", n)
	}
}

// GitHub gets only released versions, newest first.
func TestMarkdownSkipsUnreleased(t *testing.T) {
	fixture(t)
	md := Markdown()
	if !strings.HasPrefix(md, "# What's new in Swarm\n") || strings.Contains(md, "1.2.0") {
		t.Fatalf("markdown:\n%s", md)
	}
	if !strings.Contains(md, "## 1.1.0 (2027-02-01)\n\n- Faster start") || strings.Index(md, "## 1.1.0") > strings.Index(md, "## 1.0.0") {
		t.Fatalf("markdown:\n%s", md)
	}
	if !strings.Contains(md, "## 1.0.0 · desktop 0.9.0 (2027-01-01)") {
		t.Fatal("a version with its own desktop number names it")
	}
}

func TestReadyForRelease(t *testing.T) {
	fixture(t)
	if err := Ready("1.1.0"); err != nil {
		t.Fatal(err)
	}
	if Ready("1.2.0") == nil {
		t.Fatal("a version with no date is not ready")
	}
	if Ready("9.9.9") == nil {
		t.Fatal("a version with no entry is not ready")
	}
}
