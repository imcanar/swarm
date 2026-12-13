package lists

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// The summary counts what was stored: lists past maxLists, and channels past
// maxListChannels, are not.
func TestRestoreCountsWithinCaps(t *testing.T) {
	dir := t.TempDir()
	var have []List
	for i := range maxLists - 1 {
		have = append(have, List{Name: fmt.Sprintf("L%d", i)})
	}
	have[0].Channels = make([]Channel, maxListChannels-1)
	for i := range have[0].Channels {
		have[0].Channels[i] = Channel{ID: fmt.Sprintf("%040x", i+1)}
	}
	if err := saveLists(dir, cleanLists(have)); err != nil {
		t.Fatal(err)
	}
	in := []List{
		{Name: "L0", Channels: []Channel{{ID: idA}, {ID: idB}}}, // room for one
		{Name: "New1", Channels: []Channel{{ID: idA}}},          // room for this list
		{Name: "New2", Channels: []Channel{{ID: idB}}},          // and not this one
	}
	b, _ := json.Marshal(in)
	r, err := restoreLists(dir, string(b))
	if err != nil {
		t.Fatal(err)
	}
	if r.Added != 1 || r.Joined != 1 || r.Channels != 2 || len(r.Lists) != maxLists {
		t.Fatalf("added %d joined %d channels %d lists %d", r.Added, r.Joined, r.Channels, len(r.Lists))
	}
}

// Restores run one at a time: none of them is lost.
func TestConcurrentRestoresKeepEveryList(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			restoreLists(dir, fmt.Sprintf(`[{"name":"L%d","channels":[{"id":"%s"}]}]`, i, idA))
		}()
	}
	wg.Wait()
	if n := len(loadLists(dir)); n != 8 {
		t.Fatalf("%d lists after 8 restores", n)
	}
}

// A backup from one device joins the lists of another without losing any.
func TestBackupRestore(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	if err := saveLists(from, cleanLists([]List{
		{Name: "Favs", Fav: true, Channels: []Channel{{ID: idA, Name: "Uno"}}},
		{Name: "Sport", Source: "https://example.com/s.m3u", Epg: "https://example.com/g.xml",
			Channels: []Channel{{ID: idA, Name: "Uno", Group: "F"}, {ID: idB, Name: "Dos"}}},
		{Name: "Cine", Channels: []Channel{{ID: idC}}},
	})); err != nil {
		t.Fatal(err)
	}
	if err := saveLists(to, cleanLists([]List{
		{Name: "sport", Channels: []Channel{{ID: idB, Name: "Mine"}}},
		{Name: "Favourites", Fav: true, Channels: []Channel{{ID: idC}}},
	})); err != nil {
		t.Fatal(err)
	}
	var exp struct{ Backup string }
	json.Unmarshal([]byte(listsReply(from, `{"export":true}`)), &exp)
	if !strings.Contains(exp.Backup, `"kind": "canalpeer-lists"`) {
		t.Fatalf("backup = %s", exp.Backup)
	}
	req, _ := json.Marshal(map[string]string{"restore": "\uFEFF" + exp.Backup})
	var r restoreResult
	json.Unmarshal([]byte(listsReply(to, string(req))), &r)
	if r.Added != 1 || r.Joined != 2 || r.Channels != 3 {
		t.Fatalf("added %d joined %d channels %d", r.Added, r.Joined, r.Channels)
	}
	ls := loadLists(to)
	if len(ls) != 3 || !ls[0].Fav || len(ls[0].Channels) != 2 || ls[2].Name != "Cine" {
		t.Fatalf("lists = %+v", ls)
	}
	sp := ls[1]
	if sp.Name != "sport" || len(sp.Channels) != 2 || sp.Channels[0].Name != "Mine" || sp.Source == "" || sp.Epg == "" {
		t.Errorf("sport = %+v", sp)
	}
	// Restoring again adds nothing.
	json.Unmarshal([]byte(listsReply(to, string(req))), &r)
	if r.Added != 0 || r.Channels != 0 {
		t.Errorf("again: %+v", r)
	}
	// lists.json itself is taken too; anything else is refused.
	if _, err := restoreLists(t.TempDir(), `[{"name":"X","channels":[{"id":"`+idA+`"}]}]`); err != nil {
		t.Errorf("lists.json: %v", err)
	}
	for _, bad := range []string{"", "#EXTM3U", `{"kind":"other"}`, "[]"} {
		if _, err := restoreLists(t.TempDir(), bad); err != errNotBackup {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
