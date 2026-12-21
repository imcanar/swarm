package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPanelList(t *testing.T) {
	a := channelList{Name: "a", Channels: []listChannel{{ID: "1"}, {ID: "2"}}}
	b := channelList{Name: "b", Channels: []listChannel{{ID: "2"}, {ID: "3"}}}
	ls := []channelList{a, b}
	for _, c := range []struct {
		open int
		id   string
		want string
	}{
		{1, "2", "b"}, // the open list has it
		{0, "3", "b"}, // the first list that has it
		{1, "9", "b"}, // none has it: the open list
		{7, "9", "a"}, // nor is the open list known
		{-1, "1", "a"},
	} {
		if l, ok := panelList(ls, c.open, c.id); !ok || l.Name != c.want {
			t.Errorf("panelList(open %d, %q) = %q, want %q", c.open, c.id, l.Name, c.want)
		}
	}
	if _, ok := panelList(nil, 0, "1"); ok {
		t.Error("no lists, yet a list")
	}
}

func TestNeighbour(t *testing.T) {
	p := panelData{Items: []panelItem{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
	for _, c := range []struct {
		id   string
		step int
		want string
	}{
		{"a", 1, "b"}, {"c", 1, "a"}, {"a", -1, "c"}, {"b", -1, "a"},
		{"x", 1, "a"}, {"x", -1, "c"}, // not in the list: its ends
	} {
		if got := neighbour(p, c.id, c.step); got != c.want {
			t.Errorf("neighbour(%q, %d) = %q, want %q", c.id, c.step, got, c.want)
		}
	}
	if got := neighbour(panelData{}, "a", 1); got != "" {
		t.Errorf("empty list: %q", got)
	}
}

func TestChannelPanel(t *testing.T) {
	dir := t.TempDir()
	id1, id2 := strings.Repeat("1", 40), strings.Repeat("2", 40)
	if err := saveLists(dir, []channelList{{Name: "Mine", Channels: []listChannel{
		{ID: id1, Name: "One", Group: "News"},
		{ID: id2},
	}}}); err != nil {
		t.Fatal(err)
	}
	p := channelPanel(dir, id2, time.Now(), true)
	if p.List != "Mine" || p.Current != id2 || p.Px != logoPx || len(p.Items) != 2 {
		t.Fatalf("panel = %+v", p)
	}
	if p.Items[0].Name != "One" || p.Items[0].Group != "News" || p.Items[1].Name == "" {
		t.Errorf("items = %+v", p.Items)
	}
	b, _ := json.Marshal(p)
	if !strings.Contains(string(b), `"items":[{"id":"`+id1+`","name":"One","group":"News"}`) {
		t.Errorf("json = %s", b)
	}
	// No lists: an empty panel, still sent, so it says how to make one.
	if p := channelPanel(t.TempDir(), id1, time.Now(), true); p.Items == nil || len(p.Items) != 0 {
		t.Errorf("no lists: %+v", p)
	}
}
