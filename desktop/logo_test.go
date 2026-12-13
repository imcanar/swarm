package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"canalpeer.com/core/route"
)

// serveLocally lets the logo client reach the test servers, on loopback, for
// one test: it refuses this device otherwise (route.NoLocalHTTPClient).
func serveLocally(t *testing.T) {
	was := logoClient
	logoClient = route.HTTPClient(20 * time.Second)
	t.Cleanup(func() { logoClient = was })
}

// A wide red logo fits the square in its middle, the rest transparent.
func TestFitBGRA(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			img.Set(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	pix := fitBGRA(img, 56)
	if len(pix) != 56*56*4 {
		t.Fatalf("%d bytes", len(pix))
	}
	at := func(x, y int) []byte { i := (y*56 + x) * 4; return pix[i : i+4] }
	if c := at(28, 28); c[0] != 0 || c[1] != 0 || c[2] != 255 || c[3] != 255 {
		t.Errorf("middle %v, want opaque red in BGRA", c)
	}
	if c := at(28, 2); c[3] != 0 {
		t.Errorf("top %v, want transparent", c)
	}
}

func TestLogoFileDownloadsOnce(t *testing.T) {
	serveLocally(t)
	var buf bytes.Buffer
	png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 10, 10)))
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/bad.png" {
			w.Write([]byte("not a picture"))
			return
		}
		w.Write(buf.Bytes())
	}))
	defer srv.Close()
	dir := t.TempDir()
	if logoFile(dir, srv.URL+"/a.png") != "" {
		t.Fatal("a logo was there before its download")
	}
	logoFile(dir, srv.URL+"/bad.png")
	deadline := time.Now().Add(5 * time.Second)
	var path string
	for path == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		path = logoFile(dir, srv.URL+"/a.png")
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != logoPx*logoPx*4 {
		t.Fatalf("stored %q: %v", path, err)
	}
	time.Sleep(100 * time.Millisecond)
	logoFile(dir, srv.URL+"/bad.png") // failed: not asked again
	logoFile(dir, srv.URL+"/a.png")
	if n := hits.Load(); n != 2 {
		t.Errorf("%d downloads, want 2", n)
	}
}

func TestLogoLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://upload.wikimedia.org/wikipedia/commons/a/ab/La_1_logo.svg": "https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/La_1_logo.svg/250px-La_1_logo.svg.png",
		"https://upload.wikimedia.org/wikipedia/commons/a/ab/La_1_logo.png": "https://upload.wikimedia.org/wikipedia/commons/a/ab/La_1_logo.png",
		"https://github.com/a/b/blob/main/x.png":                            "https://raw.githubusercontent.com/a/b/main/x.png",
		"https://example.com/x.svg":                                         "https://example.com/x.svg",
	} {
		if got := logoLink(in); got != want {
			t.Errorf("logoLink(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLogosReply(t *testing.T) {
	serveLocally(t)
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad.png" {
			w.Write([]byte("<html>not a picture</html>"))
			return
		}
		w.Write(buf.Bytes())
	}))
	defer srv.Close()
	dir := t.TempDir()
	good, bad := srv.URL+"/good.png", srv.URL+"/bad.png"
	var got map[string]string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r := logosReply(dir, []string{good, bad})
		got = r["logos"].(map[string]string)
		if !r["pending"].(bool) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got[bad] != "" || len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(got[good], prefix) {
		t.Fatalf("good logo: %.40q", got[good])
	}
	b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(got[good], prefix))
	back, err := png.Decode(bytes.NewReader(b))
	if err != nil || back.Bounds().Dx() != logoPx {
		t.Fatalf("decoded %v, %v", back.Bounds(), err)
	}
	if c := back.At(logoPx/2, logoPx/2).(color.NRGBA); c.R < 195 || c.R > 205 || c.A < 195 {
		t.Errorf("centre %v, want about 200", c)
	}
}
