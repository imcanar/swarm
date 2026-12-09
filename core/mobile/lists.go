package mobile

import (
	"encoding/json"

	"canalpeer.com/core/lists"
)

// The viewer's channel lists, their programme guides and which of their
// channels are on now, as the desktop app has them (core/lists).

func init() { lists.Probe = ProbeJSON }

// Lists answers the app's calls about the viewer's channel lists, JSON in and
// out, keeping them in dataDir:
//
//	{"parse": "<pasted text>"}       -> {"channels": [...], "epg": "..."}
//	{"save": [<lists>]}              -> {"lists": [<as stored>]} or {"error": "..."}
//	{"fetch": "<link>"}              -> {"ticket": n}: a download started
//	{"poll": n}                      -> {"pending": true}, {"channels", "name", "epg"} or {"error": "..."}
//	{"guide": {"url", "channels"}}   -> {"now": [...], "info": {...}}, {"pending": true} or {"error": "..."}
//	{"status": [ids]}                -> {"st": {id: [state, peers]}, "pending": bool}
//
// The stored lists are {"lists": ...} after a save; LoadLists reads them.
// Nothing blocks: what needs the network runs apart and is asked again.
func Lists(dataDir, request string) string { return lists.Reply(dataDir, request) }

// LoadLists is the stored lists as JSON, [] for none.
func LoadLists(dataDir string) string {
	ls := lists.Load(dataDir)
	if ls == nil {
		ls = []lists.List{}
	}
	b, _ := json.Marshal(ls)
	return string(b)
}

// LogoLink is where a channel's logo is downloaded from: GitHub's file, not
// its page, an IPFS gateway that hands it out, and a PNG of a Wikimedia SVG.
func LogoLink(link string) string { return lists.LogoLink(link) }

// Logo downloads a channel's logo as it is, for the app to draw: through the
// app's route (WARP when it is on), so http:// logos load too.
func Logo(link string) ([]byte, error) { return lists.FetchLogo(link) }
