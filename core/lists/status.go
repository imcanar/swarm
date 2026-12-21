package lists

import (
	"encoding/json"
	"sync"
	"time"
)

// Whether each channel of a list can be watched now, for the green and red
// marks of the launcher and the player's panel. Found out in the background
// (Probe looks for a peer that answers), never more than once every
// statusFresh per channel. Each check dials real peers: the apps ask only
// about the channels on screen, not about a whole list.

const (
	statusFresh   = 5 * time.Minute
	statusRetry   = 10 * time.Minute // after it could not be told
	statusBatch   = 4                // channels per probe: answers show as each batch ends
	statusMaxAsk  = 2000             // channels one request may ask about
	statusWorkers = 2
)

// A channel's state: "on" someone has it, "off" nobody, "" not known (yet).
type statusEntry struct {
	state string
	peers int
	at    time.Time
}

// keep is how long the answer stands: longer for one that could not be told,
// as asking again goes past the trackers to whoever may know the channel.
func (e *statusEntry) keep() time.Duration {
	if e.state == "" {
		return statusRetry
	}
	return statusFresh
}

var statuses = struct {
	sync.Mutex
	m       map[string]*statusEntry
	queued  map[string]bool
	queue   []string
	busy    int
	changed int
	probe   func(dir string, ids []string) map[string]int // tests replace it
}{m: map[string]*statusEntry{}, queued: map[string]bool{}, probe: probeChannels}

// Probe checks channels, as mobile.ProbeJSON: the peers each id's swarm lists
// when one of them answers, 0 when none does, -1 not known. The mobile
// package sets it.
var Probe func(dir, idsJSON string) string

func probeChannels(dir string, ids []string) map[string]int {
	if Probe == nil {
		return nil
	}
	b, _ := json.Marshal(ids)
	var n map[string]int
	json.Unmarshal([]byte(Probe(dir, string(b))), &n)
	return n
}

// statusOf answers what is known of each id and queues the ones that are
// missing or old; pending is true while any of them is being asked.
func statusOf(dir string, ids []string) (known map[string]statusEntry, pending bool) {
	if len(ids) > statusMaxAsk {
		ids = ids[:statusMaxAsk]
	}
	now := time.Now()
	known = map[string]statusEntry{}
	statuses.Lock()
	defer statuses.Unlock()
	for _, id := range ids {
		e := statuses.m[id]
		if e != nil {
			known[id] = *e
		}
		stale := e == nil || now.Sub(e.at) > e.keep()
		if stale && !statuses.queued[id] {
			statuses.queued[id] = true
			statuses.queue = append(statuses.queue, id)
		}
		if statuses.queued[id] {
			pending = true
		}
	}
	for statuses.busy < statusWorkers && len(statuses.queue) > 0 {
		n := min(statusBatch, len(statuses.queue))
		batch := statuses.queue[:n:n]
		statuses.queue = statuses.queue[n:]
		statuses.busy++
		go statusWorker(dir, batch)
	}
	return known, pending
}

func statusWorker(dir string, batch []string) {
	for {
		got := statuses.probe(dir, batch)
		now := time.Now()
		statuses.Lock()
		news := false
		for _, id := range batch {
			e := &statusEntry{at: now, peers: -1}
			if n, ok := got[id]; ok && n >= 0 {
				e.peers, e.state = n, "off"
				if n > 0 {
					e.state = "on"
				}
			}
			if old := statuses.m[id]; old == nil || old.state != e.state {
				news = true
			}
			statuses.m[id] = e
			delete(statuses.queued, id)
		}
		if news {
			statuses.changed++
		}
		if len(statuses.queue) == 0 {
			statuses.busy--
			statuses.Unlock()
			return
		}
		n := min(statusBatch, len(statuses.queue))
		batch = statuses.queue[:n:n]
		statuses.queue = statuses.queue[n:]
		statuses.Unlock()
	}
}

// statusSeen answers what is known of each id and asks nothing.
func statusSeen(ids []string) map[string]string {
	statuses.Lock()
	defer statuses.Unlock()
	st := map[string]string{}
	for _, id := range ids {
		if e := statuses.m[id]; e != nil {
			st[id] = e.state
		}
	}
	return st
}

// statusVersion changes whenever answers arrive.
func statusVersion() int {
	statuses.Lock()
	defer statuses.Unlock()
	return statuses.changed
}

// statusReply answers an app's {"status": [ids]}: {"st": {id: [state,
// peers]}, "pending": bool}, only the ids known.
func statusReply(dir string, ids []string) map[string]any {
	known, pending := statusOf(dir, ids)
	st := map[string][2]any{}
	for id, e := range known {
		if e.state != "" {
			st[id] = [2]any{e.state, e.peers}
		}
	}
	return map[string]any{"st": st, "pending": pending}
}
