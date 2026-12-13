package lists

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestListsReplyFetch(t *testing.T) {
	serveLocally(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "#EXTM3U\n#EXTINF:-1,Uno\nacestream://"+idA+"\n")
	}))
	defer srv.Close()
	poll := func(link string) map[string]any {
		var r map[string]any
		json.Unmarshal([]byte(listsReply(t.TempDir(), `{"fetch":"`+link+`"}`)), &r)
		ticket, ok := r["ticket"]
		if !ok {
			return r
		}
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			r = nil
			json.Unmarshal([]byte(listsReply("", fmt.Sprintf(`{"poll":%v}`, ticket))), &r)
			if r["pending"] == nil {
				return r
			}
		}
		t.Fatal("the download never finished")
		return nil
	}
	if r := poll(srv.URL + "/mi-lista_buena.m3u"); fmt.Sprint(r["channels"]) != fmt.Sprintf("[map[id:%s name:Uno]]", idA) ||
		r["name"] != "mi lista buena" {
		t.Errorf("list: %v", r)
	}
	if r := poll(srv.URL + "/missing"); !strings.Contains(fmt.Sprint(r["error"]), "404") {
		t.Errorf("missing: %v", r)
	}
	if r := poll("ftp://example.com/x"); r["error"] == nil {
		t.Errorf("ftp accepted: %v", r)
	}
}

func TestListName(t *testing.T) {
	for _, c := range []struct{ text, link, want string }{
		{"#EXTM3U\n#PLAYLIST: Deportes  varios\n", "https://example.com/x.m3u", "Deportes varios"},
		{"#EXTM3U\n", "https://example.com/user/repo/main/lista-amigos", "lista amigos"},
		{"#EXTM3U\n", "https://example.com/Mi%20Lista.M3U8", "Mi Lista"},
		{"#EXTM3U\n", "https://example.com/", "example.com"},
	} {
		u, _ := url.Parse(c.link)
		if got := listName(c.text, u); got != c.want {
			t.Errorf("%s: got %q, want %q", c.link, got, c.want)
		}
	}
}
