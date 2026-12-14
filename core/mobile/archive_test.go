package mobile

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"canalpeer.com/core/ace"
)

// inventedArchive has the shape of the site's archive: live channels sharing
// a few tracker lists, and some movies, whose torrents are most of its bytes.
func inventedArchive(tb testing.TB, channels, movies, torrentBytes int) (gzipped []byte, live, movie string) {
	tb.Helper()
	r := rand.New(rand.NewSource(1))
	cid := func(n int) string { return fmt.Sprintf("%040x", n+1) }
	var b batch
	for i := range channels + movies {
		e := entry{Seq: int64(i + 1), CID: cid(i)}
		if i%(channels/max(movies, 1)+1) == 0 && movies > 0 {
			e.Desc = ace.Descriptor{Name: fmt.Sprintf("Movie %d", i), Trackers: []string{"udp://m:1/announce"}, Torrent: make([]byte, torrentBytes)}
			r.Read(e.Desc.Torrent)
			movie = e.CID
		} else {
			e.Desc = ace.Descriptor{Name: fmt.Sprintf("Invented channel %d", i), PieceLength: 1 << 20, ChunkLength: 16384, Bitrate: 400000, PubKey: make([]byte, 96)}
			r.Read(e.Desc.InfoHash[:])
			r.Read(e.Desc.PubKey)
			for j := range 8 {
				e.Desc.Trackers = append(e.Desc.Trackers, fmt.Sprintf("udp://tracker%d-%d.example.org:2710/announce", i%190, j))
			}
			live = e.CID
		}
		b.Items = append(b.Items, e)
		b.Next = e.Seq
	}
	return gz(tb, b), live, movie
}

func testChannel(name string, hash byte) ace.Descriptor {
	return ace.Descriptor{Name: name, InfoHash: [20]byte{hash}, Trackers: []string{"udp://t:1/announce"}, PieceLength: 16384, ChunkLength: 16384}
}

func TestIndexFollowsTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "descriptors", "all.json.gz")
	rc := resolveChain{cacheDir: dir, builtIn: &archive{gz: gz(t, batch{Items: []entry{{Seq: 1, CID: testID, Desc: testChannel("built-in", 1)}}})}}
	name := func() string { d, _ := rc.fromCopies(testID); return d.Name }
	if n := name(); n != "built-in" {
		t.Fatalf("without a device copy: %q", n)
	}
	put := func(name string, hash byte) {
		t.Helper()
		if err := deviceCopy(path).replace(gz(t, batch{Items: []entry{{Seq: 2, CID: testID, Desc: testChannel(name, hash)}}})); err != nil {
			t.Fatal(err)
		}
	}
	put("one", 2)
	if n := name(); n != "one" {
		t.Fatalf("the device copy goes first: %q", n)
	}
	// Same size and, on a coarse clock, the same time.
	fi, _ := os.Stat(path)
	put("two", 3)
	os.Chtimes(path, fi.ModTime(), fi.ModTime())
	if n := name(); n != "two" {
		t.Fatalf("after a new copy: %q", n)
	}
	if _, ok := rc.fromCopies(infohashPrefix + hex.EncodeToString(append([]byte{2}, make([]byte, 19)...))); ok {
		t.Fatal("an infohash of the old copy still answers")
	}
	// Another process may replace it too.
	writeFile(path, gz(t, batch{Items: []entry{{Seq: 3, CID: testID, Desc: testChannel("three", 4)}}}))
	if n := name(); n != "three" {
		t.Fatalf("after the file changed: %q", n)
	}
	// A torn file is a miss, also for what came before the tear.
	all, _, _ := inventedArchive(t, 50, 0, 0)
	writeFile(path, all[:len(all)/2])
	if _, ok := deviceCopy(path).find(fmt.Sprintf("%040x", 1)); ok {
		t.Fatal("a torn file answered")
	}
	if n := name(); n != "built-in" {
		t.Fatalf("with a torn device copy: %q", n)
	}
	os.Remove(path)
	if n := name(); n != "built-in" {
		t.Fatalf("with the device copy gone: %q", n)
	}
}

func TestFirstUsableEntryWins(t *testing.T) {
	bad := testChannel("bad", 1)
	bad.PieceLength = 0
	movie := ace.Descriptor{Name: "Movie", Trackers: []string{"udp://m:1/announce"}, Torrent: []byte("d4:infoe")}
	a := &archive{gz: gz(t, batch{Items: []entry{
		{Seq: 9, CID: testID, Desc: bad},
		{Seq: 2, CID: testID, Desc: testChannel("first", 1)},
		{Seq: 3, CID: testID, Desc: testChannel("second", 1)},
		{Seq: 4, CID: otherID, Desc: movie},
	}})}
	for _, id := range []string{testID, infohashPrefix + "01" + strings.Repeat("00", 19)} {
		if d, ok := a.find(id); !ok || !reflect.DeepEqual(d, testChannel("first", 1)) {
			t.Errorf("%s: %+v %v", id, d, ok)
		}
	}
	if n := a.lastSeq(); n != 9 {
		t.Errorf("lastSeq = %d", n)
	}
	if d, ok := a.find(otherID); !ok || !reflect.DeepEqual(d, movie) {
		t.Errorf("movie: %+v %v", d, ok)
	}
	// Probing only needs to know it is a movie: no network, no peers.
	rc := resolveChain{builtIn: a, probing: true}
	got := probe(context.Background(), rc.resolve, nil, []string{otherID})
	if d, err := rc.resolve(context.Background(), otherID); err != nil || d.Torrent == nil || got[otherID] != -1 {
		t.Errorf("probing a movie: %+v %v %v", d, err, got)
	}
	// What a caller does with its descriptor stays with it.
	d, _ := a.find(testID)
	d.Trackers[0] = "changed"
	if d, _ := a.find(testID); d.Trackers[0] == "changed" {
		t.Error("callers share the index's trackers")
	}
}

// Run with -race: lookups at once, while the file is replaced under them and
// the index dropped.
func TestConcurrentLookups(t *testing.T) {
	all, live, movie := inventedArchive(t, 300, 10, 1000)
	dir := t.TempDir()
	a := deviceCopy(filepath.Join(dir, "descriptors", "all.json.gz"))
	if err := a.replace(all); err != nil {
		t.Fatal(err)
	}
	rc := resolveChain{cacheDir: dir}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if d, ok := rc.fromCopies(live); !ok || len(d.Trackers) != 8 {
					t.Errorf("live: %+v %v", d, ok)
				}
				if _, ok := rc.fromCopies(strings.Repeat("ab", 20)); ok {
					t.Error("found a channel that is not there")
				}
			}
			if d, ok := rc.fromCopies(movie); !ok || len(d.Torrent) != 1000 {
				t.Errorf("movie: %d bytes %v", len(d.Torrent), ok)
			}
		}()
	}
	for range 5 {
		// Windows may refuse while a lookup reads: the old copy stays.
		if err := a.replace(all); err != nil && runtime.GOOS != "windows" {
			t.Error(err)
		}
		a.forget()
	}
	wg.Wait()
}

// Many lookups at once build one index.
func TestIndexBuiltOnce(t *testing.T) {
	all, live, _ := inventedArchive(t, 300, 0, 0)
	a := &archive{gz: all}
	var wg sync.WaitGroup
	seen := make([]*archiveIndex, 16)
	for i := range seen {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.peek(live)
			a.mu.Lock()
			seen[i] = a.index
			a.mu.Unlock()
		}()
	}
	wg.Wait()
	for _, ix := range seen {
		if ix == nil || ix != seen[0] {
			t.Fatal("more than one index was built")
		}
	}
}

func TestMirrorCopyIsIndexed(t *testing.T) {
	m := mirror(t, gz(t, batch{Items: []entry{{Seq: 1, CID: testID, Desc: testChannel("one", 1)}}}))
	rc := resolveChain{mirrors: []string{m.URL}, mirrorKey: testKey, client: m.Client(), hedge: time.Minute, site: "http://127.0.0.1:1",
		direct: func(context.Context, string) (ace.Descriptor, error) { return ace.Descriptor{}, errors.New("blocked") }}
	if d, err := rc.resolve(context.Background(), testID); err != nil || d.Name != "one" {
		t.Fatalf("%+v %v", d, err)
	}
	a, err := rc.mirrorCopy(context.Background(), m.URL)
	if err != nil || a.index == nil {
		t.Fatalf("no index kept: %v", err)
	}
}

// The signal check asks the network once an hour about a channel nobody knows;
// playing it always asks.
func TestProbingRemembersTheUnknown(t *testing.T) {
	ih := infohashPrefix + strings.Repeat("cd", 20)
	forget := func() {
		unknowns.Lock()
		defer unknowns.Unlock()
		clear(unknowns.at)
	}
	forget()
	t.Cleanup(forget)
	var asked, down atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if down.Load() != 0 {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		http.NotFound(w, r)
	}))
	defer site.Close()
	rc := resolveChain{cacheDir: t.TempDir(), site: site.URL, client: site.Client(), probing: true,
		direct: func(context.Context, string) (ace.Descriptor, error) { return ace.Descriptor{}, errors.New("blocked") }}
	ctx := context.Background()
	resolve := func(rc resolveChain, want int32) {
		t.Helper()
		if _, err := rc.resolve(ctx, otherID); err == nil {
			t.Fatal("found")
		}
		if n := asked.Swap(0); n != want {
			t.Fatalf("the site was asked %d times, want %d", n, want)
		}
	}
	// The network failing is no answer.
	down.Store(1)
	resolve(rc, 1)
	down.Store(0)
	resolve(rc, 1)
	resolve(rc, 0)
	playing := rc
	playing.probing = false
	resolve(playing, 1)
	// An hour later.
	unknowns.Lock()
	unknowns.at[otherID] = time.Now().Add(-unknownFor - time.Second)
	unknowns.Unlock()
	resolve(rc, 1)
	// A copy that learns the channel answers at once.
	if err := deviceCopy(filepath.Join(rc.cacheDir, "descriptors", "all.json.gz")).replace(gz(t, batch{Items: []entry{{Seq: 1, CID: otherID, Desc: testChannel("new", 1)}}})); err != nil {
		t.Fatal(err)
	}
	if d, err := rc.resolve(ctx, otherID); err != nil || d.Name != "new" {
		t.Fatalf("once a copy has it: %+v %v", d, err)
	}

	// An infohash is only looked for in the mirrors: one that fails is no answer.
	rc.mirrors, rc.mirrorKey = []string{site.URL + "/mirror"}, testKey
	rc.resolve(ctx, ih)
	if unknowns.has(ih) {
		t.Fatal("remembered after the mirror failed")
	}
	rc.mirrors = []string{mirror(t, gz(t, batch{Items: []entry{{Seq: 1, CID: testID, Desc: testChannel("one", 1)}}})).URL}
	if _, err := rc.resolve(ctx, ih); !errors.Is(err, ace.ErrNotFound) || !unknowns.has(ih) {
		t.Fatalf("not remembered: %v", err)
	}
}

// BenchmarkArchive measures an archive of the site's size (December 2026):
// building the index, looking up with it, and the memory it holds.
func BenchmarkArchive(b *testing.B) {
	all, live, movie := inventedArchive(b, 4700, 160, 96000)
	dir := b.TempDir()
	path := filepath.Join(dir, "descriptors", "all.json.gz")
	if err := writeFile(path, all); err != nil {
		b.Fatal(err)
	}
	a, rc := deviceCopy(path), resolveChain{cacheDir: dir}
	b.Run("build", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			a.forget()
			a.peek(live)
		}
		heap := func() float64 {
			var m runtime.MemStats
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&m)
			return float64(m.HeapAlloc)
		}
		with := heap()
		a.forget()
		b.ReportMetric(with-heap(), "held-B")
	})
	for _, c := range []struct{ name, id string }{{"live", live}, {"miss", strings.Repeat("ab", 20)}, {"movie", movie}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rc.fromCopies(c.id)
			}
		})
	}
}
