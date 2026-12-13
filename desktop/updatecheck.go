package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
)

// updateCheck looks for a newer Swarm: once when the app starts, and again
// whenever the viewer asks from the settings panel. One check runs at a time.
// A newer release is downloaded and staged when this build can update itself
// (it has updateKey); otherwise the viewer is offered its download.
type updateCheck struct {
	version   string // this build's
	data      string // the app's data folder
	canUpdate bool
	up        *appUpdate
	check     func(current string) (r release, ok, reached bool)
	prepare   func(version string, urls []string, sig string) (*staged, error)

	mu     sync.Mutex
	busy   bool
	result updateResult
}

// updateResult is what the settings panel shows after a check.
type updateResult struct {
	// "busy" while checking; then "latest" (nothing newer), "available" (the
	// viewer downloads it), "staged" (installed on close), "offline" (no source
	// answered) or "failed" (the new version could not be downloaded or checked).
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
}

// start begins a check unless one is running; it reports whether it did.
func (u *updateCheck) start() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.busy {
		return false
	}
	u.busy = true
	go func() {
		r := u.run()
		u.mu.Lock()
		u.busy, u.result = false, r
		u.mu.Unlock()
	}()
	return true
}

// run is one check, start to end.
func (u *updateCheck) run() updateResult {
	if s := u.up.staged(); s != nil { // found earlier, waiting for the app to close
		return updateResult{State: "staged", Version: s.version}
	}
	r, ok, reached := u.check(u.version)
	v := r.version
	switch {
	case !reached:
		return updateResult{State: "offline"}
	case !ok:
		return updateResult{State: "latest", Version: u.version}
	// Without a signature nothing downloaded could be installed: the
	// download, tens of MB at every start, is not even tried.
	case !u.canUpdate || r.sig == "" || applyFailed(u.data, v):
		u.up.set(offer{fmt.Sprintf(txtAvailablePressU, v), r.manual, v})
		return updateResult{State: "available", Version: v}
	}
	s, err := u.prepare(v, r.urls, r.sig)
	if err != nil {
		log.Print("update: ", err)
		if errors.Is(err, errUnverified) { // the same at every start: offered by hand from now on
			markFailed(u.data, v)
		}
		return updateResult{State: "failed", Version: v}
	}
	u.up.stage(s)
	return updateResult{State: "staged", Version: v}
}

// reply answers the launcher's {"update": "check"} (start a check) and
// {"update": "poll"} (how it went); ok is false for any other request, which
// is the lists' (listsReply). Both answer at once, with an updateResult.
func (u *updateCheck) reply(request string) (reply string, ok bool) {
	if !strings.HasPrefix(request, `{"update":`) {
		return "", false
	}
	var req struct{ Update string }
	if json.Unmarshal([]byte(request), &req) != nil {
		return "", false
	}
	if req.Update == "check" {
		u.start()
	}
	u.mu.Lock()
	r := u.result
	if u.busy {
		r = updateResult{State: "busy"}
	}
	u.mu.Unlock()
	b, _ := json.Marshal(r)
	return string(b), true
}
