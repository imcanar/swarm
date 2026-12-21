package lists

import (
	"net/http"
	"strings"
	"time"
)

// What the apps use besides Reply. The rest of the package keeps its own
// short names.

type (
	listChannel = Channel
	channelList = List
	// Guide is what is kept of one programme guide.
	Guide = guide
	// OnNow is what a channel shows now and next.
	OnNow = onNow
)

// Reply answers an app's calls about lists, JSON in and out (listsReply).
func Reply(dir, request string) string { return listsReply(dir, request) }

// Load is the lists stored in dir; none when there are none or they are broken.
func Load(dir string) []List { return loadLists(dir) }

// Save replaces the lists stored in dir.
func Save(dir string, ls []List) error { return saveLists(dir, ls) }

// CleanSource is an http(s) link the app may fetch, or "".
func CleanSource(s string) string { return cleanSource(s) }

// RawLink is the link that hands out the file itself (rawLink).
func RawLink(s string) string { return rawLink(s) }

// LogoLink is where a logo is downloaded from (logoLink).
func LogoLink(link string) string { return logoLink(link) }

// UserAgent is what the app calls itself when it downloads.
func UserAgent() string { return userAgent() }

// HTTPClient follows the app's route, for downloads as big as a guide, and
// like the package's own never connects to this device: it is for links
// that come from a list (route.NoLocalHTTPClient).
var HTTPClient *http.Client = guideClient

// GroupOrder is the order a list's channels are shown in, and each group's
// name by its key (GroupKey).
func GroupOrder(chs []Channel) (order []int, names map[string]string) { return groupOrder(chs) }

// GroupKey is the key of a group's name: capitals and spaces around do not count.
func GroupKey(g string) string { return strings.ToLower(strings.TrimSpace(g)) }

// GuideFor is the guide at link as it is now, never waiting (guideFor).
func GuideFor(dir, link string) (g *Guide, pending bool, errText string) { return guideFor(dir, link) }

// GuideVersion changes whenever a guide arrives.
func GuideVersion() int { return guideVersion() }

// At is what a channel shows at t, nil when g is nil or does not know.
func (g *guide) At(tvg, name string, t time.Time) *OnNow { return g.at(tvg, name, t.Unix()) }

// States is "on" or "off" for each channel known, queuing the ones not known
// or old; pending while any is being asked.
func States(dir string, ids []string) (states map[string]string, pending bool) {
	known, pending := statusOf(dir, ids)
	states = map[string]string{}
	for id, e := range known {
		states[id] = e.state
	}
	return states, pending
}

// Seen is "on" or "off" for each channel already known; it asks nothing.
func Seen(ids []string) map[string]string { return statusSeen(ids) }

// StatusVersion changes whenever a channel turns out on, or off.
func StatusVersion() int { return statusVersion() }
