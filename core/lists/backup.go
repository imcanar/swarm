package lists

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// A backup is every list of one device in one file, to take them to another:
// the app writes it ({"export": true}) and the other device's app joins it to
// its own lists ({"restore": "<the file>"}), so nothing there is lost.

const backupKind = "canalpeer-lists"

type backup struct {
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	Saved   int64  `json:"saved"` // Unix seconds
	Lists   []List `json:"lists"`
}

var errNotBackup = errors.New("That file is not a Swarm or CanalPeer backup.")

// exportLists is the backup of the lists in dir, as JSON text.
func exportLists(dir string, now time.Time) string {
	ls := loadLists(dir)
	if ls == nil {
		ls = []List{}
	}
	b, _ := json.MarshalIndent(backup{Kind: backupKind, Version: 1, Saved: now.Unix(), Lists: ls}, "", " ")
	return string(b)
}

// restoreResult says what a restore did.
type restoreResult struct {
	Lists    []List `json:"lists"`    // as stored now
	Added    int    `json:"added"`    // lists that were not there
	Joined   int    `json:"joined"`   // lists that were, which got the channels they lacked
	Channels int    `json:"channels"` // channels new to this device's lists
}

// restoreLists joins a backup to the lists in dir: a list named as one there
// (capitals aside) gets the channels it lacks, and its links if it has none;
// the favourites join the favourites; any other list is added after them.
// A bare array of lists (lists.json itself) is taken too.
func restoreLists(dir, text string) (restoreResult, error) {
	var in []List
	var b backup
	t := strings.TrimSpace(strings.TrimPrefix(text, "\uFEFF"))
	switch {
	case json.Unmarshal([]byte(t), &b) == nil && b.Kind == backupKind:
		in = b.Lists
	case json.Unmarshal([]byte(t), &in) == nil && len(in) > 0:
	default:
		return restoreResult{}, errNotBackup
	}
	in = cleanLists(in)
	listsMu.Lock()
	defer listsMu.Unlock()
	ls := loadLists(dir)
	var r restoreResult
	find := func(l List) int {
		for i, have := range ls {
			if l.Fav && have.Fav || !l.Fav && !have.Fav && strings.EqualFold(have.Name, l.Name) {
				return i
			}
		}
		return -1
	}
	for _, l := range in {
		i := find(l)
		// Both are clean: within the caps here, cleanLists drops nothing
		// after, and the counts say what was really stored.
		if i < 0 {
			if len(ls) == maxLists {
				continue
			}
			ls = append(ls, l)
			r.Added++
			r.Channels += len(l.Channels)
			continue
		}
		had := map[string]bool{}
		for _, c := range ls[i].Channels {
			had[c.ID] = true
		}
		n := 0
		for _, c := range l.Channels {
			if !had[c.ID] && len(ls[i].Channels) < maxListChannels {
				ls[i].Channels = append(ls[i].Channels, c)
				n++
			}
		}
		if ls[i].Source == "" {
			ls[i].Source = l.Source
		}
		if ls[i].Epg == "" {
			ls[i].Epg = l.Epg
		}
		r.Joined++
		r.Channels += n
	}
	r.Lists = cleanLists(ls)
	if err := writeLists(dir, r.Lists); err != nil {
		return restoreResult{}, err
	}
	return r, nil
}
