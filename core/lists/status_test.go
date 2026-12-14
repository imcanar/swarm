package lists

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStatusReply(t *testing.T) {
	on, off, unknown := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	var calls atomic.Int32
	statuses.Lock()
	old := statuses.probe
	statuses.m, statuses.queued, statuses.queue = map[string]*statusEntry{}, map[string]bool{}, nil
	statuses.probe = func(_ string, ids []string) map[string]int {
		calls.Add(1)
		return map[string]int{on: 4, off: 0, unknown: -1}
	}
	statuses.Unlock()
	t.Cleanup(func() { statuses.Lock(); statuses.probe = old; statuses.Unlock() })

	ask := func() (st map[string][2]any, pending bool) {
		var r struct {
			St      map[string][2]any `json:"st"`
			Pending bool              `json:"pending"`
		}
		b, _ := json.Marshal(map[string]any{"status": []string{on, off, unknown}})
		if err := json.Unmarshal([]byte(listsReply(t.TempDir(), string(b))), &r); err != nil {
			t.Fatal(err)
		}
		return r.St, r.Pending
	}
	if _, pending := ask(); !pending {
		t.Fatal("first ask not pending")
	}
	deadline := time.Now().Add(5 * time.Second)
	var st map[string][2]any
	for pending := true; pending; {
		if time.Now().After(deadline) {
			t.Fatal("still pending")
		}
		time.Sleep(10 * time.Millisecond)
		st, pending = ask()
	}
	if st[on][0] != "on" || st[on][1] != float64(4) || st[off][0] != "off" {
		t.Errorf("st = %v", st)
	}
	if _, ok := st[unknown]; ok {
		t.Errorf("unknown channel answered: %v", st[unknown])
	}
	// Fresh: not asked of the trackers again.
	n := calls.Load()
	ask()
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != n {
		t.Error("asked again while fresh")
	}
}

// A channel that could not be told is asked about less often than the rest.
func TestStatusRetriesTheUnknownLater(t *testing.T) {
	on, unknown := strings.Repeat("a", 40), strings.Repeat("c", 40)
	asked := make(chan []string, 4)
	at := time.Now().Add(-statusFresh - time.Second)
	statuses.Lock()
	old := statuses.probe
	statuses.m = map[string]*statusEntry{on: {state: "on", peers: 1, at: at}, unknown: {peers: -1, at: at}}
	statuses.queued, statuses.queue = map[string]bool{}, nil
	statuses.probe = func(_ string, ids []string) map[string]int { asked <- ids; return nil }
	statuses.Unlock()
	t.Cleanup(func() { statuses.Lock(); statuses.probe = old; statuses.Unlock() })

	statusOf("", []string{on, unknown})
	if ids := <-asked; len(ids) != 1 || ids[0] != on {
		t.Fatalf("after statusFresh asked %q", ids)
	}
	statuses.Lock()
	statuses.m[unknown] = &statusEntry{peers: -1, at: time.Now().Add(-statusRetry - time.Second)}
	statuses.Unlock()
	statusOf("", []string{unknown})
	if ids := <-asked; len(ids) != 1 || ids[0] != unknown {
		t.Fatalf("after statusRetry asked %q", ids)
	}
}
