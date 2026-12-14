package mobile

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"canalpeer.com/core/ace"
	"canalpeer.com/core/route"
)

// Probing tells whether live channels have anyone in their swarm now, without
// playing them: each channel's descriptor (the device's copies first, like
// playing) and one BEP15 scrape per tracker, which counts a swarm's peers
// without announcing, so nobody is told about this device.

const (
	probeResolvers  = 8               // descriptors looked up at once
	probeResolveFor = 8 * time.Second // per channel
	probeScrapeFor  = 10 * time.Second
	scrapeBatch     = 70 // infohashes in one scrape datagram
)

// ProbeJSON takes a JSON array of content ids and answers a JSON object from
// each id to its swarm's peers now: 0 is nobody, -1 could not be told (an
// unknown channel, a movie, or no tracker answered). Ids that are not valid
// are left out. It blocks for up to about 20 s.
func ProbeJSON(cacheDir, idsJSON string) string {
	var ids []string
	json.Unmarshal([]byte(idsJSON), &ids)
	rc := newChain(cacheDir)
	rc.probing = true
	b, _ := json.Marshal(probe(context.Background(), rc.resolve, route.Dialer(), ids))
	return string(b)
}

type resolveFunc func(ctx context.Context, id string) (ace.Descriptor, error)

type scrapeFunc func(ctx context.Context, d ace.Dialer, tracker string, hs [][20]byte) ([]int, error)

var scrape scrapeFunc = ace.Scrape // tests replace it

func probe(ctx context.Context, resolve resolveFunc, d ace.Dialer, ids []string) map[string]int {
	out := map[string]int{}
	descs := map[string]ace.Descriptor{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, probeResolvers)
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
			sem <- struct{}{}
			defer func() { <-sem }()
			rctx, cancel := context.WithTimeout(ctx, probeResolveFor)
			defer cancel()
			if desc, err := resolve(rctx, id); err == nil && desc.Torrent == nil && len(desc.Trackers) > 0 {
				mu.Lock()
				descs[id] = desc
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	// Every tracker is asked about its channels, scrapeBatch at a time.
	byTracker := map[string][]string{}
	for id, desc := range descs {
		for _, t := range desc.Trackers {
			byTracker[t] = append(byTracker[t], id)
		}
	}
	sctx, cancel := context.WithTimeout(ctx, probeScrapeFor)
	defer cancel()
	for t, all := range byTracker {
		for start := 0; start < len(all); start += scrapeBatch {
			part := all[start:min(start+scrapeBatch, len(all))]
			wg.Add(1)
			go func() {
				defer wg.Done()
				hs := make([][20]byte, len(part))
				for i, id := range part {
					hs[i] = descs[id].InfoHash
				}
				n, err := scrape(sctx, d, t, hs)
				if err != nil {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				for i, id := range part {
					out[id] = max(out[id], n[i]) // the trackers each know part of a swarm
				}
			}()
		}
	}
	wg.Wait()
	return out
}
