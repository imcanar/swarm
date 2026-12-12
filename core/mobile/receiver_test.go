package mobile

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeReceiver struct {
	mu    sync.Mutex
	plays []string
	stops int
}

func (f *fakeReceiver) Play(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plays = append(f.plays, id)
}

func (f *fakeReceiver) Stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
}

// calls snapshots what the receiver got; the handler runs on another goroutine.
func (f *fakeReceiver) calls() ([]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.plays...), f.stops
}

func listening(t *testing.T) (*fakeReceiver, string) {
	t.Helper()
	f := &fakeReceiver{}
	port, err := Listen(f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(StopListening)
	return f, fmt.Sprintf("http://127.0.0.1:%d", port)
}

func post(t *testing.T, url, body string) int {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestReceiverPlayNormalizesID(t *testing.T) {
	f, base := listening(t)
	if code := post(t, base+"/play", `{"id":"acestream://`+strings.ToUpper(testID)+`"}`); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if plays, _ := f.calls(); len(plays) != 1 || plays[0] != testID {
		t.Fatalf("plays %q, want [%s]", plays, testID)
	}
}

func TestReceiverRejectsBadRequests(t *testing.T) {
	f, base := listening(t)
	for _, body := range []string{`{"id":`, `{"id":"nope"}`, `{}`} {
		if code := post(t, base+"/play", body); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, code)
		}
	}
	if plays, _ := f.calls(); len(plays) != 0 {
		t.Fatalf("Play called with %q", plays)
	}
}

func TestReceiverStop(t *testing.T) {
	f, base := listening(t)
	if code := post(t, base+"/stop", ""); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if _, stops := f.calls(); stops != 1 {
		t.Fatalf("stops %d", stops)
	}
}

func TestReceiverRejectsOtherMethodsAndPaths(t *testing.T) {
	f, base := listening(t)
	resp, err := http.Get(base + "/play")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /play: status %d", resp.StatusCode)
	}
	if code := post(t, base+"/other", ""); code != http.StatusNotFound {
		t.Fatalf("POST /other: status %d", code)
	}
	if plays, stops := f.calls(); len(plays) != 0 || stops != 0 {
		t.Fatal("receiver called")
	}
}

func TestStopListeningCloses(t *testing.T) {
	_, base := listening(t)
	StopListening()
	c := &http.Client{Timeout: time.Second}
	if resp, err := c.Post(base+"/stop", "", nil); err == nil {
		resp.Body.Close()
		t.Fatal("still listening after StopListening")
	}
}

func TestReceiverServesThePhonePageAtItsURL(t *testing.T) {
	if ReceiverURL() != "" {
		t.Fatal("a URL while not listening")
	}
	_, base := listening(t)
	url := ReceiverURL()
	if url == "" {
		t.Skip("no network")
	}
	if _, port, _ := strings.Cut(base, "127.0.0.1"); !strings.HasSuffix(url, port+"/") || strings.Contains(url, "127.0.0.1") {
		t.Fatalf("url %q for %s", url, base)
	}
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"/play"`) {
		t.Fatalf("HTTP %d: %.80s", resp.StatusCode, b)
	}
	if png, err := QR(url); err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Fatalf("qr: %v", err)
	}
}

// send makes a raw request, as the apps and browsers do, and returns the status.
func send(t *testing.T, method, url, host string, header map[string]string, body string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestReceiverTakesTheSenders(t *testing.T) {
	f, base := listening(t)
	_, port, _ := strings.Cut(base, "127.0.0.1:")
	play := `{"id":"` + testID + `"}`
	asJSON := map[string]string{"Content-Type": "application/json"}
	for _, c := range []struct {
		name, host string
		header     map[string]string
	}{
		{"android", "192.168.1.20:" + port, asJSON},
		{"ios", "canalpeer", asJSON},
		{"page", "192.168.1.20:" + port, map[string]string{"Content-Type": "application/json", "Origin": "http://192.168.1.20:" + port}},
		{"mdns", "tv.local:" + port, map[string]string{"Content-Type": "application/json; charset=utf-8"}},
	} {
		if code := send(t, "POST", base+"/play", c.host, c.header, play); code != http.StatusOK {
			t.Errorf("%s: play status %d", c.name, code)
		}
		if code := send(t, "POST", base+"/stop", c.host, c.header, ""); code != http.StatusOK {
			t.Errorf("%s: stop status %d", c.name, code)
		}
	}
	if plays, stops := f.calls(); len(plays) != 4 || stops != 4 {
		t.Fatalf("plays %d, stops %d", len(plays), stops)
	}
}

func TestReceiverRefusesOtherPages(t *testing.T) {
	f, base := listening(t)
	play := `{"id":"` + testID + `"}`
	for _, c := range []struct {
		name, host string
		header     map[string]string
	}{
		{"simple cors post", "", map[string]string{"Content-Type": "text/plain", "Origin": "http://evil.example"}},
		{"no type", "", nil},
		{"form", "", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}},
		{"other origin", "", map[string]string{"Content-Type": "application/json", "Origin": "http://evil.example"}},
		{"rebound name", "evil.example", map[string]string{"Content-Type": "application/json"}},
		{"rebound name and origin", "evil.example:80", map[string]string{"Content-Type": "application/json", "Origin": "http://evil.example:80"}},
	} {
		for _, path := range []string{"/play", "/stop"} {
			if code := send(t, "POST", base+path, c.host, c.header, play); code < 400 {
				t.Errorf("%s %s: status %d", c.name, path, code)
			}
		}
	}
	if code := send(t, "GET", base+"/", "evil.example", nil, ""); code != http.StatusForbidden {
		t.Errorf("page for a rebound name: status %d", code)
	}
	if plays, stops := f.calls(); len(plays) != 0 || stops != 0 {
		t.Fatalf("receiver called: plays %q, stops %d", plays, stops)
	}
}
