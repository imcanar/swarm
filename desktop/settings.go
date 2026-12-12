package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
)

// settings is settings.json in the data dir: what the viewer chose.
type settings struct {
	HandleLinks *bool  `json:"handleLinks,omitempty"` // Windows: take acestream:// from another app
	Vpn         string `json:"vpn"`                   // WARP: "auto", "on" or "off"
	Engine      bool   `json:"engine"`                // other apps play through 127.0.0.1:6878
	Upload      string `json:"upload"`                // sharing with other peers: "normal", "limited" or "off"
	Stats       *bool  `json:"stats,omitempty"`       // reports to canalpeer.com; nil is on, as before
}

// limitedUploadKBps is "limited" sharing: 125 kB/s, 1 Mbit/s.
const limitedUploadKBps = 125

// uploadKBps is the sharing choice in mobile.SetUpload's terms.
func uploadKBps(mode string) int64 {
	switch mode {
	case "off":
		return -1
	case "limited":
		return limitedUploadKBps
	}
	return 0
}

// statsOn says whether the reports to canalpeer.com may be sent.
func (s settings) statsOn() bool { return s.Stats == nil || *s.Stats }

// saveSetting stores one choice the launcher made ("upload" or "stats"),
// keeping the others, and says whether it was one it knows.
func saveSetting(dir, key, value string) bool {
	switch {
	case key == "upload" && (value == "normal" || value == "limited" || value == "off"):
		updateSettings(dir, func(s *settings) { s.Upload = value })
	case key == "stats" && (value == "on" || value == "off"):
		on := value == "on"
		updateSettings(dir, func(s *settings) { s.Stats = &on })
	default:
		return false
	}
	return true
}

// settingsMu keeps two changes from reading the file at once, the second
// then writing over the first (the launcher, the player and the engine each
// store theirs).
var settingsMu sync.Mutex

// updateSettings changes the stored settings with change, keeping the others.
func updateSettings(dir string, change func(*settings)) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	s := loadSettings(dir)
	change(&s)
	if err := saveSettings(dir, s); err != nil {
		log.Print("settings: ", err)
	}
}

// loadSettings never fails: a missing or broken file is the defaults.
func loadSettings(dir string) settings {
	var s settings
	b, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	if json.Unmarshal(b, &s) != nil {
		s = settings{}
	}
	if s.Vpn != "on" && s.Vpn != "off" {
		s.Vpn = "auto"
	}
	if s.Upload != "limited" && s.Upload != "off" {
		s.Upload = "normal"
	}
	return s
}

// saveVpn stores a new WARP mode, keeping the other settings.
func saveVpn(dir, mode string) {
	updateSettings(dir, func(s *settings) { s.Vpn = mode })
}

// saveEngine stores whether the engine for other apps runs, keeping the other settings.
func saveEngine(dir string, on bool) {
	updateSettings(dir, func(s *settings) { s.Engine = on })
}

// saveSettings replaces the file whole.
func saveSettings(dir string, s settings) error {
	b, _ := json.MarshalIndent(s, "", "  ")
	return writeFileAtomic(dir, "settings.json", b)
}

// writeFileAtomic replaces dir/name whole, so a crash mid-write leaves the old one.
func writeFileAtomic(dir, name string, b []byte) error {
	f, err := os.CreateTemp(dir, name+".tmp*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, name))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
