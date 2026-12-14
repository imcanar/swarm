package mobile

import (
	"context"
	"encoding/json"
	"net/netip"
	"sync"
	"time"

	"canalpeer.com/core/ace"
	"canalpeer.com/core/route"
)

// Probing tells whether live channels can be watched now, without playing
// them: it looks for each channel's peers as playing does (its trackers and
// the DHT) until one answers the handshake. How many peers are listed tells
// nothing: most left long ago, or hang up (measured: of 24 channels that
// listed peers and did not play, none answered; all 10 that played did).

const (
	probeResolveFor = 8 * time.Second // per channel
	probeLookFor    = 8 * time.Second // per channel, its peers' answers aside
	probeTrackers   = 8               // asked per channel
)

// ProbeJSON takes a JSON array of content ids and answers a JSON object from
// each id to the peers its swarm lists, when at least one answers: 0 is nobody
// does, -1 could not be told (an unknown channel, a movie, or neither a
// tracker nor the DHT answered). Ids that are not valid are left out. All are
// checked at once, so it takes a few ids at a time; it blocks for up to about
// 20 s.
func ProbeJSON(cacheDir, idsJSON string) string {
	var ids []string
	json.Unmarshal([]byte(idsJSON), &ids)
	rc := newChain(cacheDir)
	rc.probing = true
	b, _ := json.Marshal(probe(context.Background(), rc.resolve, route.Dialer(), ids))
	return string(b)
}

type resolveFunc func(ctx context.Context, id string) (ace.Descriptor, error)

// lookup is how a channel's peers are found; tests replace its parts.
var lookup = struct {
	announce func(ctx context.Context, d ace.Dialer, tracker string, infohash, peerID [20]byte, port uint16, numWant int) ([]netip.AddrPort, error)
	dht      func(ctx context.Context, d ace.Dialer, infohash [20]byte, found func([]netip.AddrPort)) ([]netip.AddrPort, error)
}{ace.Announce, ace.FindPeers}

func probe(ctx context.Context, resolve resolveFunc, d ace.Dialer, ids []string) map[string]int {
	out := map[string]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, raw := range ids {
		id, err := Normalize(raw)
		if err != nil {
			continue
		}
		mu.Lock()
		_, seen := out[id]
		out[id] = -1
		mu.Unlock()
		if seen {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			rctx, cancel := context.WithTimeout(ctx, probeResolveFor)
			desc, err := resolve(rctx, id)
			cancel()
			if err != nil || desc.Torrent != nil {
				return
			}
			n := probeOne(ctx, d, desc)
			mu.Lock()
			out[id] = n
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// probeOne answers for one channel what ProbeJSON does.
func probeOne(ctx context.Context, d ace.Dialer, desc ace.Descriptor) int {
	var mu sync.Mutex
	listed, told := map[netip.AddrPort]bool{}, false
	alive := ace.Alive(ctx, d, desc.InfoHash, func(ctx context.Context, add func([]netip.AddrPort)) {
		ctx, cancel := context.WithTimeout(ctx, probeLookFor)
		defer cancel()
		got := func(peers []netip.AddrPort) {
			mu.Lock()
			told = true
			for _, p := range peers {
				listed[p] = true
			}
			mu.Unlock()
			add(peers)
		}
		var wg sync.WaitGroup
		for _, t := range desc.Trackers[:min(len(desc.Trackers), probeTrackers)] {
			wg.Add(1)
			go func() {
				defer wg.Done()
				// Port 0, as nobody can connect to this device: no one is sent here.
				if peers, err := lookup.announce(ctx, d, t, desc.InfoHash, ace.NewPeerID(), 0, 100); err == nil {
					got(peers)
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := lookup.dht(ctx, d, desc.InfoHash, got); err == nil {
				got(nil)
			}
		}()
		wg.Wait()
	})
	switch {
	case alive:
		return len(listed)
	case told:
		return 0
	}
	return -1
}
