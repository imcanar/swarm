package mobile

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"canalpeer.com/core/ace"
)

// entry is one channel of the site's descriptor archive: a gzipped JSON
// object, {"items": [entry...], "next": seq}. The copy built into the app and
// the device's copy of the site's (all.json.gz) have the same format.
type entry struct {
	Seq  int64          `json:"seq"`
	CID  string         `json:"cid"`
	Desc ace.Descriptor `json:"d"`
}

// matches reports whether e answers for id, a content id or infohashPrefix
// and an infohash, with a descriptor that plays.
func (e *entry) matches(id string) bool {
	if ih, ok := strings.CutPrefix(id, infohashPrefix); ok {
		return hex.EncodeToString(e.Desc.InfoHash[:]) == ih && usable(e.Desc)
	}
	return e.CID == id && usable(e.Desc)
}

// eachEntry calls f with the JSON of each entry until it returns false,
// holding one at a time: whole, the archive takes over 100 MB. raw is reused
// between calls. After an error (a torn file) what f saw does not count.
func eachEntry(gz io.Reader, f func(raw []byte) bool) error {
	zr, err := gzip.NewReader(gz)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(zr)
	if t, err := dec.Token(); err != nil {
		return err
	} else if t != json.Delim('{') {
		return errors.New("archive: not an object")
	}
	var raw json.RawMessage
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		if key != "items" {
			if err := dec.Decode(&raw); err != nil {
				return err
			}
			continue
		}
		switch t, err := dec.Token(); {
		case err != nil:
			return err
		case t == nil: // no items at all
			continue
		case t != json.Delim('['):
			return errors.New("archive: items is not a list")
		}
		for dec.More() {
			if err := dec.Decode(&raw); err != nil {
				return err
			}
			if !f(raw) {
				return nil
			}
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

// checkArchive fails unless every entry reads.
func checkArchive(gz []byte) error {
	var bad error
	err := eachEntry(bytes.NewReader(gz), func(raw []byte) bool {
		var e entry
		bad = json.Unmarshal(raw, &e)
		return bad == nil
	})
	return errors.Join(err, bad)
}

// archiveIndex finds the channels of an archive. A movie's torrent stays in
// the archive: 160 movies are four fifths of its 25 MB.
type archiveIndex struct {
	descs   []ace.Descriptor // a movie's Torrent is empty but not nil
	byCID   map[[20]byte]int32
	byHash  map[[20]byte]int32
	lastSeq int64 // the newest entry, 0 for none
}

// buildIndex keeps the first usable entry of each id. The trackers and keys
// many channels repeat are kept once.
func buildIndex(gz io.Reader) (*archiveIndex, error) {
	ix := &archiveIndex{byCID: map[[20]byte]int32{}, byHash: map[[20]byte]int32{}}
	trackers, keys := map[string][]string{}, map[string][]byte{}
	err := eachEntry(gz, func(raw []byte) bool {
		var e entry
		json.Unmarshal(raw, &e) // a field of the wrong type is left empty: usable decides
		ix.lastSeq = max(ix.lastSeq, e.Seq)
		if !usable(e.Desc) {
			return true
		}
		n, used := int32(len(ix.descs)), false
		if cid, err := hex.DecodeString(e.CID); err == nil && len(cid) == 20 && hex.EncodeToString(cid) == e.CID {
			if _, dup := ix.byCID[[20]byte(cid)]; !dup {
				ix.byCID[[20]byte(cid)], used = n, true
			}
		}
		if _, dup := ix.byHash[e.Desc.InfoHash]; !dup {
			ix.byHash[e.Desc.InfoHash], used = n, true
		}
		if !used {
			return true
		}
		d := e.Desc
		if len(d.Torrent) > 0 {
			d = ace.Descriptor{Name: d.Name, Torrent: []byte{}}
		} else {
			list := strings.Join(d.Trackers, "\n")
			if _, ok := trackers[list]; !ok {
				trackers[list] = d.Trackers
			}
			if _, ok := keys[string(d.PubKey)]; !ok {
				keys[string(d.PubKey)] = d.PubKey
			}
			d.Trackers, d.PubKey, d.Torrent = trackers[list], keys[string(d.PubKey)], nil
		}
		ix.descs = append(ix.descs, d)
		return true
	})
	if err != nil {
		return nil, err
	}
	return ix, nil
}

func (ix *archiveIndex) find(id string) (ace.Descriptor, bool) {
	ids := ix.byCID
	if ih, ok := strings.CutPrefix(id, infohashPrefix); ok {
		id, ids = ih, ix.byHash
	}
	key, err := hex.DecodeString(id)
	if err != nil || len(key) != 20 {
		return ace.Descriptor{}, false
	}
	n, ok := ids[[20]byte(key)]
	if !ok {
		return ace.Descriptor{}, false
	}
	d := ix.descs[n]
	d.Trackers, d.PubKey = slices.Clone(d.Trackers), slices.Clone(d.PubKey) // shared with other channels
	return d, true
}

// indexIdle is how long an index nobody asks stays in memory: longer than the
// rounds that check a list's channels (lists.statusFresh) are apart.
const indexIdle = 10 * time.Minute

// archive is a copy of the site's archive with its index, built by the first
// lookup while the others wait for it, and again once the file changed.
type archive struct {
	path string // the device's copy
	gz   []byte // or a copy in memory, when path is ""

	mu    sync.Mutex
	index *archiveIndex // nil until a lookup needs it
	mod   time.Time     // of the file indexed
	size  int64
	idle  *time.Timer
}

var deviceCopies sync.Map // *archive by path: every chain shares one

func deviceCopy(path string) *archive {
	a, _ := deviceCopies.LoadOrStore(path, &archive{path: path})
	return a.(*archive)
}

func (a *archive) open() (io.ReadCloser, error) {
	if a.path == "" {
		return io.NopCloser(bytes.NewReader(a.gz)), nil
	}
	return os.Open(a.path)
}

// indexed returns the index of the archive as it is now; an empty one when it
// is missing or broken. a.mu is held.
func (a *archive) indexed() *archiveIndex {
	if a.path != "" {
		fi, err := os.Stat(a.path)
		if err != nil {
			a.index = nil
			return &archiveIndex{}
		}
		if fi.Size() != a.size || !fi.ModTime().Equal(a.mod) {
			a.index, a.size, a.mod = nil, fi.Size(), fi.ModTime()
		}
	}
	if a.index == nil {
		r, err := a.open()
		if err != nil {
			return &archiveIndex{}
		}
		defer r.Close()
		if a.index, err = buildIndex(r); err != nil {
			log.Print("descriptor archive: ", err)
			a.index = &archiveIndex{} // kept: a broken file is read once, not per channel
		}
	}
	if a.idle == nil {
		a.idle = time.AfterFunc(indexIdle, a.forget)
	} else {
		a.idle.Reset(indexIdle)
	}
	return a.index
}

// forget frees the index; the next lookup builds it again.
func (a *archive) forget() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.index = nil
	if a.idle != nil {
		a.idle.Stop() // it would keep a mirror's whole copy in memory
	}
}

// peek finds a channel, or tells that id is a movie: its Torrent is then
// empty but not nil, and only its name comes with it.
func (a *archive) peek(id string) (ace.Descriptor, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.indexed().find(id)
}

// find finds a channel or a movie. A movie's torrent is read from the archive,
// which takes as long as building the index: only to play it.
func (a *archive) find(id string) (ace.Descriptor, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.indexed().find(id)
	if !ok || d.Torrent == nil {
		return d, ok
	}
	r, err := a.open()
	if err != nil {
		return ace.Descriptor{}, false
	}
	defer r.Close()
	found := false
	err = eachEntry(r, func(raw []byte) bool {
		var e entry
		json.Unmarshal(raw, &e)
		if found = e.matches(id); found {
			d = e.Desc
		}
		return !found
	})
	if err != nil || !found {
		return ace.Descriptor{}, false
	}
	return d, true
}

// lastSeq is the newest entry, 0 when the archive does not read.
func (a *archive) lastSeq() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.indexed().lastSeq
}

// replace writes a new device's copy. Lookups go on with the old one
// meanwhile.
func (a *archive) replace(gz []byte) error {
	err := writeFile(a.path, gz)
	if err != nil {
		// Windows does not rename over a file being read: once more, with the
		// lookups waiting.
		a.mu.Lock()
		err = writeFile(a.path, gz)
		a.mu.Unlock()
	}
	a.forget()
	return err
}
