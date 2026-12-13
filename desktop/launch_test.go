package main

import (
	"strings"
	"testing"
)

// fakeWindow is a launcher window that the test drives like a viewer would.
type fakeWindow struct {
	html   string
	h      launcherHandlers
	closed chan struct{}
	byApp  bool
	opened chan struct{}
}

func (f *fakeWindow) open(html string, h launcherHandlers) launcherWindow {
	f.html, f.h = html, h
	close(f.opened)
	return launcherWindow{close: func() { f.byApp = true; close(f.closed) }, closed: f.closed}
}

func newFakeWindow() *fakeWindow {
	return &fakeWindow{closed: make(chan struct{}), opened: make(chan struct{})}
}

func launchAsync(f *fakeWindow, links chan string) chan [2]any {
	launch := makeLaunch(f.open, func() launcherView { return launcherView{Version: "1.1.0"} }, func() {}, func() {}, func() {}, func(string) {}, func(string) {}, func(string) string { return "" }, func(string) string { return "{}" }, func(string) {})
	res := make(chan [2]any, 1)
	go func() {
		l, q := launch(links)
		res <- [2]any{l, q}
	}()
	<-f.opened
	return res
}

// Only the launcher page, which carries the token, reaches the app through
// call (the Windows bridge): another page in the web view gets nothing.
func TestBridgeCallNeedsTheToken(t *testing.T) {
	var got []string
	h := launcherHandlers{
		watch:     func(s string) string { got = append(got, "watch "+s); return "bad" },
		download:  func() { got = append(got, "download") },
		licenses:  func() {},
		source:    func() {},
		forget:    func(s string) { got = append(got, "forget "+s) },
		setVpn:    func(string) {},
		setEngine: func(string) string { return "" },
		lists:     func(s string) string { got = append(got, "lists "+s); return "{}" },
		setting:   func(string) {},
	}
	token := newBridgeToken()
	if len(token) != 32 || token == newBridgeToken() {
		t.Fatalf("token %q", token)
	}
	for _, bad := range []string{"", "nope", token[:31]} {
		if _, err := h.call(token, bad, "forget", "x"); err == nil {
			t.Fatalf("token %q taken", bad)
		}
	}
	if _, err := h.call("", "", "forget", "x"); err == nil {
		t.Fatal("no token taken")
	}
	if r, err := h.call(token, token, "watch", "x"); err != nil || r != "bad" {
		t.Fatalf("watch: %q %v", r, err)
	}
	if r, err := h.call(token, token, "lists", "{}"); err != nil || r != "{}" {
		t.Fatalf("lists: %q %v", r, err)
	}
	h.call(token, token, "download", "")
	if _, err := h.call(token, token, "nothing", ""); err == nil {
		t.Fatal("an unknown call was taken")
	}
	if strings.Join(got, ",") != "watch x,lists {},download" {
		t.Fatalf("calls %v", got)
	}
	page := tokenBridge(launcherHTML(launcherView{Version: "1.1.0"}), "_cpCall", token)
	head := page[strings.Index(page, "<head>"):strings.Index(page, "<meta")]
	for _, want := range []string{`const t = "` + token + `"`, "b = window._cpCall", `window.cpWatch = a => b(t, "watch"`, "window.cpSetting", "document.currentScript.remove()"} {
		if !strings.Contains(head, want) {
			t.Errorf("the bridge lacks %q, before the page's own scripts:\n%s", want, head)
		}
	}
	for _, fn := range bridgeCalls { // every call the page makes is bridged
		if name := "cp" + strings.ToUpper(fn[:1]) + fn[1:]; !strings.Contains(page[strings.Index(page, "<meta"):], name) {
			t.Errorf("the page never calls %s", name)
		}
	}
}

func TestLaunchWatchValidLink(t *testing.T) {
	f := newFakeWindow()
	res := launchAsync(f, nil)
	id := strings.Repeat("cd", 20)
	if msg := f.h.watch(id); msg != "" {
		t.Fatalf("valid id refused: %q", msg)
	}
	r := <-res
	if r[0] != id || r[1] != false || !f.byApp {
		t.Fatalf("got %v, window closed by app %v", r, f.byApp)
	}
}

func TestLaunchBadLinkKeepsWindow(t *testing.T) {
	f := newFakeWindow()
	res := launchAsync(f, nil)
	if msg := f.h.watch("nonsense"); msg == "" {
		t.Fatal("bad link accepted")
	}
	select {
	case r := <-res:
		t.Fatalf("launcher ended on a bad link: %v", r)
	default:
	}
	close(f.closed) // the viewer closes it
	if r := <-res; r[1] != true {
		t.Fatalf("closing the launcher did not quit: %v", r)
	}
}

func TestLaunchLinkArrivesWhileOpen(t *testing.T) {
	f := newFakeWindow()
	links := make(chan string, 1)
	res := launchAsync(f, links)
	links <- "acestream://e"
	r := <-res
	if r[0] != "acestream://e" || r[1] != false || !f.byApp {
		t.Fatalf("got %v, window closed by app %v", r, f.byApp)
	}
}

func TestLaunchPageHasVersion(t *testing.T) {
	f := newFakeWindow()
	launchAsync(f, nil)
	if !strings.Contains(f.html, "Version 1.1.0") {
		t.Fatal("launcher page without the version")
	}
	close(f.closed)
}

func TestLaunchWindowFailureIsNotQuit(t *testing.T) {
	open := func(string, launcherHandlers) launcherWindow {
		closed := make(chan struct{})
		close(closed)
		return launcherWindow{close: func() {}, closed: closed, failed: true}
	}
	launch := makeLaunch(open, func() launcherView { return launcherView{} }, func() {}, func() {}, func() {}, func(string) {}, func(string) {}, func(string) string { return "" }, func(string) string { return "{}" }, func(string) {})
	if link, quit := launch(nil); link != "" || quit {
		t.Fatalf("a window that never opened reads as %q quit=%v", link, quit)
	}
}

func TestLaunchPassesSetEngine(t *testing.T) {
	f := newFakeWindow()
	var got string
	launch := makeLaunch(f.open, func() launcherView { return launcherView{Version: "1.1.0"} }, func() {}, func() {}, func() {}, func(string) {}, func(string) {},
		func(mode string) string { got = mode; return txtEngineBusy }, func(string) string { return "{}" }, func(string) {})
	go launch(nil)
	<-f.opened
	if note := f.h.setEngine("on"); note != txtEngineBusy || got != "on" {
		t.Fatalf("note %q, mode %q", note, got)
	}
	close(f.closed)
}
