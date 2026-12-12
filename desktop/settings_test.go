package main

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	yes := true
	if err := saveSettings(dir, settings{Vpn: "on", HandleLinks: &yes}); err != nil {
		t.Fatal(err)
	}
	if s := loadSettings(dir); s.Vpn != "on" || s.HandleLinks == nil || !*s.HandleLinks {
		t.Fatalf("loaded %+v", s)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestSettingsDefaultAuto(t *testing.T) {
	dir := t.TempDir()
	if s := loadSettings(dir); s.Vpn != "auto" {
		t.Fatalf("missing file: %+v", s)
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{not json"), 0o644)
	if s := loadSettings(dir); s.Vpn != "auto" {
		t.Fatalf("corrupt file: %+v", s)
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"vpn":"sideways"}`), 0o644)
	if s := loadSettings(dir); s.Vpn != "auto" {
		t.Fatalf("unknown mode: %+v", s)
	}
}

func TestSettingsEngine(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"vpn":"on"}`), 0o644)
	if s := loadSettings(dir); s.Engine {
		t.Fatalf("a file without the key reads as on: %+v", s)
	}
	saveEngine(dir, true)
	if s := loadSettings(dir); !s.Engine || s.Vpn != "on" {
		t.Fatalf("after saving the engine on: %+v", s)
	}
	saveEngine(dir, false)
	if s := loadSettings(dir); s.Engine {
		t.Fatalf("after saving the engine off: %+v", s)
	}
}

// Sharing and statistics: defaults, a change kept with the rest, unknown values refused.
func TestSaveSetting(t *testing.T) {
	dir := t.TempDir()
	if s := loadSettings(dir); s.Upload != "normal" || !s.statsOn() {
		t.Fatalf("defaults: %+v", s)
	}
	saveVpn(dir, "on")
	if !saveSetting(dir, "upload", "limited") || !saveSetting(dir, "stats", "off") {
		t.Fatal("a known setting was refused")
	}
	for _, kv := range [][2]string{{"upload", "fast"}, {"stats", "maybe"}, {"vpn", "off"}} {
		if saveSetting(dir, kv[0], kv[1]) {
			t.Errorf("%s=%s was accepted", kv[0], kv[1])
		}
	}
	s := loadSettings(dir)
	if s.Upload != "limited" || s.statsOn() || s.Vpn != "on" {
		t.Fatalf("got %+v", s)
	}
	for mode, want := range map[string]int64{"normal": 0, "limited": limitedUploadKBps, "off": -1, "": 0} {
		if got := uploadKBps(mode); got != want {
			t.Errorf("uploadKBps(%q) = %d, want %d", mode, got, want)
		}
	}
}

// Changes made at once from the launcher, the player and the engine all stay.
func TestSettingsChangesTogether(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); saveVpn(dir, "on") }()
		go func() { defer wg.Done(); saveEngine(dir, true) }()
		go func() { defer wg.Done(); saveSetting(dir, "upload", "off") }()
	}
	wg.Wait()
	if s := loadSettings(dir); s.Vpn != "on" || !s.Engine || s.Upload != "off" {
		t.Errorf("settings = %+v", s)
	}
}
