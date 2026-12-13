package lists

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"canalpeer.com/core/route"
)

// serveLocally lets the package's clients reach the test servers, on
// loopback, for one test: they refuse local addresses otherwise.
func serveLocally(t *testing.T) {
	was := [3]*http.Client{listClient, logoClient, guideClient}
	listClient, logoClient, guideClient = route.HTTPClient(30*time.Second), route.HTTPClient(20*time.Second), route.HTTPClient(time.Minute)
	t.Cleanup(func() { listClient, logoClient, guideClient = was[0], was[1], was[2] })
}

// The apps set the version while downloads may run (go test -race).
func TestSetVersionWhileDownloading(t *testing.T) {
	t.Cleanup(func() { setVersion.Store(nil) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			userAgent()
		}
	}()
	SetVersion("9.9.9")
	<-done
	if ua := userAgent(); !strings.HasPrefix(ua, "Swarm/9.9.9 ") {
		t.Fatalf("User-Agent %q", ua)
	}
}

// A list's links must not reach this device: the engine at 127.0.0.1:6878
// would join any swarm a logo or guide link names.
func TestListLinksNeverReachTheDevice(t *testing.T) {
	var hit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Store(true) }))
	defer srv.Close()
	if _, err := FetchLogo(srv.URL + "/a.png"); err == nil {
		t.Error("logo fetched from loopback")
	}
	if _, err := fetchGuide(srv.URL+"/g.xml", time.Now()); err == nil {
		t.Error("guide fetched from loopback")
	}
	if _, err := fetchOne(srv.URL + "/l.m3u"); err == nil || !strings.Contains(err.Error(), "this device") {
		t.Errorf("list from loopback: %v", err)
	}
	if hit.Load() {
		t.Fatal("the local server was reached")
	}
}

const (
	idA = "f16d68fa5ff64f3894a45062ca28e4e66f142c6a"
	idB = "eab7aeef0218ce8b0752e596e4792b69eda4df5e"
	idC = "0123456789abcdef0123456789abcdef01234567"
)

func TestParseChannelsM3U(t *testing.T) {
	text := string(rune(0xFEFF)) + "#EXTM3U\n" +
		`#EXTINF:-1 tvg-id="uno" tvg-name="Uno, HD" group-title="Sport",Canal Uno HD` + "\n" +
		"acestream://" + strings.ToUpper(idA) + "\n" +
		"#EXTGRP:Sport\n" +
		"#EXTINF:-1,Canal Dos\r\n" +
		"http://127.0.0.1:6878/ace/getstream?id=" + idB + "&pid=1\r\n" +
		"#EXTINF:-1,Not AceStream\n" +
		"https://example.com/live.m3u8\n" +
		"#EXTINF:-1,Canal Tres\n" +
		"acestream://?infohash=" + idC + "\n"
	// group-title names one entry's group; #EXTGRP starts a group that lasts.
	want := []listChannel{
		{ID: idA, Name: "Canal Uno HD", Group: "Sport", Tvg: "uno"},
		{ID: idB, Name: "Canal Dos", Group: "Sport"},
		{ID: "ih-" + idC, Name: "Canal Tres", Group: "Sport"},
	}
	if got := parseChannels(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A backup of the lists pasted or opened as a list: its channels, with their
// names, groups and logos, not channels named "id" after the key.
// A line too long to be a channel is skipped; the channels after it stay.
func TestParseChannelsSkipsOverlongLine(t *testing.T) {
	text := "#EXTM3U\nacestream://" + idA + " Uno\n#EXTINF:-1," + strings.Repeat("x", maxLineBytes) + "\nacestream://" + idB + " Dos\n"
	if got := parseChannels(text); len(got) != 2 || got[1].ID != idB || got[1].Name != "Dos" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseChannelsJSON(t *testing.T) {
	text := `{"kind": "canalpeer-lists", "version": 1, "saved": 1, "lists": [
 {"name": "Uno", "channels": [
  {"id": "` + idA + `", "name": "Canal Uno", "group": "Sport", "logo": "https://example.com/uno.png", "tvg": "uno"},
  {"id": "` + idB + `", "name": "Canal Dos"}]},
 {"name": "Dos", "channels": [
  {"id": "` + idA + `", "name": "Again"},
  {"id": "not a channel", "name": "Nada"},
  {"id": "` + idC + `"}]}]}`
	want := []listChannel{
		{ID: idA, Name: "Canal Uno", Group: "Sport", Logo: "https://example.com/uno.png", Tvg: "uno"},
		{ID: idB, Name: "Canal Dos"},
		{ID: idC, Name: ""},
	}
	if got := parseChannels(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	// A bare array of channels too; JSON without channels finds none.
	if got := parseChannels(`[{"id": "acestream://` + idB + `", "name": "Dos"}]`); !reflect.DeepEqual(got, []listChannel{{ID: idB, Name: "Dos"}}) {
		t.Fatalf("array: got %+v", got)
	}
	if got := parseChannels(`{"kind": "canalpeer-lists", "lists": []}`); len(got) != 0 {
		t.Fatalf("empty: got %+v", got)
	}
}

// One per line, a name before or after the link, kept once.
func TestParseChannelsLines(t *testing.T) {
	text := "Canal Uno - acestream://" + idA + "\n" +
		idB + " | Canal Dos\n" +
		"some heading\n" +
		"\n" +
		"acestream://" + idA + " again\n" + // the same channel: kept the first time
		"(" + idC + ")\n"
	want := []listChannel{
		{ID: idA, Name: "Canal Uno"},
		{ID: idB, Name: "Canal Dos"},
		{ID: idC, Name: ""},
	}
	if got := parseChannels(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// An #EXTINF name is for the link right after it, not for a later one.
func TestParseChannelsNameDoesNotLeak(t *testing.T) {
	text := "#EXTINF:-1,Gone\nhttps://example.com/x.m3u8\nacestream://" + idA + "\n"
	if got := parseChannels(text); len(got) != 1 || got[0].Name != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseChannelsNothing(t *testing.T) {
	for _, text := range []string{"", "hello world", "#EXTM3U\n#EXTINF:-1,X\nhttp://a/b\n", "acestream://short"} {
		if got := parseChannels(text); got == nil || len(got) != 0 {
			t.Errorf("%q: got %#v, want an empty list", text, got)
		}
	}
}

func TestCleanLists(t *testing.T) {
	long := strings.Repeat("é", 200)
	got := cleanLists([]channelList{
		{Name: "  Fútbol \n  europeo ", Channels: []listChannel{
			{ID: "acestream://" + strings.ToUpper(idA), Name: " Uno  "},
			{ID: idA, Name: "twice"},
			{ID: "not an id", Name: "bad"},
			{ID: idB, Name: long},
		}},
		{Name: "   "},
	})
	want := []channelList{
		{Name: "Fútbol europeo", Channels: []listChannel{{ID: idA, Name: "Uno"}, {ID: idB, Name: strings.Repeat("é", maxNameRunes)}}},
		{Name: "List 2", Channels: []listChannel{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestListsSaveLoad(t *testing.T) {
	dir := t.TempDir()
	if got := loadLists(dir); len(got) != 0 {
		t.Fatalf("no file: got %+v", got)
	}
	ls := []channelList{{Name: "Sport", Channels: []listChannel{{ID: idA, Name: "Uno"}}}, {Name: "Empty", Channels: []listChannel{}}}
	if err := saveLists(dir, ls); err != nil {
		t.Fatal(err)
	}
	if got := loadLists(dir); !reflect.DeepEqual(got, ls) {
		t.Fatalf("got %+v\nwant %+v", got, ls)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
	os.WriteFile(filepath.Join(dir, listsFile), []byte("{broken"), 0o644)
	if got := loadLists(dir); len(got) != 0 {
		t.Errorf("broken file: got %+v", got)
	}
}

func TestListsReply(t *testing.T) {
	dir := t.TempDir()
	var parsed struct{ Channels []listChannel }
	json.Unmarshal([]byte(listsReply(dir, `{"parse":"Uno acestream://`+idA+`"}`)), &parsed)
	if len(parsed.Channels) != 1 || parsed.Channels[0] != (listChannel{ID: idA, Name: "Uno"}) {
		t.Fatalf("parse: %+v", parsed)
	}
	if r := listsReply(dir, `{"parse":"nothing here"}`); r != `{"channels":[]}` {
		t.Errorf("parse of nothing: %s", r)
	}

	var saved struct {
		Lists []channelList
		Error string
	}
	json.Unmarshal([]byte(listsReply(dir, `{"save":[{"name":"Sport","channels":[{"id":"`+strings.ToUpper(idA)+`","name":"Uno"}]}]}`)), &saved)
	want := []channelList{{Name: "Sport", Channels: []listChannel{{ID: idA, Name: "Uno"}}}}
	if saved.Error != "" || !reflect.DeepEqual(saved.Lists, want) {
		t.Fatalf("save: %+v", saved)
	}
	if got := loadLists(dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored: %+v", got)
	}
	// Deleting every list is a change like any other.
	if r := listsReply(dir, `{"save":[]}`); r != `{"lists":[]}` || len(loadLists(dir)) != 0 {
		t.Errorf("save of no lists: %s", r)
	}

	for _, bad := range []string{"", "{", "{}", `{"other":1}`} {
		if r := listsReply(dir, bad); !strings.Contains(r, `"error"`) {
			t.Errorf("%q: %s", bad, r)
		}
	}
}

// A list keeps the http(s) link it came from; anything else is dropped.
func TestCleanListsSource(t *testing.T) {
	got := cleanLists([]channelList{
		{Name: "A", Source: " https://example.com/a.m3u "},
		{Name: "B", Source: "javascript:alert(1)"},
		{Name: "C", Source: "ftp://example.com/c"},
	})
	if got[0].Source != "https://example.com/a.m3u" || got[1].Source != "" || got[2].Source != "" {
		t.Fatalf("got %+v", got)
	}
}

// group-title changes from entry to entry; a channel keeps its own.
func TestParseChannelsGroups(t *testing.T) {
	text := "#EXTM3U\n" +
		`#EXTINF:-1 group-title="Fútbol",Uno` + "\nacestream://" + idA + "\n" +
		`#EXTINF:-1 group-title="Cine",Dos` + "\nacestream://" + idB + "\n"
	got := parseChannels(text)
	if len(got) != 2 || got[0].Group != "Fútbol" || got[1].Group != "Cine" {
		t.Fatalf("got %+v", got)
	}
}

// An M3U's logos, guide ids and guide link are kept.
func TestParseListGuide(t *testing.T) {
	text := `#EXTM3U url-tvg="https://example.com/guide.xml.gz,https://example.com/other.xml"` + "\n" +
		`#EXTINF:-1 tvg-id="La1.es" tvg-logo="https://example.com/la1.png" group-title="TV",La 1` + "\nacestream://" + idA + "\n" +
		`#EXTINF:-1 tvg-logo="javascript:x",Dos` + "\nacestream://" + idB + "\n"
	ch, epg := parseList(text)
	if epg != "https://example.com/guide.xml.gz" {
		t.Errorf("epg %q", epg)
	}
	want := []listChannel{
		{ID: idA, Name: "La 1", Group: "TV", Logo: "https://example.com/la1.png", Tvg: "La1.es"},
		{ID: idB, Name: "Dos", Group: "TV"},
	}
	if !reflect.DeepEqual(ch, want) {
		t.Fatalf("got %+v", ch)
	}
	got := cleanLists([]channelList{{Name: "x", Epg: "ftp://no", Channels: []listChannel{{ID: idA, Logo: "data:image/png;base64,xx", Tvg: " La1.es "}}}})
	if got[0].Epg != "" || got[0].Channels[0].Logo != "" || got[0].Channels[0].Tvg != "La1.es" {
		t.Fatalf("clean: %+v", got)
	}
}

func TestCleanListsFav(t *testing.T) {
	id := strings.Repeat("a", 40)
	in := []channelList{
		{Name: "A", Channels: []listChannel{{ID: id}}},
		{Name: "Favs", Fav: true, Source: "https://example.com/x.m3u", Channels: []listChannel{{ID: id}}},
		{Name: "Second favs", Fav: true},
	}
	out := cleanLists(in)
	if len(out) != 3 || out[0].Name != "Favs" || !out[0].Fav || out[1].Name != "A" || out[2].Fav {
		t.Fatalf("lists = %+v", out)
	}
	if out[0].Source != "" {
		t.Errorf("favourites kept a link: %q", out[0].Source)
	}
}

func TestRawLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/a/b/blob/main/guide.xml.gz":           "https://raw.githubusercontent.com/a/b/main/guide.xml.gz",
		"https://github.com/a/b/blob/main/logos/La%201.png?raw=1": "https://raw.githubusercontent.com/a/b/main/logos/La%201.png",
		"https://www.github.com/a/b/raw/refs/heads/main/x.m3u":    "https://raw.githubusercontent.com/a/b/refs/heads/main/x.m3u",
		"https://github.com/a/b":                                  "https://github.com/a/b",
		"https://github.com/a/b/tree/main/logos":                  "https://github.com/a/b/tree/main/logos",
		"https://example.com/a/b/blob/main/x.png":                 "https://example.com/a/b/blob/main/x.png",
	} {
		if got := rawLink(in); got != want {
			t.Errorf("rawLink(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cleanSource(" https://github.com/a/b/blob/main/guide.xml "); got != "https://raw.githubusercontent.com/a/b/main/guide.xml" {
		t.Errorf("cleanSource kept the page link: %q", got)
	}
}

func TestGroupOrder(t *testing.T) {
	chs := []listChannel{{Group: "LIGA"}, {Group: "DAZN"}, {Group: "eurosport"}, {Group: "LIGA"},
		{Group: "Eurosport"}, {}, {Group: "Eurosport "}, {Group: "dazn"}}
	order, names := groupOrder(chs)
	if want := []int{0, 3, 1, 7, 2, 4, 6, 5}; !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
	if names["eurosport"] != "Eurosport" || names["dazn"] != "DAZN" || names["liga"] != "LIGA" || names[""] != "" {
		t.Errorf("names %v", names)
	}
}

func TestRawLinkIPFS(t *testing.T) {
	for in, want := range map[string]string{
		"https://k51abc.ipns.inbrowser.link/hashes.m3u":       "https://ipfs.filebase.io/ipns/k51abc/hashes.m3u",
		"https://bafyabc.ipfs.dweb.link/a/b.m3u?x=1":          "https://ipfs.filebase.io/ipfs/bafyabc/a/b.m3u?x=1",
		"https://inbrowser.link/ipns/k51abc/hashes.m3u":       "https://ipfs.filebase.io/ipns/k51abc/hashes.m3u",
		"https://ipfs.io/ipfs/bafyabc":                        "https://ipfs.filebase.io/ipfs/bafyabc",
		"https://en-wikipedia--on--ipfs-org.ipns.dweb.link/x": "https://ipfs.filebase.io/ipns/en.wikipedia-on-ipfs.org/x",
		"https://inbrowser.link/":                             "https://inbrowser.link/",
		"https://example.com/ipns/k51abc/hashes.m3u":          "https://example.com/ipns/k51abc/hashes.m3u",
	} {
		if got := rawLink(in); got != want {
			t.Errorf("rawLink(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFetchTextTriesGateways(t *testing.T) {
	serveLocally(t)
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	defer busy.Close()
	var path string
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Write([]byte("#EXTM3U\n"))
	}))
	defer good.Close()
	was := ipfsGateways
	ipfsGateways = []string{busy.URL, good.URL}
	defer func() { ipfsGateways = was }()
	text, err := fetchText("https://k51abc.ipns.inbrowser.link/hashes.m3u")
	if err != nil || text != "#EXTM3U\n" || path != "/ipns/k51abc/hashes.m3u" {
		t.Fatalf("got %q, %v from %q", text, err, path)
	}
	ipfsGateways = []string{busy.URL}
	if _, err := fetchText("https://k51abc.ipns.inbrowser.link/hashes.m3u"); err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("all gateways busy: %v", err)
	}
}

func TestFetchLogo(t *testing.T) {
	serveLocally(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/page.png" {
			w.Write([]byte("<!DOCTYPE html><html>"))
			return
		}
		w.Write([]byte("\x89PNG\r\n\x1a\n"))
	}))
	defer srv.Close()
	if b, err := FetchLogo(srv.URL + "/a.png"); err != nil || len(b) != 8 {
		t.Errorf("logo: %d bytes, %v", len(b), err)
	}
	if _, err := FetchLogo(srv.URL + "/page.png"); err == nil {
		t.Error("a web page taken for a logo")
	}
	if _, err := FetchLogo("javascript:x"); err == nil {
		t.Error("not a link, yet fetched")
	}
}
