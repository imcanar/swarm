package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"canalpeer.com/core/lists"
)

// The channel lists, their guides and their signal live in core/lists, which
// the phone apps share. What is the desktop's own: the list the launcher
// shows (for the player's panel) and the logos as pictures for its page.

type (
	listChannel = lists.Channel
	channelList = lists.List
	onNow       = lists.OnNow
)

// openList is the list the launcher shows, which the player's channel panel
// shows too when the channel playing is in it.
var openList atomic.Int64

var guideClient = lists.HTTPClient

func loadLists(dir string) []channelList                      { return lists.Load(dir) }
func saveLists(dir string, ls []channelList) error            { return lists.Save(dir, ls) }
func cleanSource(s string) string                             { return lists.CleanSource(s) }
func rawLink(s string) string                                 { return lists.RawLink(s) }
func userAgent() string                                       { return lists.UserAgent() }
func guideVersion() int                                       { return lists.GuideVersion() }
func statusVersion() int                                      { return lists.StatusVersion() }
func groupOrder(chs []listChannel) ([]int, map[string]string) { return lists.GroupOrder(chs) }

// listsReply answers the launcher's cpLists calls, JSON in and out: those of
// lists.Reply, and
//
//	{"open": i}        -> the launcher shows list i
//	{"updated": true}  -> the lists were updated from their links: enough for this run
//	{"logos": [links]} -> {"logos": {link: data link or ""}, "pending": bool} (logo.go)
//	{"backup": true}   -> {"file": name, "folder": its folder} or {"error": "..."}:
//	                      every list saved in a file to take to another device
//	{"file": base64}   -> {"text": "..."} or {"error": "tooBig" | "unreadable"}:
//	                      a file the viewer opened, as text (decodeText)
func listsReply(dir, request string) string {
	var req struct {
		Open    *int      `json:"open"`
		Updated *bool     `json:"updated"`
		Logos   *[]string `json:"logos"`
		Backup  *bool     `json:"backup"`
		File    *string   `json:"file"`
	}
	json.Unmarshal([]byte(request), &req)
	switch {
	case req.File != nil:
		reply := map[string]string{}
		if b, err := base64.StdEncoding.DecodeString(*req.File); err != nil {
			reply["error"] = "unreadable"
		} else if len(b) > maxFileBytes {
			reply["error"] = "tooBig"
		} else {
			reply["text"] = decodeText(b)
		}
		b, _ := json.Marshal(reply)
		return string(b)
	case req.Open != nil:
		openList.Store(int64(*req.Open))
		return `{"ok":true}`
	case req.Updated != nil:
		listsUpdated.Store(true)
		return `{"ok":true}`
	case req.Logos != nil:
		b, _ := json.Marshal(logosReply(dir, *req.Logos))
		return string(b)
	case req.Backup != nil:
		reply := map[string]string{}
		if path, err := writeBackup(dir, backupFolder(), time.Now()); err != nil {
			reply["error"] = err.Error()
		} else {
			reply["file"], reply["folder"] = filepath.Base(path), filepath.Dir(path)
		}
		b, _ := json.Marshal(reply)
		return string(b)
	}
	return lists.Reply(dir, request)
}

// panelGuide is the guide of the panel's list, nil while it is not read.
func panelGuide(dir, epg string) *lists.Guide {
	g, _, _ := lists.GuideFor(dir, epg)
	return g
}

// showsAt is what c shows at now, nil where the guide does not know.
func showsAt(g *lists.Guide, c listChannel, now time.Time) *onNow { return g.At(c.Tvg, c.Name, now) }

// liveStates is "on" or "off" for each channel known (lists.States).
func liveStates(dir string, ids []string) map[string]string {
	st, _ := lists.States(dir, ids)
	return st
}

// liveSeen is the same for the channels already checked, asking nothing.
func liveSeen(ids []string) map[string]string { return lists.Seen(ids) }

// backupFolder is where a backup is saved: the Downloads folder, else home.
func backupFolder() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	if d := filepath.Join(home, "Downloads"); isDir(d) {
		return d
	}
	return home
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// writeBackup saves every list of dir in folder, as swarm-lists-<date>.json
// (with -2, -3… when that name is taken), and returns its path.
func writeBackup(dir, folder string, now time.Time) (string, error) {
	var r struct{ Backup string }
	json.Unmarshal([]byte(lists.Reply(dir, `{"export":true}`)), &r)
	base := "swarm-lists-" + now.Format("2006-01-02")
	for n := 1; n < 100; n++ {
		name := base + ".json"
		if n > 1 {
			name = fmt.Sprintf("%s-%d.json", base, n)
		}
		path := filepath.Join(folder, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(r.Backup)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return path, err
	}
	return "", errors.New("too many backups today in " + folder)
}

// maxFileBytes is the biggest file the launcher reads: a backup of many
// lists; a list itself is at most 8 MB (core/lists).
const maxFileBytes = 64 << 20

// decodeText is a file's text whatever Windows saved it as: UTF-8 (without
// its byte-order mark), UTF-16 with its mark, or else Windows-1252, which old
// M3U files use and which reads Latin-1 too, so accents survive (the
// iPhone's readText).
func decodeText(b []byte) string {
	switch {
	case len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF:
		return strings.ToValidUTF8(string(b[3:]), "\uFFFD")
	case len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF):
		be := b[0] == 0xFE
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if be {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			} else {
				u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
			}
		}
		return string(utf16.Decode(u))
	case utf8.Valid(b):
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) + len(b)/8)
	for _, c := range b {
		if c >= 0x80 && c < 0xA0 {
			sb.WriteRune(cp1252[c-0x80])
		} else {
			sb.WriteRune(rune(c)) // Latin-1 is Unicode's first 256
		}
	}
	return sb.String()
}

// cp1252 is what Windows-1252 puts at 0x80–0x9F, where Latin-1 has controls.
var cp1252 = [32]rune{
	'€', 0x81, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0x8D, 'Ž', 0x8F,
	0x90, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0x9D, 'ž', 'Ÿ',
}
