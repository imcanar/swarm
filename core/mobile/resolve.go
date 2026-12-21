package mobile

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"canalpeer.com/core/ace"
	"canalpeer.com/core/internal/atomicfile"
)

// builtInDescriptors is the site's archive as of the build: make snapshot
// writes descriptors.snapshot.json.gz, which git ignores. A build without it
// carries the empty descriptors.json.gz, the only one in the repo.
var builtInDescriptors = func() *archive {
	b, err := builtInFS.ReadFile("descriptors.snapshot.json.gz")
	if err != nil {
		b, _ = builtInFS.ReadFile("descriptors.json.gz")
	}
	return &archive{gz: b}
}()

//go:embed descriptors*.json.gz
var builtInFS embed.FS

// siteURL resolves content ids for the apps. During matches the operators
// block the AceStream resolver hosts, the official engine's too (measured
// 2026-10-24); trackers and peers stay reachable, and so does this site.
const siteURL = "https://canalpeer.com"

// siteMirrors hold copies of the site's archive where blocking canalpeer.com
// does not reach: GitHub publishes them hourly, sealed with mirrorKey.
var siteMirrors = []string{"https://raw.githubusercontent.com/pineda89/canalpeer/mirror/data.bin"}

// mirrorKey seals the mirrors' copy (AES-256-GCM). It is no secret from anyone
// who takes the app apart; it only keeps channel names out of plain sight on
// a public repo. .github/workflows/mirror.yml seals with the same value.
var mirrorKey, _ = hex.DecodeString("36955e9a54acb12ea0cffc4ee62b7ea4faab580afd226e0c5d9032ed0f4d6246")

// mirrorMagic starts a sealed copy: magic, 12-byte nonce, GCM ciphertext.
const mirrorMagic = "CPM1"

// openMirror unseals a mirror's copy into the gzipped batch.
func openMirror(key, sealed []byte) ([]byte, error) {
	if len(sealed) < len(mirrorMagic)+12 || string(sealed[:len(mirrorMagic)]) != mirrorMagic {
		return nil, errors.New("mirror: not a sealed copy")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	rest := sealed[len(mirrorMagic):]
	return gcm.Open(nil, rest[:12], rest[12:], nil)
}

// resolveChain finds a descriptor among the channels this device resolved,
// then in its copy of the site's archive, then in the one built into the app,
// then on the site, then on the AceStream hosts. A content id's descriptor
// never changes, so whatever is found is kept for good.
type resolveChain struct {
	cacheDir  string   // "" keeps nothing
	builtIn   *archive // shipped inside the app; nil for none
	probing   bool     // only to check its signal: no movie's torrent (archive.peek), no network for an id in unknowns
	site      string
	mirrors   []string      // copies of the site's archive (siteMirrors), read when the site is not
	mirrorKey []byte        // unseals them
	hedge     time.Duration // how long the AceStream hosts wait for the others; 0 = 2 s
	client    *http.Client
	direct    func(context.Context, string) (ace.Descriptor, error)
}

func (rc resolveChain) resolve(ctx context.Context, id string) (ace.Descriptor, error) {
	// No resolver takes an infohash: only the copies of the site's archive
	// know it. Not cached on its own either, so sync never reports it.
	if strings.HasPrefix(id, infohashPrefix) {
		if d, ok := rc.fromCopies(id); ok {
			return d, nil
		}
		notFound := fmt.Errorf("%w: %s is not in the channel archive", ace.ErrNotFound, id)
		if rc.probing && unknowns.has(id) {
			return ace.Descriptor{}, notFound
		}
		for _, m := range rc.mirrors {
			d, err := rc.fromMirror(ctx, m, id)
			if err == nil {
				return d, nil
			}
			if rc.probing && errors.Is(err, errNotListed) {
				unknowns.add(id)
			}
		}
		return ace.Descriptor{}, notFound
	}
	// Movies live apart: sync reports every live channel the site lacks, and the
	// site has no use for movies.
	path, moviePath, knownPath := "", "", ""
	if rc.cacheDir != "" {
		path = filepath.Join(rc.cacheDir, "descriptors", id+".json")
		moviePath = filepath.Join(rc.cacheDir, "descriptors", "movies", id+".json")
		// Played before and found in the archive, so not to be reported: found
		// again without decoding it, which takes a TV a while.
		knownPath = filepath.Join(rc.cacheDir, "descriptors", "known", id+".json")
		for _, p := range []string{path, moviePath, knownPath} {
			if b, err := os.ReadFile(p); err == nil {
				var d ace.Descriptor
				if json.Unmarshal(b, &d) == nil && usable(d) {
					return d, nil
				}
			}
		}
	}
	if d, ok := rc.fromCopies(id); ok {
		if !rc.probing && knownPath != "" {
			keep(knownPath, d)
		}
		return d, nil
	}
	if rc.probing && unknowns.has(id) {
		return ace.Descriptor{}, ace.ErrNotFound
	}
	d, err := rc.race(ctx, id)
	if rc.probing && errors.Is(err, ace.ErrNotFound) {
		unknowns.add(id)
	}
	if err == nil && path != "" {
		if d.Torrent != nil {
			path = moviePath
		}
		keep(path, d)
	}
	return d, err
}

// unknownFor is how long the signal check takes "no such channel" for an
// answer: lists carry dead links, and it comes back to each every few minutes.
// Playing one always asks, and so does the check once a copy knows it.
const unknownFor = time.Hour

// unknowns are the ids nobody knew, not the ones that failed on the network.
var unknowns = unknownIDs{at: map[string]time.Time{}}

type unknownIDs struct {
	sync.Mutex
	at map[string]time.Time
}

func (u *unknownIDs) add(id string) {
	u.Lock()
	defer u.Unlock()
	u.at[id] = time.Now()
}

func (u *unknownIDs) has(id string) bool {
	u.Lock()
	defer u.Unlock()
	at, ok := u.at[id]
	if ok && time.Since(at) > unknownFor {
		delete(u.at, id)
		return false
	}
	return ok
}

// viaHosts asks the AceStream hosts alone, through d: the retry through WARP
// when the whole chain failed on the network. What it finds is kept like the
// rest; sync reports it to the site on a later start.
func (rc resolveChain) viaHosts(ctx context.Context, d ace.Dialer, id string) (ace.Descriptor, error) {
	desc, err := ace.NewResolver(d).Resolve(ctx, id)
	if err == nil && rc.cacheDir != "" {
		dir := filepath.Join(rc.cacheDir, "descriptors")
		if desc.Torrent != nil {
			dir = filepath.Join(dir, "movies")
		}
		keep(filepath.Join(dir, id+".json"), desc)
	}
	return desc, err
}

// race asks the site and every mirror at once and takes the first answer: a
// blocked one must cost nothing. The AceStream hosts join after the hedge, or
// as soon as the others have all failed; they are blocked during matches and
// are not ours to hammer.
func (rc resolveChain) race(ctx context.Context, id string) (ace.Descriptor, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		d      ace.Descriptor
		err    error
		direct bool
	}
	results := make(chan result, len(rc.mirrors)+2)
	pending := 0
	launch := func(direct bool, f func() (ace.Descriptor, error)) {
		pending++
		go func() {
			d, err := f()
			results <- result{d, err, direct}
		}()
	}
	var siteErr error
	launch(false, func() (ace.Descriptor, error) {
		d, err := rc.fromSite(ctx, id)
		siteErr = err // read only after this result arrives
		return d, err
	})
	for _, m := range rc.mirrors {
		launch(false, func() (ace.Descriptor, error) { return rc.fromMirror(ctx, m, id) })
	}
	hedge := rc.hedge
	if hedge == 0 {
		hedge = 2 * time.Second
	}
	timer := time.NewTimer(hedge)
	defer timer.Stop()
	asked := false
	askDirect := func() {
		if !asked {
			asked = true
			launch(true, func() (ace.Descriptor, error) { return rc.direct(ctx, id) })
		}
	}
	var lastErr error
	for pending > 0 || !asked {
		if pending == 0 {
			askDirect()
		}
		select {
		case <-ctx.Done():
			return ace.Descriptor{}, ctx.Err()
		case <-timer.C:
			askDirect()
		case r := <-results:
			pending--
			if r.err == nil {
				if r.direct && r.d.Torrent == nil {
					go rc.report(context.WithoutCancel(ctx), id)
				}
				return r.d, nil
			}
			lastErr = r.err
		}
	}
	// The site knows every live channel the service has seen: a blocked host
	// must not turn its "no such channel" into "no network".
	if errors.Is(siteErr, ace.ErrNotFound) {
		return ace.Descriptor{}, siteErr
	}
	return ace.Descriptor{}, lastErr
}

// fromMirror looks a channel up in a mirror's copy of the site's archive.
func (rc resolveChain) fromMirror(ctx context.Context, url, id string) (ace.Descriptor, error) {
	a, err := rc.mirrorCopy(ctx, url)
	if err != nil {
		return ace.Descriptor{}, err
	}
	if d, ok := a.find(id); ok {
		return d, nil
	}
	return ace.Descriptor{}, fmt.Errorf("mirror: %s %w", id, errNotListed)
}

var errNotListed = errors.New("not listed")

// mirrorTTL is how long a mirror's copy answers the lookups after the one
// that downloaded it: while the site is blocked every channel the device does
// not know is a miss, and probing a list misses 8 at a time. The mirrors are
// published hourly. One gzipped copy per mirror, a few MB.
const mirrorTTL = 5 * time.Minute

var mirrorCopies = struct {
	sync.Mutex
	m map[string]*mirrorFetch // by URL
}{m: map[string]*mirrorFetch{}}

// mirrorFetch is one download of a mirror's copy; copy and err are set before
// done closes.
type mirrorFetch struct {
	done chan struct{}
	copy *archive
	err  error
}

// mirrorCopy is fetchMirror shared: callers at the same time wait for one
// download, and a good copy is kept mirrorTTL. A failure is not kept.
func (rc resolveChain) mirrorCopy(ctx context.Context, url string) (*archive, error) {
	mirrorCopies.Lock()
	f := mirrorCopies.m[url]
	if f == nil {
		f = &mirrorFetch{done: make(chan struct{})}
		mirrorCopies.m[url] = f
		go func() {
			// Not the first caller's to cancel: the others wait for it too.
			// fetchMirror bounds it.
			f.copy, f.err = rc.fetchMirror(context.WithoutCancel(ctx), url)
			close(f.done)
			keepFor := mirrorTTL
			if f.err != nil {
				keepFor = 0
			}
			time.AfterFunc(keepFor, func() {
				mirrorCopies.Lock()
				defer mirrorCopies.Unlock()
				if mirrorCopies.m[url] == f {
					delete(mirrorCopies.m, url)
				}
				if f.copy != nil {
					f.copy.forget()
				}
			})
		}()
	}
	mirrorCopies.Unlock()
	select {
	case <-f.done:
		return f.copy, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// fetchMirror downloads a mirror's archive: the gzipped batch, served as is.
func (rc resolveChain) fetchMirror(ctx context.Context, url string) (*archive, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := rc.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mirror: HTTP %d", resp.StatusCode)
	}
	sealed, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("mirror: %w", err)
	}
	body, err := openMirror(rc.mirrorKey, sealed)
	if err != nil {
		return nil, fmt.Errorf("mirror: %w", err)
	}
	if err := checkArchive(body); err != nil {
		return nil, fmt.Errorf("mirror: %w", err)
	}
	return &archive{gz: body}, nil
}

func (rc resolveChain) fromSite(ctx context.Context, id string) (ace.Descriptor, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rc.site+"/api/descriptor/"+id, nil)
	if err != nil {
		return ace.Descriptor{}, err
	}
	resp, err := rc.client.Do(req)
	if err != nil {
		return ace.Descriptor{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ace.Descriptor{}, ace.ErrNotFound
	default:
		return ace.Descriptor{}, fmt.Errorf("site: HTTP %d", resp.StatusCode)
	}
	var d ace.Descriptor
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d); err != nil {
		return ace.Descriptor{}, fmt.Errorf("site: %w", err)
	}
	if !usable(d) {
		return ace.Descriptor{}, errors.New("site: unusable descriptor")
	}
	return d, nil
}

// usable reports whether a descriptor read from JSON can be played: a movie's
// torrent, or a live channel that passes ace's own check. Whatever fails it
// is treated as not found there.
func usable(d ace.Descriptor) bool {
	return len(d.Torrent) > 0 || d.Check() == nil
}

// keep writes the descriptor where resolve looks first; failing only costs a
// lookup next time.
func keep(path string, d ace.Descriptor) {
	b, _ := json.Marshal(d)
	writeFile(path, b)
}

// fromCopies looks a channel up in the device's copy of the site's archive,
// then in the one built into the app.
func (rc resolveChain) fromCopies(id string) (ace.Descriptor, bool) {
	var copies []*archive
	if rc.cacheDir != "" {
		copies = append(copies, deviceCopy(filepath.Join(rc.cacheDir, "descriptors", "all.json.gz")))
	}
	if rc.builtIn != nil {
		copies = append(copies, rc.builtIn)
	}
	for _, a := range copies {
		look := a.find
		if rc.probing {
			look = a.peek
		}
		if d, ok := look(id); ok {
			return d, true
		}
	}
	return ace.Descriptor{}, false
}

// report asks the site to resolve a channel this device found without it, so
// the site's archive (and every app built later) gets it too. It fails while
// the site is blocked; sync tries again on the next start.
func (rc resolveChain) report(ctx context.Context, id string) error {
	_, err := rc.fromSite(ctx, id)
	return err
}

var syncing sync.Mutex

// sync replaces the device's copy of the site's archive when it changed
// (ETag), then reports every channel this device keeps that the site lacks.
// Any step may fail while the site is blocked; the next start tries again.
func (rc resolveChain) sync(ctx context.Context) error {
	if rc.cacheDir == "" || !syncing.TryLock() {
		return nil
	}
	defer syncing.Unlock()
	dir := filepath.Join(rc.cacheDir, "descriptors")
	allPath, tagPath := filepath.Join(dir, "all.json.gz"), filepath.Join(dir, "all.etag")
	if err := rc.syncSite(ctx, allPath, tagPath); err != nil {
		// The site is down or blocked: a mirror may still bring new channels.
		// Reporting needs the site, so that waits for the next start.
		rc.syncMirrors(ctx, allPath)
		return err
	}

	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		id := strings.TrimSuffix(filepath.Base(f), ".json")
		// The index the lookups share: reading the archive takes a TV seconds.
		if _, known := deviceCopy(allPath).peek(id); known {
			continue
		}
		if err := rc.report(ctx, id); err != nil && !errors.Is(err, ace.ErrNotFound) {
			return fmt.Errorf("report %s: %w", id, err)
		}
	}
	synced.Store(rc.cacheDir, time.Now())
	return nil
}

// fileStamp tells a file from any later one at the same path; "" if there is none.
func fileStamp(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d %d", fi.Size(), fi.ModTime().UnixNano())
}

// copyReads reports whether the device's copy is whole. Reading its 25 MB
// takes a TV seconds, so a copy that was is remembered (all.ok) by its stamp.
func copyReads(allPath, okPath string) bool {
	stamp := fileStamp(allPath)
	if stamp == "" {
		return false
	}
	if ok, err := os.ReadFile(okPath); err == nil && string(ok) == stamp {
		return true
	}
	all, err := os.ReadFile(allPath)
	if err != nil || checkArchive(all) != nil {
		return false
	}
	writeFile(okPath, []byte(stamp))
	return true
}

// syncSite refreshes the device's copy from the site, by ETag.
func (rc resolveChain) syncSite(ctx context.Context, allPath, tagPath string) error {
	okPath := filepath.Join(filepath.Dir(allPath), "all.ok")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rc.site+"/api/descriptors", nil)
	if err != nil {
		return err
	}
	// Set by hand, so the transport leaves the body gzipped: it is kept as is.
	req.Header.Set("Accept-Encoding", "gzip")
	// Only for a copy that reads: a torn one must be downloaded again, not
	// kept by a 304.
	if tag, err := os.ReadFile(tagPath); err == nil && len(tag) > 0 {
		if copyReads(allPath, okPath) {
			req.Header.Set("If-None-Match", string(tag))
		}
	}
	resp, err := rc.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
	case http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		if err != nil {
			return fmt.Errorf("sync: %w", err)
		}
		if resp.Header.Get("Content-Encoding") != "gzip" {
			return errors.New("sync: archive not gzipped")
		}
		if err := checkArchive(body); err != nil {
			return fmt.Errorf("sync: %w", err)
		}
		if err := deviceCopy(allPath).replace(body); err != nil {
			return err
		}
		writeFile(okPath, []byte(fileStamp(allPath)))
		writeFile(tagPath, []byte(resp.Header.Get("ETag")))
	default:
		return fmt.Errorf("sync: HTTP %d", resp.StatusCode)
	}
	return nil
}

// syncMirrors takes the newest mirror copy that is ahead of the device's: a
// mirror that lags must never roll it back.
func (rc resolveChain) syncMirrors(ctx context.Context, allPath string) {
	have := deviceCopy(allPath)
	best, bestSeq := (*archive)(nil), have.lastSeq()
	for _, m := range rc.mirrors {
		a, err := rc.mirrorCopy(ctx, m)
		if err != nil {
			log.Print("descriptor mirror: ", err)
			continue
		}
		if n := a.lastSeq(); n > bestSeq {
			best, bestSeq = a, n
		}
	}
	if best != nil {
		have.replace(best.gz)
	}
}

// writeFile replaces path whole: a temporary file of its own (writers run at
// once: sync, and resolves keeping what they found), renamed over it.
func writeFile(path string, b []byte) error {
	os.MkdirAll(filepath.Dir(path), 0o700)
	return atomicfile.Write(path, filepath.Base(path)+".*.tmp", b)
}
