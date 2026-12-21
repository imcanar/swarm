package lists

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"canalpeer.com/core/route"
)

// Importing a list from a link. An app's calls must not wait on the
// network, so the download runs apart: {"fetch": link} starts it and answers
// with a ticket at once, and the app asks {"poll": ticket} until it is done.

const (
	maxListBytes = 8 << 20
	fetchKeep    = 10 * time.Minute // how long a finished download waits to be asked for
)

// listClient follows the app's route, WARP included when the viewer chose it,
// and never connects to this device (route.NoLocalHTTPClient).
var listClient = route.NoLocalHTTPClient(30 * time.Second)

type fetchResult struct {
	ready    bool
	at       time.Time // when it finished
	channels []listChannel
	name     string // what the list calls itself, or its link's file name
	epg      string // the list's programme guide, if it names one
	mark     string // what the link holds now (markOf)
	same     bool   // that is what the app has already: no channels here
	err      string
}

var fetches = struct {
	sync.Mutex
	next int
	jobs map[int]fetchResult
}{jobs: map[int]fetchResult{}}

// markOf tells one content of a link from another: its channels and guide,
// not its bytes, as some links stamp the time on every download.
func markOf(channels []listChannel, epg string) string {
	h := sha256.New()
	json.NewEncoder(h).Encode(channels)
	io.WriteString(h, epg)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// startFetch begins downloading link and returns its ticket. mark is what the
// list was last filled with, "" to have the channels in any case.
func startFetch(link, mark string) (int, error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return 0, errors.New("That is not an http:// or https:// link.")
	}
	fetches.Lock()
	// A finished download nobody asked for (the app closed the screen that
	// wanted it) goes after a while: a list can be megabytes.
	for t, r := range fetches.jobs {
		if r.ready && time.Since(r.at) > fetchKeep {
			delete(fetches.jobs, t)
		}
	}
	fetches.next++
	ticket := fetches.next
	fetches.jobs[ticket] = fetchResult{}
	fetches.Unlock()
	go func() {
		r := fetchResult{ready: true}
		text, err := fetchText(u.String())
		r.at = time.Now()
		if err != nil {
			r.err = err.Error()
		} else {
			r.channels, r.epg = parseList(text)
			r.name = listName(text, u)
			r.mark = markOf(r.channels, r.epg)
			if mark == r.mark {
				r = fetchResult{ready: true, at: r.at, same: true}
			}
		}
		fetches.Lock()
		fetches.jobs[ticket] = r
		fetches.Unlock()
	}()
	return ticket, nil
}

// pollFetch says how a download is going; a finished one is handed out once.
func pollFetch(ticket int) (r fetchResult, known bool) {
	fetches.Lock()
	defer fetches.Unlock()
	r, known = fetches.jobs[ticket]
	if known && r.ready {
		delete(fetches.jobs, ticket)
	}
	return r, known
}

// listName is a name for a downloaded list: its own #PLAYLIST: line, or else
// the link's file name ("lista-amigos.m3u" -> "lista amigos"), or its host.
func listName(text string, u *url.URL) string {
	for _, line := range strings.SplitN(text, string(rune(10)), 50) { // the header, not the whole list
		if rest, ok := cutPrefixFold(strings.TrimSpace(line), "#PLAYLIST:"); ok {
			if name := cleanName(rest); name != "" {
				return name
			}
		}
	}
	base, err := url.PathUnescape(path.Base(u.Path))
	if err != nil {
		base = path.Base(u.Path)
	}
	for _, ext := range []string{".m3u8", ".m3u", ".txt"} {
		if len(base) > len(ext) && strings.EqualFold(base[len(base)-len(ext):], ext) {
			base = base[:len(base)-len(ext)]
		}
	}
	if name := cleanName(strings.NewReplacer("-", " ", "_", " ", "+", " ").Replace(base)); name != "" && name != "/" && name != "." {
		return name
	}
	return cleanName(u.Hostname())
}

// fetchText downloads a list: an IPFS one from each gateway in turn, until
// one hands it out.
func fetchText(link string) (string, error) {
	links := []string{rawLink(link)}
	if u, err := url.Parse(link); err == nil {
		if gws := ipfsLinks(u); gws != nil {
			links = gws
		}
	}
	var err error
	for _, l := range links {
		var text string
		if text, err = fetchOne(l); err == nil {
			return text, nil
		}
	}
	return "", err
}

func fetchOne(link string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, link, nil)
	if err != nil {
		return "", errors.New("That link cannot be opened.")
	}
	req.Header.Set("User-Agent", "Swarm")
	resp, err := listClient.Do(req)
	if errors.Is(err, route.ErrLocal) {
		return "", errors.New("That link points at this device itself, which a list may not.")
	}
	if err != nil {
		return "", errors.New("The link could not be opened. Check it, or try with the VPN on.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("The link answered %q.", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxListBytes+1))
	if err != nil {
		return "", errors.New("The download was cut off. Try again.")
	}
	if len(b) > maxListBytes {
		return "", errors.New("That link is too big to be a channel list.")
	}
	return string(b), nil
}
