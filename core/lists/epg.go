package lists

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"canalpeer.com/core/internal/atomicfile"
	"canalpeer.com/core/route"
)

// The programme guide (EPG): a list may name an XMLTV file (its url-tvg).
// The app downloads it apart from any window, keeps what is on from an hour
// ago to 30 hours ahead, and stores that in epg/ in the data dir, so a guide
// is downloaded again only when it is 6 hours old. Channels are matched by
// their tvg-id, else by their name against the guide's channel names.

const (
	guideMaxAge     = 6 * time.Hour
	guideRetryAfter = 10 * time.Minute // after a failed download
	guideBehind     = time.Hour
	guideAhead      = 30 * time.Hour
	guideMaxBytes   = 300 << 20 // compressed or not
	guideMaxProgs   = 400_000
)

// guideClient, like the list and logo clients, never connects to this
// device: the link comes from the list (route.NoLocalHTTPClient).
var guideClient = route.NoLocalHTTPClient(4 * time.Minute)

// programme is one show: Unix seconds, and its title.
type programme struct {
	Start int64  `json:"s"`
	Stop  int64  `json:"e"`
	Title string `json:"t"`
}

// guide is what is kept of one XMLTV file.
type guide struct {
	Fetched int64                  `json:"fetched"`
	Names   map[string]string      `json:"names"` // a channel's name or id, as nameKey makes it -> its id
	Progs   map[string][]programme `json:"progs"` // by channel id, lower case, in time order
	// What the file had, kept or not, to tell why a list finds nothing in it.
	Chans int   `json:"chans,omitempty"` // <channel> elements
	Total int   `json:"total,omitempty"` // <programme> elements with a start
	First int64 `json:"first,omitempty"` // the earliest start
	Last  int64 `json:"last,omitempty"`  // the latest end
}

// onNow is what a channel shows now and next.
type onNow struct {
	Title     string `json:"t"`
	Start     int64  `json:"s"`
	Stop      int64  `json:"e"`
	Next      string `json:"n,omitempty"`
	NextStart int64  `json:"ns,omitempty"`
}

// at is what ch shows at t (Unix seconds), nil when the guide does not know.
func (g *guide) at(tvg, name string, t int64) *onNow {
	if g == nil {
		return nil
	}
	ps, _ := g.progs(tvg, name)
	return showAt(ps, t)
}

// showAt is what is on at t among a channel's shows, nil for none.
func showAt(ps []programme, t int64) *onNow {
	i := sort.Search(len(ps), func(i int) bool { return ps[i].Stop > t })
	if i == len(ps) || ps[i].Start > t {
		return nil
	}
	n := &onNow{Title: ps[i].Title, Start: ps[i].Start, Stop: ps[i].Stop}
	if i+1 < len(ps) {
		n.Next, n.NextStart = ps[i+1].Title, ps[i+1].Start
	}
	return n
}

// progs is a channel's shows, and whether the guide names it, shows or not.
func (g *guide) progs(tvg, name string) (ps []programme, known bool) {
	if tvg != "" {
		if ps, ok := g.Progs[strings.ToLower(tvg)]; ok {
			return ps, true
		}
		if id, ok := g.Names[nameKey(tvg)]; ok {
			return g.Progs[id], true
		}
	}
	if id, ok := g.Names[nameKey(name)]; ok && name != "" {
		return g.Progs[id], true
	}
	return nil, false
}

// qualityWords say how a channel is sent, not which it is.
var qualityWords = map[string]bool{"hd": true, "fhd": true, "uhd": true, "sd": true, "4k": true, "1080p": true,
	"720p": true, "1080": true, "720": true, "hevc": true, "h265": true, "multiaudio": true, "multi": true}

// nameKey makes "La 1 HD", "LA1 (1080p)" and "la1.es" the same key: no
// accents, case, brackets, quality words or a country ending.
func nameKey(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '(', '[', '{':
			depth++
			continue
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		b.WriteRune(r)
	}
	s = b.String()
	if i := strings.LastIndexByte(s, '.'); i > 0 && len(s)-i <= 4 && !strings.ContainsAny(s[i+1:], " 0123456789") {
		s = s[:i] // la1.es -> la1
	}
	b.Reset()
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '+' }) {
		if qualityWords[w] {
			continue
		}
		for _, r := range w {
			b.WriteRune(unaccent(r))
		}
	}
	return b.String()
}

func unaccent(r rune) rune {
	if i := strings.IndexRune("áàäâãéèëêíìïîóòöôõúùüûñç", r); i >= 0 {
		return []rune("aaaaaeeeeiiiiooooouuuunc")[len([]rune("áàäâãéèëêíìïîóòöôõúùüûñç"[:i]))]
	}
	return r
}

// guides holds the guides in use, by link.
var guides = struct {
	sync.Mutex
	m       map[string]*guideState
	changed int // grows each time a guide arrives: the player re-sends its panel
}{m: map[string]*guideState{}}

type guideState struct {
	g       *guide
	loading bool
	err     string
	tried   time.Time
}

// guideFor is the guide at link as it is now: nil while it is first read or
// downloaded (pending), with the error of the last download if it failed.
// It never waits: whatever is missing or old is fetched apart.
func guideFor(dir, link string) (g *guide, pending bool, errText string) {
	if link == "" {
		return nil, false, ""
	}
	guides.Lock()
	defer guides.Unlock()
	st := guides.m[link]
	if st == nil {
		st = &guideState{}
		guides.m[link] = st
	}
	fresh := st.g != nil && time.Since(time.Unix(st.g.Fetched, 0)) < guideMaxAge
	if !fresh && !st.loading && (st.err == "" || time.Since(st.tried) > guideRetryAfter) {
		st.loading, st.tried = true, time.Now()
		go loadGuide(dir, link, st.g == nil)
	}
	return st.g, st.g == nil && st.loading, st.err
}

// guideVersion changes whenever a guide arrives.
func guideVersion() int {
	guides.Lock()
	defer guides.Unlock()
	return guides.changed
}

// loadGuide reads the stored copy (first) and downloads a new one if that is
// missing or old.
func loadGuide(dir, link string, readStored bool) {
	path := guidePath(dir, link)
	var g *guide
	if readStored {
		g = readGuide(path)
		if g != nil {
			setGuide(link, g, "", time.Since(time.Unix(g.Fetched, 0)) >= guideMaxAge)
		}
	}
	if g != nil && time.Since(time.Unix(g.Fetched, 0)) < guideMaxAge {
		guides.Lock()
		guides.m[link].loading = false
		guides.Unlock()
		return
	}
	fresh, err := downloadGuide(link, time.Now())
	if err != nil {
		log.Print("epg: ", err)
		setGuide(link, nil, err.Error(), false)
		return
	}
	if err := writeGuide(path, fresh); err != nil {
		log.Print("epg: ", err)
	}
	setGuide(link, fresh, "", false)
}

func setGuide(link string, g *guide, errText string, stillLoading bool) {
	guides.Lock()
	defer guides.Unlock()
	st := guides.m[link]
	if g != nil {
		st.g = g
		guides.changed++
	}
	st.err, st.loading = errText, stillLoading
}

func guidePath(dir, link string) string {
	sum := sha1.Sum([]byte(link))
	return filepath.Join(dir, "epg", hex.EncodeToString(sum[:8])+".json.gz")
}

func readGuide(path string) *guide {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil
	}
	var g guide
	if json.NewDecoder(z).Decode(&g) != nil || g.Progs == nil {
		return nil
	}
	if g.Chans == 0 && g.Total == 0 {
		return nil // stored before the counts were: downloaded again
	}
	return &g
}

func writeGuide(path string, g *guide) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	err = json.NewEncoder(z).Encode(g)
	if cerr := z.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	return atomicfile.Commit(f, path)
}

// errLFS is a Git LFS pointer read in place of the file it stands for.
var errLFS = errors.New("the guide link gives a Git LFS pointer, not the guide file")

// downloadGuide fetches and reads an XMLTV file, gzipped, zipped or not.
func downloadGuide(link string, now time.Time) (*guide, error) {
	link = rawLink(link)
	g, err := fetchGuide(link, now)
	// GitHub keeps big files (guides often are) in Git LFS: its raw link
	// gives a small pointer, and the file is served from its media host.
	if errors.Is(err, errLFS) && strings.HasPrefix(link, rawGitHub) {
		g, err = fetchGuide(mediaGitHub+"media/"+strings.TrimPrefix(link, rawGitHub), now)
	}
	return g, err
}

const (
	rawGitHub   = "https://raw.githubusercontent.com/"
	mediaGitHub = "https://media.githubusercontent.com/"
)

func fetchGuide(link string, now time.Time) (*guide, error) {
	req, err := http.NewRequest(http.MethodGet, link, nil)
	if err != nil {
		return nil, errors.New("the guide link cannot be opened")
	}
	req.Header.Set("User-Agent", userAgent())
	resp, err := guideClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the guide could not be downloaded: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the guide link answered %q", resp.Status)
	}
	return readXMLTV(io.LimitReader(resp.Body, guideMaxBytes), now)
}

// userAgent names the app to the sites it downloads from; some (Wikimedia's)
// refuse a request that does not say who makes it.
func userAgent() string {
	v := Version
	if p := setVersion.Load(); p != nil {
		v = *p
	}
	return "Swarm/" + v + " (+https://github.com/imcanar/swarm)"
}

// Version is the app's, for the User-Agent of what the lists download. It is
// read unguarded: set it before any download starts, or call SetVersion.
var Version = "0.0.0"

var setVersion atomic.Pointer[string]

// SetVersion sets the version the downloads name, safely while they run.
func SetVersion(v string) { setVersion.Store(&v) }

// notGuide says what a file that is not an XMLTV guide is, from its first
// bytes, for the viewer to tell the list's author.
func notGuide(head []byte) error {
	s := strings.TrimLeft(string(head), "\ufeff \t\r\n")
	switch {
	case isHTML(head):
		return errors.New("the guide link opens a web page, not the guide file")
	case strings.HasPrefix(s, "version https://git-lfs"):
		return errLFS
	case strings.HasPrefix(s, "\xfd7zXZ"):
		return errors.New("the guide is compressed with xz, which is not read")
	case strings.HasPrefix(s, "BZh"):
		return errors.New("the guide is compressed with bzip2, which is not read")
	case strings.HasPrefix(s, "{") || strings.HasPrefix(s, "["):
		return errors.New("the guide link gives JSON, not an XMLTV guide")
	case s == "":
		return errors.New("the guide link gives an empty file")
	}
	// The first characters, printable, for the message.
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "?") {
		if b.Len() >= 40 {
			b.WriteString("…")
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	return fmt.Errorf("the guide link is not an XMLTV guide (it begins %q)", strings.TrimSpace(b.String()))
}

// readZippedGuide reads the guide inside a zip file: the first entry named
// .xml (or .xml.gz), else the biggest.
func readZippedGuide(r io.Reader, now time.Time) (*guide, error) {
	ra, size, done, err := spoolZip(r)
	if err != nil {
		return nil, err
	}
	defer done()
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return nil, errors.New("the guide is not a valid zip file")
	}
	var pick *zip.File
	for _, f := range zr.File {
		name := strings.ToLower(f.Name)
		if strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".xml.gz") {
			pick = f
			break
		}
		if !f.FileInfo().IsDir() && (pick == nil || f.UncompressedSize64 > pick.UncompressedSize64) {
			pick = f
		}
	}
	if pick == nil {
		return nil, errors.New("the guide's zip file is empty")
	}
	rc, err := pick.Open()
	if err != nil {
		return nil, errors.New("the guide is not a valid zip file")
	}
	defer rc.Close()
	return readXMLTV(io.LimitReader(rc, guideMaxBytes), now)
}

// zipMaxMemory bounds a zipped guide held in memory, where no temporary file
// can be had (Go's temporary directory may not exist on Android).
const zipMaxMemory = 50 << 20

// spoolZip holds a zip, which is read from its end, in a temporary file, up
// to guideMaxBytes; done removes it.
func spoolZip(r io.Reader) (ra io.ReaderAt, size int64, done func(), err error) {
	r = io.LimitReader(r, guideMaxBytes)
	if f, ferr := os.CreateTemp("", "guide-*.zip"); ferr == nil {
		done = func() { f.Close(); os.Remove(f.Name()) }
		if size, err = io.Copy(f, r); err != nil {
			done()
			return nil, 0, nil, fmt.Errorf("the guide could not be downloaded: %v", err)
		}
		return f, size, done, nil
	}
	b, err := io.ReadAll(io.LimitReader(r, zipMaxMemory+1))
	if err != nil {
		return nil, 0, nil, fmt.Errorf("the guide could not be downloaded: %v", err)
	}
	if len(b) > zipMaxMemory {
		return nil, 0, nil, errors.New("the guide's zip file is too big")
	}
	return bytes.NewReader(b), int64(len(b)), func() {}, nil
}

// isHTML tells a web page from its first bytes.
func isHTML(head []byte) bool {
	s := strings.ToLower(strings.TrimLeft(string(head), "\ufeff \t\r\n"))
	return strings.HasPrefix(s, "<!doctype html") || strings.HasPrefix(s, "<html")
}

// readXMLTV keeps the channel names and the shows around now from an XMLTV
// document, gzipped or not.
func readXMLTV(r io.Reader, now time.Time) (*guide, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		z, err := gzip.NewReader(br)
		if err != nil {
			return nil, errors.New("the guide is not a valid gzip file")
		}
		defer z.Close()
		br = bufio.NewReaderSize(io.LimitReader(z, guideMaxBytes), 64<<10)
	}
	head, _ := br.Peek(512)
	if strings.HasPrefix(string(head), "PK\x03\x04") {
		return readZippedGuide(br, now)
	}
	// A web page about the guide (GitHub's, a host's) instead of the file.
	if isHTML(head) {
		return nil, notGuide(head)
	}
	head = append([]byte(nil), head...) // Peek's bytes change as the reader goes on
	d := xml.NewDecoder(br)
	d.Strict = false
	raw := true // d reads br itself, a byte at a time
	d.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		switch strings.ToLower(label) {
		case "utf-8", "utf8", "":
			return in, nil
		case "iso-8859-1", "latin1", "latin-1", "iso8859-1", "windows-1252", "cp1252", "iso-8859-15":
			raw = false
			return latin1Reader{bufio.NewReader(in)}, nil
		}
		return nil, fmt.Errorf("the guide is in %s, which is not read", label)
	}
	from, to := now.Add(-guideBehind).Unix(), now.Add(guideAhead).Unix()
	g := &guide{Fetched: now.Unix(), Names: map[string]string{}, Progs: map[string][]programme{}}
	count := 0
	var chanID string  // inside <channel id="...">
	var cur *programme // inside a <programme> worth keeping
	var curChan string // its channel
	var field string   // "display-name" or "title": the text being read
	var text strings.Builder
	// sawTV: an XMLTV element was met. The root is <tv>, but a guide made by
	// hand may call it otherwise, or write the names in capitals.
	sawTV, root, gen := false, "", "" // gen: the root's generator-info-name
	for {
		// A guide is mostly synopses nobody reads here: past them without
		// decoding. Once a show was met no error is told, so its line, which
		// this leaves uncounted, does not matter.
		if raw && field == "" && g.Total > 0 {
			skipText(br)
		}
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if !sawTV {
				if root == "" && !bytes.HasPrefix(bytes.TrimLeft(head, "\ufeff \t\r\n"), []byte("<")) {
					return nil, notGuide(head)
				}
				return nil, fmt.Errorf("the guide's XML could not be read: %v", err)
			}
			if g.Chans == 0 && g.Total == 0 { // broken at its start: nothing to keep
				return nil, fmt.Errorf("the guide's XML could not be read: %v", err)
			}
			break // a cut-off file: keep what was read
		}
		switch t := tok.(type) {
		case xml.StartElement:
			t.Name.Local = strings.ToLower(t.Name.Local)
			if root == "" {
				root, gen = t.Name.Local, attrOf(t, "generator-info-name")
			}
			switch t.Name.Local {
			case "channel", "programme":
				sawTV = true
			}
			switch t.Name.Local {
			case "tv":
				sawTV = true
			case "channel":
				chanID = attrOf(t, "id")
				if chanID != "" {
					g.Chans++
					g.Names[nameKey(chanID)] = strings.ToLower(chanID)
				}
			case "display-name":
				if chanID != "" {
					field = "display-name"
					text.Reset()
				}
			case "programme":
				start, okS := xmltvTime(attrOf(t, "start"))
				stop, okE := xmltvTime(attrOf(t, "stop"))
				curChan = strings.ToLower(attrOf(t, "channel"))
				cur = nil
				if okS {
					g.Total++
					end := start
					if okE {
						end = stop
					}
					if g.First == 0 || start < g.First {
						g.First = start
					}
					g.Last = max(g.Last, end)
				}
				if okS && curChan != "" && start < to && count < guideMaxProgs {
					if !okE {
						stop = start // set from the next show below
					}
					if stop > from || !okE {
						cur = &programme{Start: start, Stop: stop}
					}
				}
			case "title":
				if cur != nil && cur.Title == "" {
					field = "title"
					text.Reset()
				}
			}
		case xml.CharData:
			if field != "" {
				text.Write(t)
			}
		case xml.EndElement:
			switch strings.ToLower(t.Name.Local) {
			case "display-name":
				if field == "display-name" {
					if k := nameKey(text.String()); k != "" {
						if _, taken := g.Names[k]; !taken {
							g.Names[k] = strings.ToLower(chanID)
						}
					}
				}
				field = ""
			case "channel":
				chanID = ""
			case "title":
				if field == "title" && cur != nil {
					cur.Title = cleanName(text.String())
				}
				field = ""
			case "programme":
				if cur != nil && cur.Title != "" {
					g.Progs[curChan] = append(g.Progs[curChan], *cur)
					count++
				}
				cur = nil
			}
		}
	}
	// Channels but no shows, and no <tv>: not a guide. Most often the
	// settings of WebGrab+Plus, the program that makes guides (<site>).
	if g.Total == 0 && root != "" && root != "tv" {
		if root == "site" || strings.Contains(strings.ToLower(gen), "webgrab") {
			return nil, errors.New("the guide link gives a WebGrab+Plus settings file, not a guide")
		}
		return nil, fmt.Errorf("the guide's XML has no programmes (it begins with <%s>)", root)
	}
	if !sawTV {
		return nil, notGuide(head)
	}
	for id, ps := range g.Progs {
		sort.Slice(ps, func(i, j int) bool { return ps[i].Start < ps[j].Start })
		kept := ps[:0]
		for i, p := range ps {
			if p.Stop <= p.Start { // no stop given: it lasts until the next show
				if i+1 < len(ps) {
					p.Stop = ps[i+1].Start
				} else {
					p.Stop = p.Start + 3600
				}
			}
			if p.Stop > from {
				kept = append(kept, p)
			}
		}
		g.Progs[id] = kept
	}
	return g, nil
}

// skipText moves br to the next tag.
func skipText(br *bufio.Reader) {
	for {
		b, err := br.Peek(max(1, br.Buffered()))
		if i := bytes.IndexByte(b, '<'); i >= 0 {
			br.Discard(i)
			return
		}
		br.Discard(len(b))
		if err != nil {
			return
		}
	}
}

func attrOf(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if strings.EqualFold(a.Name.Local, name) { // some guides write them in capitals
			return a.Value
		}
	}
	return ""
}

// xmltvTime reads "20261208210000 +0100" (the zone may be missing: UTC).
func xmltvTime(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"20060102150405 -0700", "20060102150405-0700", "20060102150405"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix(), true
		}
	}
	if len(s) >= 14 {
		if t, err := time.Parse("20060102150405", s[:14]); err == nil {
			return t.Unix(), true
		}
	}
	return 0, false
}

// latin1Reader turns ISO-8859-1 bytes into UTF-8.
type latin1Reader struct{ r *bufio.Reader }

func (l latin1Reader) Read(p []byte) (int, error) {
	n := 0
	for n+2 <= len(p) {
		c, err := l.r.ReadByte()
		if err != nil {
			if n > 0 {
				return n, nil
			}
			return 0, err
		}
		if c < 0x80 {
			p[n] = c
			n++
		} else {
			p[n], p[n+1] = 0xc0|c>>6, 0x80|c&0x3f
			n += 2
		}
	}
	return n, nil
}

// guideReply answers an app's {"guide": ...}: what each of its channels
// shows now, in the same order (null where the guide does not know).
func guideReply(dir, link string, channels []listChannel) map[string]any {
	g, pending, errText := guideFor(dir, link)
	switch {
	case pending:
		return map[string]any{"pending": true}
	case g == nil && errText != "":
		return map[string]any{"error": errText}
	case g == nil:
		return map[string]any{"now": make([]*onNow, len(channels))}
	}
	now := time.Now().Unix()
	out := make([]*onNow, len(channels))
	known, shows := 0, 0
	for i, c := range channels {
		ps, ok := g.progs(c.Tvg, c.Name)
		out[i] = showAt(ps, now)
		if ok {
			known++
		}
		if len(ps) > 0 {
			shows++
		}
	}
	// For the list's summary: how much of the list the guide covers.
	info := map[string]any{"chans": g.Chans, "total": g.Total, "first": g.First, "last": g.Last, "known": known, "shows": shows}
	return map[string]any{"now": out, "info": info}
}
