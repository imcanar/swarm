package lists

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"canalpeer.com/core/ace"
)

// Package lists keeps the viewer's own named lists of channels, in lists.json
// in the app's data dir, for every app: the app's own screens edit them and
// hand the whole set back to be checked and stored (Reply). It also imports
// lists from links (fetch.go), reads their programme guides (epg.go) and
// tells which of their channels are on now (status.go).
//
// The apps never share the lists: a list is fetched only from a link the
// viewer gave.

// Channel is one channel in a list.
type Channel struct {
	ID    string `json:"id"`              // as ace.Normalize returns it
	Name  string `json:"name"`            // the viewer's own name for it; may be empty
	Group string `json:"group,omitempty"` // the section it is in (M3U group-title)
	Logo  string `json:"logo,omitempty"`  // an http(s) link to its picture (tvg-logo)
	Tvg   string `json:"tvg,omitempty"`   // its id in the programme guide (tvg-id)
}

// List is one named list.
type List struct {
	Name     string        `json:"name"`
	Channels []listChannel `json:"channels"`
	// Source is the link the list is updated from; "" for one kept by hand.
	Source string `json:"source,omitempty"`
	// Epg is the list's programme guide, an XMLTV link (the M3U's url-tvg).
	Epg string `json:"epg,omitempty"`
	// Mark is what Source held when its channels were last taken (markOf): the
	// same again brings nothing, and the viewer's own changes stay.
	Mark string `json:"mark,omitempty"`
	// Fav marks the viewer's favourites: one list at most, the first, made of
	// channels starred anywhere, never updated from a link.
	Fav bool `json:"fav,omitempty"`
}

const (
	maxLists        = 200
	maxListChannels = 5000
	maxNameRunes    = 120
	maxLineBytes    = 1 << 20 // a list line past it is skipped
	maxMark         = 64
	listsFile       = "lists.json"
)

// loadLists never fails: a missing or broken file is no lists.
func loadLists(dir string) []channelList {
	b, err := os.ReadFile(filepath.Join(dir, listsFile))
	if err != nil {
		return nil
	}
	var ls []channelList
	if json.Unmarshal(b, &ls) != nil {
		return nil
	}
	return cleanLists(ls)
}

// listsMu serializes the writes to lists.json: a restore reads, joins and
// saves, and a save landing in between would be lost.
var listsMu sync.Mutex

// saveLists replaces lists.json whole.
func saveLists(dir string, ls []channelList) error {
	listsMu.Lock()
	defer listsMu.Unlock()
	return writeLists(dir, ls)
}

// writeLists is saveLists with listsMu held.
func writeLists(dir string, ls []channelList) error {
	b, err := json.MarshalIndent(ls, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(dir, listsFile, b)
}

// cleanLists is what may be stored: names trimmed and capped, ids normalized,
// channels that are no channel dropped, a channel once per list.
func cleanLists(in []channelList) []channelList {
	out := []channelList{}
	fav := false
	for _, l := range in {
		if len(out) == maxLists {
			break
		}
		c := channelList{Name: cleanName(l.Name), Channels: []listChannel{}, Source: cleanSource(l.Source), Epg: cleanSource(l.Epg)}
		if l.Fav && !fav {
			c.Fav, c.Source, fav = true, "", true
		}
		if c.Source != "" && len(l.Mark) <= maxMark {
			c.Mark = l.Mark
		}
		if c.Name == "" {
			c.Name = fmt.Sprintf("List %d", len(out)+1)
		}
		seen := map[string]bool{}
		for _, ch := range l.Channels {
			id, err := ace.Normalize(ch.ID)
			if err != nil || id == "" || seen[id] {
				continue
			}
			if len(c.Channels) == maxListChannels {
				break
			}
			seen[id] = true
			c.Channels = append(c.Channels, listChannel{ID: id, Name: cleanName(ch.Name), Group: cleanName(ch.Group),
				Logo: cleanSource(ch.Logo), Tvg: cleanName(ch.Tvg)})
		}
		out = append(out, c)
	}
	// The favourites go first.
	for i, l := range out {
		if l.Fav && i > 0 {
			copy(out[1:i+1], out[:i])
			out[0] = l
		}
	}
	return out
}

// cleanSource is an http(s) link to update a list from, or "".
func cleanSource(s string) string {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s) > 2048 {
		return ""
	}
	return rawLink(s)
}

// rawLink turns a link to a file's page on GitHub (.../blob/... or .../raw/...)
// into the file itself: lists often point there, and that page is HTML. A link
// to an IPFS file through a gateway that answers only browsers goes to one
// that hands out the file (ipfsLinks).
func rawLink(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	if gws := ipfsLinks(u); gws != nil {
		return gws[0]
	}
	if !strings.EqualFold(u.Host, "github.com") && !strings.EqualFold(u.Host, "www.github.com") {
		return s
	}
	p := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	if len(p) < 5 || (p[2] != "blob" && p[2] != "raw") || p[len(p)-1] == "" {
		return s
	}
	return "https://raw.githubusercontent.com/" + strings.Join(append(p[:2:2], p[3:]...), "/")
}

// ipfsGateways hand a program the file itself, in the order they are tried:
// ipfs.io, dweb.link and inbrowser.link now fetch it inside a browser, and
// give a program only the page that starts that (or "429 Too Many Requests").
var ipfsGateways = []string{"https://ipfs.filebase.io", "https://4everland.io"}

// ipfsBrowserOnly are the gateways that answer only browsers.
var ipfsBrowserOnly = []string{"inbrowser.link", "inbrowser.dev", "dweb.link", "ipfs.io"}

// ipfsLinks is u on each of ipfsGateways when u is an IPFS link through a
// gateway that answers only browsers, written either way
// (<name>.ipns.inbrowser.link/path or inbrowser.link/ipns/<name>/path);
// nil for any other link.
func ipfsLinks(u *url.URL) []string {
	host := strings.ToLower(u.Hostname())
	var kind, name, rest string
	for _, base := range ipfsBrowserOnly {
		switch {
		case host == base || host == "www."+base:
			p := strings.SplitN(strings.TrimPrefix(u.EscapedPath(), "/"), "/", 3)
			if len(p) >= 2 && (p[0] == "ipfs" || p[0] == "ipns") {
				kind, name = p[0], p[1]
				if len(p) == 3 {
					rest = "/" + p[2]
				}
			}
		case strings.HasSuffix(host, ".ipfs."+base), strings.HasSuffix(host, ".ipns."+base):
			label := strings.TrimSuffix(host, "."+base)
			kind, name, rest = label[len(label)-4:], label[:len(label)-5], u.EscapedPath()
			if kind == "ipns" && strings.Contains(name, "-") {
				// A domain's name, as subdomains write it: "-" for ".", "--" for "-".
				name = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(name, "--", "~"), "-", "."), "~", "-")
			}
		}
	}
	if name == "" || strings.ContainsAny(name, "/?#") {
		return nil
	}
	links := make([]string, 0, len(ipfsGateways))
	for _, gw := range ipfsGateways {
		l := gw + "/" + kind + "/" + name + rest
		if u.RawQuery != "" {
			l += "?" + u.RawQuery
		}
		links = append(links, l)
	}
	return links
}

// cleanName is a name on one line, trimmed, at most maxNameRunes long.
func cleanName(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	if utf8.RuneCountInString(s) > maxNameRunes {
		s = strings.TrimSpace(string([]rune(s)[:maxNameRunes]))
	}
	return s
}

// parseChannels finds the channels in pasted text: an M3U playlist
// (#EXTINF names the link on the next line), or one channel per line as a
// content id, an acestream:// link or an engine getstream URL, with any other
// words on the line taken as its name. Each channel is kept once, in order.
func parseChannels(text string) []listChannel {
	ch, _ := parseList(text)
	return ch
}

// parseList is parseChannels plus the playlist's programme guide: the first
// link of its #EXTM3U url-tvg (or x-tvg-url), "" without one.
func parseList(text string) (channels []listChannel, epg string) {
	if ch, ok := parseJSON(text); ok {
		return ch, ""
	}
	out := []listChannel{}
	seen := map[string]bool{}
	pending := ""       // the name an #EXTINF line gave the next link
	logo, tvg := "", "" // that #EXTINF's tvg-logo and tvg-id
	group := ""         // the group-title of that #EXTINF, or the last #EXTGRP
	for rest := text; rest != ""; {
		var raw string
		raw, rest, _ = strings.Cut(rest, "\n")
		if len(raw) > maxLineBytes {
			continue // no channel needs it: skipped, not the end of the list
		}
		line := strings.TrimSpace(strings.TrimPrefix(raw, string(rune(0xFEFF))))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if rest, ok := cutPrefixFold(line, "#EXTM3U"); ok && epg == "" {
				for _, key := range []string{"url-tvg", "x-tvg-url"} {
					if v, ok := attr(rest, key); ok {
						first, _, _ := strings.Cut(v, ",") // some name several guides
						if epg = cleanSource(first); epg != "" {
							break
						}
					}
				}
			} else if rest, ok := cutPrefixFold(line, "#EXTINF:"); ok {
				pending, logo, tvg = "", "", ""
				i := lastTopLevelComma(rest)
				if i >= 0 {
					pending = cleanName(rest[i+1:])
				} else {
					i = len(rest)
				}
				if g, ok := attr(rest[:i], "group-title"); ok {
					group = cleanName(g)
				}
				if v, ok := attr(rest[:i], "tvg-logo"); ok {
					logo = cleanSource(v)
				}
				if v, ok := attr(rest[:i], "tvg-id"); ok {
					tvg = cleanName(v)
				}
			} else if rest, ok := cutPrefixFold(line, "#EXTGRP:"); ok {
				if g, ok := attr(rest, "group-title"); ok { // some lists write it as an attribute
					group = cleanName(g)
				} else {
					group = cleanName(rest)
				}
			}
			continue // #EXTM3U, #EXTGRP and other comments
		}
		id, name := channelOnLine(line)
		named, pic, gid := pending, logo, tvg
		pending, logo, tvg = "", "", "" // an #EXTINF names only the line right after it
		if id == "" {
			continue // not a channel: an http stream, a header, a stray word
		}
		if name == "" {
			name = named
		}
		if seen[id] || len(out) == maxListChannels {
			continue
		}
		seen[id] = true
		out = append(out, listChannel{ID: id, Name: name, Group: group, Logo: pic, Tvg: gid})
	}
	return out, epg
}

// parseJSON reads text that is JSON, such as a backup of the lists or a
// file of channels: every object in it with a channel "id" is a channel, with
// its "name", "group", "logo" and "tvg" if it has them. Read line by line, the
// same text would give channels named after the key ("id"). ok is false for
// text that is not JSON or holds no channel.
func parseJSON(text string) (channels []listChannel, ok bool) {
	t := strings.TrimSpace(strings.TrimPrefix(text, "\uFEFF"))
	if t == "" || t[0] != '{' && t[0] != '[' {
		return nil, false
	}
	var v any
	if json.Unmarshal([]byte(t), &v) != nil {
		return nil, false
	}
	out := []listChannel{}
	seen := map[string]bool{}
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			if raw := str(v, "id"); raw != "" {
				if id, err := ace.Normalize(raw); err == nil && id != "" {
					if !seen[id] && len(out) < maxListChannels {
						seen[id] = true
						out = append(out, listChannel{ID: id, Name: cleanName(str(v, "name")), Group: cleanName(str(v, "group")),
							Logo: cleanSource(str(v, "logo")), Tvg: cleanName(str(v, "tvg"))})
					}
					return
				}
			}
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys) // the same file gives the channels in the same order
			for _, k := range keys {
				walk(v[k])
			}
		}
	}
	walk(v)
	return out, len(out) > 0
}

// channelOnLine finds the first word of line that is a channel, and names it
// with the rest of the line.
func channelOnLine(line string) (id, name string) {
	words := strings.Fields(line)
	for i, w := range words {
		id, err := ace.Normalize(strings.Trim(w, `,;|"'()[]<>`))
		if err != nil || id == "" {
			continue
		}
		rest := strings.Join(append(append([]string{}, words[:i]...), words[i+1:]...), " ")
		return id, cleanName(strings.Trim(rest, " \t-–—|,;:=>"))
	}
	return "", ""
}

// attr is the value of key="value" in an #EXTINF line's attributes.
func attr(s, key string) (string, bool) {
	low := strings.ToLower(s)
	for from := 0; ; {
		i := strings.Index(low[from:], key+`="`)
		if i < 0 {
			return "", false
		}
		i += from
		if i == 0 || low[i-1] == ' ' || low[i-1] == 9 {
			v := s[i+len(key)+2:]
			if j := strings.IndexByte(v, '"'); j >= 0 {
				return v[:j], true
			}
			return "", false
		}
		from = i + 1
	}
}

// lastTopLevelComma is where an #EXTINF line's title starts: after the last
// comma outside quoted attributes (tvg-name="a, b").
func lastTopLevelComma(s string) int {
	at, quoted := -1, false
	for i, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
		case r == ',' && !quoted:
			at = i
		}
	}
	return at
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// listsReply answers the apps' calls about lists, JSON in and out (Reply):
//
//	{"parse": "<pasted text>"} -> {"channels": [...]}
//	{"save": [<lists>]}        -> {"lists": [<as stored>]} or {"error": "..."}
//	{"fetch": "<link>"}        -> {"ticket": n}: a download started (fetch.go)
//	{"fetch": "<link>", "mark": "<a list's>"} -> the same, for a list that has it already
//	{"poll": n}                -> {"pending": true}, {"channels": [...], "name": "...", "mark": "..."},
//	                              {"same": true} when the link still holds what mark says, or {"error": "..."}
//	{"guide": {"url", "channels"}} -> {"now": [...]}, {"pending": true} or {"error": "..."} (epg.go)
//	{"export": true}           -> {"backup": "<every list, as a file to keep>"} (backup.go)
//	{"restore": "<that file>"} -> {"lists", "added", "joined", "channels"} or {"error": "..."}
//	{"status": [ids]}          -> {"st": {id: [state, peers]}, "pending": bool} (status.go)
func listsReply(dir, request string) string {
	var req struct {
		Parse *string        `json:"parse"`
		Save  *[]channelList `json:"save"`
		Fetch *string        `json:"fetch"`
		Mark  string         `json:"mark"`
		Poll  *int           `json:"poll"`
		Guide *struct {
			URL      string        `json:"url"`
			Channels []listChannel `json:"channels"`
		} `json:"guide"`
		Status  *[]string `json:"status"`
		Export  *bool     `json:"export"`
		Restore *string   `json:"restore"`
	}
	reply := map[string]any{}
	switch err := json.Unmarshal([]byte(request), &req); {
	case err != nil:
		reply["error"] = "Bad request."
	case req.Parse != nil:
		ch, epg := parseList(*req.Parse)
		reply["channels"] = ch
		if epg != "" {
			reply["epg"] = epg
		}
	case req.Fetch != nil:
		if ticket, err := startFetch(*req.Fetch, req.Mark); err != nil {
			reply["error"] = err.Error()
		} else {
			reply["ticket"] = ticket
		}
	case req.Poll != nil:
		switch r, known := pollFetch(*req.Poll); {
		case !known:
			reply["error"] = "That download is gone."
		case !r.ready:
			reply["pending"] = true
		case r.err != "":
			reply["error"] = r.err
		case r.same:
			reply["same"] = true
		default:
			reply["channels"], reply["name"], reply["epg"], reply["mark"] = r.channels, r.name, r.epg, r.mark
		}
	case req.Guide != nil:
		reply = guideReply(dir, cleanSource(req.Guide.URL), req.Guide.Channels)
	case req.Status != nil:
		reply = statusReply(dir, *req.Status)
	case req.Export != nil:
		reply["backup"] = exportLists(dir, time.Now())
	case req.Restore != nil:
		if r, err := restoreLists(dir, *req.Restore); err != nil {
			reply["error"] = err.Error()
		} else {
			reply["lists"], reply["added"], reply["joined"], reply["channels"] = r.Lists, r.Added, r.Joined, r.Channels
		}
	case req.Save != nil:
		ls := cleanLists(*req.Save)
		if err := saveLists(dir, ls); err != nil {
			reply["error"] = "The lists could not be saved: " + err.Error()
		} else {
			reply["lists"] = ls
		}
	default:
		reply["error"] = "Bad request."
	}
	b, _ := json.Marshal(reply)
	return string(b)
}

// groupOrder is the order a list's channels are shown in, as groupOrder in
// the desktop launcher.html: each group's channels together, groups where each first
// appears, and spellings that differ only in capitals as one group, named as
// most of its channels write it (the first spelling on a tie).
func groupOrder(chs []listChannel) (order []int, names map[string]string) {
	type group struct {
		idx   []int
		spell map[string]int
		first []string // spellings in the order met
	}
	var keys []string
	by := map[string]*group{}
	for i, c := range chs {
		g := strings.TrimSpace(c.Group)
		k := strings.ToLower(g)
		e := by[k]
		if e == nil {
			e = &group{spell: map[string]int{}}
			by[k] = e
			keys = append(keys, k)
		}
		e.idx = append(e.idx, i)
		if e.spell[g] == 0 {
			e.first = append(e.first, g)
		}
		e.spell[g]++
	}
	names = map[string]string{}
	for _, k := range keys {
		e := by[k]
		order = append(order, e.idx...)
		best := e.first[0]
		for _, g := range e.first[1:] {
			if e.spell[g] > e.spell[best] {
				best = g
			}
		}
		names[k] = best
	}
	return order, names
}
