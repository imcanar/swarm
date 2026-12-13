package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// launcherHandlers are what the launcher page can ask of the app.
// The launcher window opens landscape, for a computer screen (logical pixels);
// Windows shrinks it to fit a smaller screen.
const launcherWidth, launcherHeight = 1040, 680

type launcherHandlers struct {
	watch     func(text string) (errText string) // "" when the link is accepted
	download  func()
	licenses  func()
	source    func()          // opens the code's repository in the browser
	forget    func(id string) // drops a channel from the history
	setVpn    func(mode string)
	setEngine func(mode string) (note string)     // "on" or "off"; note says why it stayed off
	lists     func(request string) (reply string) // channel lists, JSON in and out (listsReply)
	setting   func(keyValue string)               // "upload=off", "stats=on": a choice in the settings panel
}

// The page's calls (cpWatch, cpLists…), by name, with what they pass.
var bridgeCalls = []string{"watch", "download", "licenses", "source", "forget", "setVpn", "setEngine", "lists", "setting"}

// call is the bridge's one door where the web view cannot tell which page
// calls it (WebView2 offers no navigation policy through go-webview2): the
// launcher page carries token, a secret made for it (newBridgeToken,
// tokenBridge), and any other page (a link dropped on the window, say) gets
// nothing.
func (h launcherHandlers) call(want, token, fn, arg string) (string, error) {
	if want == "" || subtle.ConstantTimeCompare([]byte(token), []byte(want)) != 1 {
		return "", errors.New("not the launcher")
	}
	switch fn {
	case "watch":
		return h.watch(arg), nil
	case "download":
		h.download()
	case "licenses":
		h.licenses()
	case "source":
		h.source()
	case "forget":
		h.forget(arg)
	case "setVpn":
		h.setVpn(arg)
	case "setEngine":
		return h.setEngine(arg), nil
	case "lists":
		return h.lists(arg), nil
	case "setting":
		h.setting(arg)
	default:
		return "", fmt.Errorf("no call %q", fn)
	}
	return "", nil
}

// newBridgeToken is a fresh secret for one launcher page.
func newBridgeToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// tokenBridge puts into html, before any script of its own, the page's
// calls as the launcher knows them (cpWatch…), each through bound (the
// binding of call) with token. The script leaves the page once run.
func tokenBridge(html, bound, token string) string {
	var js strings.Builder
	js.WriteString("<script>(() => { const t = " + strconv.Quote(token) + ", b = window." + bound + ";")
	for _, fn := range bridgeCalls {
		name := "cp" + strings.ToUpper(fn[:1]) + fn[1:]
		js.WriteString(" window." + name + " = a => b(t, " + strconv.Quote(fn) + `, a === undefined ? "" : a);`)
	}
	js.WriteString(" document.currentScript.remove(); })();</script>")
	return strings.Replace(html, "<head>", "<head>\n"+js.String(), 1)
}

// launcherWindow is an open launcher: close asks it to go away; closed is
// closed once it is gone, whoever closed it.
type launcherWindow struct {
	close  func()
	closed <-chan struct{}
	failed bool // the window could not be made at all
}

// windowOpener shows the launcher page in a window of the platform's web view.
type windowOpener func(html string, h launcherHandlers) launcherWindow

// makeLaunch is the launcher's behaviour on every platform: it ends with the
// first valid link the viewer submits or that arrives from outside, with quit
// when the viewer closes the window, or with neither when no window could be made.
func makeLaunch(open windowOpener, view func() launcherView, download, licenses, source func(), forget, setVpn func(string), setEngine func(string) string, lists func(string) string, setting func(string)) launchFunc {
	return func(links <-chan string) (string, bool) {
		submitted := make(chan string, 1)
		w := open(launcherHTML(view()), launcherHandlers{
			watch: func(text string) string {
				link, errText := validate(text)
				if errText == "" {
					select {
					case submitted <- link:
					default: // a second click while the first is on its way
					}
				}
				return errText
			},
			download:  download,
			licenses:  licenses,
			source:    source,
			forget:    forget,
			setVpn:    setVpn,
			setEngine: setEngine,
			lists:     lists,
			setting:   setting,
		})
		if w.failed {
			return "", false
		}
		var link string
		select {
		case <-w.closed:
			return "", true
		case link = <-submitted:
		case link = <-links:
		}
		w.close()
		<-w.closed
		return link, false
	}
}
