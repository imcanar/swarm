package main

import (
	"bytes"
	"canalpeer.com/core/lists"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "golang.org/x/image/webp"
)

// Channel logos for the player's channel panel. mpv draws a picture over the
// video only from raw pixels (overlay-add), so each logo is downloaded once,
// fitted into a square of logoPx and stored premultiplied BGRA in logos/ in
// the data dir. The launcher shows logos itself, from their links, and asks
// the app for those it cannot load (logosReply).

const (
	logoPx       = 56
	logoMaxBytes = 2 << 20
	logoWorkers  = 4
	// logoMaxPixels bounds a logo's size before it is decoded: a small file
	// can declare a picture of gigapixels, and decoding it would take
	// gigabytes. Channel lists are anyone's.
	logoMaxPixels = 4096 * 4096
	// logoRetry is how long a logo that failed for a reason that may pass (no
	// network, a busy server) waits before it is asked again.
	logoRetry = 5 * time.Minute
)

var logoClient = guideClient

var logos = struct {
	sync.Mutex
	busy map[string]bool // being downloaded
	// failed is when each logo that could not be had may be tried again: the
	// zero time for one that is no picture this app reads (never this run).
	failed  map[string]time.Time
	queue   chan logoJob
	changed int // grows with each logo stored: the player re-sends its panel
}{busy: map[string]bool{}, failed: map[string]time.Time{}}

type logoJob struct{ dir, link, path string }

func logoPath(dir, link string) string {
	sum := sha1.Sum([]byte(link))
	return filepath.Join(dir, "logos", fmt.Sprintf("%s-%d.bgra", hex.EncodeToString(sum[:8]), logoPx))
}

// storedLogo is the stored picture for link, or "" when there is none.
func storedLogo(dir, link string) string {
	if link == "" {
		return ""
	}
	path := logoPath(dir, link)
	if fi, err := os.Stat(path); err != nil || fi.Size() != logoPx*logoPx*4 {
		return ""
	}
	return path
}

// logoFile is the stored picture for link, or "" while it is not there yet
// (it is then fetched apart) or cannot be.
func logoFile(dir, link string) string {
	if link == "" {
		return ""
	}
	if path := storedLogo(dir, link); path != "" {
		return path
	}
	path := logoPath(dir, link)
	logos.Lock()
	defer logos.Unlock()
	if logos.busy[link] || failedNow(link, time.Now()) {
		return ""
	}
	if logos.queue == nil {
		logos.queue = make(chan logoJob, 4096)
		for range logoWorkers {
			go logoWorker()
		}
	}
	select {
	case logos.queue <- logoJob{dir, link, path}:
		logos.busy[link] = true
	default: // a full queue: asked again with the next panel
	}
	return ""
}

func logoVersion() int {
	logos.Lock()
	defer logos.Unlock()
	return logos.changed
}

func logoWorker() {
	for j := range logos.queue {
		err := storeLogo(j.link, j.path)
		logos.Lock()
		delete(logos.busy, j.link)
		if err != nil {
			var again time.Time // never, for a logo that is no picture
			var t transientError
			if errors.As(err, &t) {
				again = time.Now().Add(logoRetry)
			}
			logos.failed[j.link] = again
		} else {
			delete(logos.failed, j.link)
			logos.changed++
		}
		logos.Unlock()
		if err != nil {
			log.Print("logo: ", err)
		}
	}
}

// transientError is a failure that may pass: the logo is asked again later.
type transientError struct{ error }

func (e transientError) Unwrap() error { return e.error }

// failedNow tells whether link failed and may not be tried yet. Callers hold logos.
func failedNow(link string, now time.Time) bool {
	again, ok := logos.failed[link]
	return ok && (again.IsZero() || now.Before(again))
}

// logoLink is where a logo is downloaded from (lists.LogoLink).
func logoLink(link string) string { return lists.LogoLink(link) }

func storeLogo(link, path string) error {
	req, err := http.NewRequest(http.MethodGet, logoLink(link), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent())
	req.Header.Set("Accept", "image/*")
	c := *logoClient
	c.Timeout = 20 * time.Second
	resp, err := c.Do(req)
	if err != nil {
		return transientError{err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("%s answered %q", link, resp.Status)
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout {
			return transientError{err}
		}
		return err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, logoMaxBytes))
	if err != nil {
		return transientError{fmt.Errorf("%s: %v", link, err)}
	}
	img, err := decodeLogo(b)
	if err != nil {
		return fmt.Errorf("%s: %v", link, err)
	}
	pix := fitBGRA(img, logoPx)
	if pix == nil {
		return errors.New(link + ": an empty picture")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, pix, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// decodeLogo reads a picture, refusing one too big to hold in memory before
// its pixels are read.
func decodeLogo(b []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > logoMaxPixels {
		return nil, fmt.Errorf("a picture of %d×%d", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, err
}

// fitBGRA scales img to fit a px × px square, centred on transparency, as
// premultiplied BGRA rows: every output pixel averages the source pixels it
// covers, so a big logo shrinks without jagged edges.
func fitBGRA(img image.Image, px int) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	scale := float64(px) / float64(max(w, h))
	dw, dh := max(1, int(float64(w)*scale+0.5)), max(1, int(float64(h)*scale+0.5))
	ox, oy := (px-dw)/2, (px-dh)/2
	out := make([]byte, px*px*4)
	for y := 0; y < dh; y++ {
		sy0, sy1 := y*h/dh, max((y+1)*h/dh, y*h/dh+1)
		for x := 0; x < dw; x++ {
			sx0, sx1 := x*w/dw, max((x+1)*w/dw, x*w/dw+1)
			var r, g, bl, a, n uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					cr, cg, cb, ca := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA() // premultiplied, 16 bits
					r, g, bl, a, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca), n+1
				}
			}
			i := ((oy+y)*px + ox + x) * 4
			out[i], out[i+1], out[i+2], out[i+3] = byte(bl/n>>8), byte(g/n>>8), byte(r/n>>8), byte(a/n>>8)
		}
	}
	return out
}

// logoFailed tells whether link was tried and could not be had: not a
// picture this run, or not reachable for a while.
func logoFailed(link string) bool {
	logos.Lock()
	defer logos.Unlock()
	return failedNow(link, time.Now())
}

const logoAskMax = 300

// logoPNGs keeps the data: links already made, by stored file.
var logoPNGs = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

// logosReply answers the launcher's ask for the logos it could not load:
// {"logos": {link: "data:image/png;base64,..." or "" when it is no picture},
// "pending": true while some are being downloaded (those are left out).
func logosReply(dir string, links []string) map[string]any {
	got, pending := map[string]string{}, false
	for i, link := range links {
		if i >= logoAskMax {
			break
		}
		link = cleanSource(link)
		if link == "" {
			continue
		}
		path := logoFile(dir, link)
		switch {
		case path != "":
			got[links[i]] = logoPNG(path)
		case logoFailed(link):
			got[links[i]] = ""
		default:
			pending = true
		}
	}
	return map[string]any{"logos": got, "pending": pending}
}

// logoPNG is a stored logo (premultiplied BGRA) as a data: link to a PNG.
func logoPNG(path string) string {
	logoPNGs.Lock()
	defer logoPNGs.Unlock()
	if d, ok := logoPNGs.m[path]; ok {
		return d
	}
	pix, err := os.ReadFile(path)
	if err != nil || len(pix) != logoPx*logoPx*4 {
		return ""
	}
	img := image.NewNRGBA(image.Rect(0, 0, logoPx, logoPx))
	for i := 0; i < len(pix); i += 4 {
		b, g, r, a := pix[i], pix[i+1], pix[i+2], pix[i+3]
		if a > 0 && a < 255 { // back from premultiplied
			r, g, b = byte(int(r)*255/int(a)), byte(int(g)*255/int(a)), byte(int(b)*255/int(a))
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = r, g, b, a
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return ""
	}
	d := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	logoPNGs.m[path] = d
	return d
}
