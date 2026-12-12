package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const idA = "f16d68fa5ff64f3894a45062ca28e4e66f142c6a"

// The launcher page gets the lists as data for its script, and its controls.
func TestLauncherLists(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Lists: []channelList{
		{Name: "Sport </script><b>x</b>", Channels: []listChannel{{ID: idA, Name: "Canal Uno"}}},
	}})
	for _, want := range []string{"My lists", `id="listsel"`, `id="listnew"`, `id="addf"`, "cpLists(",
		"Copy as M3U", ">Import<", ">Rename<", ">Delete<", idA, "Canal Uno"} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
	if strings.Contains(page, "</script><b>x</b>") {
		t.Error("a list name ended the script")
	}
	if !regexp.MustCompile(`let lists = \s*null\s*\|\| \[\]`).MatchString(launcherHTML(launcherView{Version: "1.1.0"})) {
		t.Error("no lists should reach the script as null")
	}
}

// Recent rows carry a ＋ that saves the channel to the open list.
func TestLauncherRecentSave(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Recent: []recentRow{{ID: idA, Name: "Canal Uno", Short: "f16d…2c6a", Ago: "2 h ago"}}})
	for _, want := range []string{`data-name="Canal Uno"`, `class="x save"`, `class="x forget"`} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
}

// The launcher offers Update and Link… for lists, and the sharing and statistics choices.
func TestLauncherListLinkAndSettings(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Stats: true})
	for _, want := range []string{`data-act="update"`, `data-act="link"`, `id="listsearch"`, "group-title",
		`class="opt on" data-upload="normal"`, `data-upload="limited"`, `data-upload="off"`,
		`class="opt on" data-stats="on"`, "cpSetting(", "Sharing with others", "Usage statistics"} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
	page = launcherHTML(launcherView{Version: "1.1.0", Upload: "off"})
	if !strings.Contains(page, `class="opt on" data-upload="off"`) || !strings.Contains(page, `class="opt on" data-stats="off"`) ||
		strings.Contains(page, `class="opt on" data-upload="normal"`) {
		t.Error("sharing off / statistics off not marked alone")
	}
}

// A backup lands in the folder, under a name of its own each time.
func TestWriteBackup(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	if err := saveLists(dir, []channelList{{Name: "Sport", Channels: []listChannel{{ID: idA}}}}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	a, err := writeBackup(dir, folder, now)
	b, err2 := writeBackup(dir, folder, now)
	if err != nil || err2 != nil || filepath.Base(a) != "swarm-lists-2026-12-09.json" || filepath.Base(b) != "swarm-lists-2026-12-09-2.json" {
		t.Fatalf("%s %v, %s %v", a, err, b, err2)
	}
	text, _ := os.ReadFile(a)
	if !strings.Contains(string(text), `"kind": "canalpeer-lists"`) || !strings.Contains(string(text), idA) {
		t.Errorf("backup = %s", text)
	}
}

// A file reads the same whatever Windows saved it as.
func TestDecodeText(t *testing.T) {
	const want = "#EXTINF:-1,España – Fútbol €"
	utf16le, utf16be := []byte{0xFF, 0xFE}, []byte{0xFE, 0xFF}
	for _, r := range want {
		utf16le = append(utf16le, byte(r), byte(r>>8))
		utf16be = append(utf16be, byte(r>>8), byte(r))
	}
	for name, in := range map[string][]byte{
		"utf-8":        []byte(want),
		"utf-8 bom":    append([]byte{0xEF, 0xBB, 0xBF}, want...),
		"utf-16le":     utf16le,
		"utf-16be":     utf16be,
		"windows-1252": []byte("#EXTINF:-1,Espa\xf1a \x96 F\xfatbol \x80"),
	} {
		if got := decodeText(in); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := decodeText([]byte("caf\xe9")); got != "café" {
		t.Errorf("latin-1: %q", got)
	}
}

// The launcher hands the app a file's bytes and gets its text back.
func TestListsReplyFile(t *testing.T) {
	dir := t.TempDir()
	if got := listsReply(dir, `{"file":"I0VYVE0zVQpF8w=="}`); got != `{"text":"#EXTM3U\nEó"}` {
		t.Errorf("file: %s", got)
	}
	if got := listsReply(dir, `{"file":"not base64!"}`); got != `{"error":"unreadable"}` {
		t.Errorf("bad file: %s", got)
	}
}
