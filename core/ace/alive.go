package ace

import (
	"context"
	"io"
	"net/netip"
	"sync"
	"time"
)

const (
	aliveParallel = 24              // peers dialled at once
	aliveDial     = 4 * time.Second // per peer, its handshake included
)

// Alive reports whether a channel can be watched now: whether any peer handed
// to add completes the handshake for its infohash. Trackers and the DHT keep
// listing peers long after they left, and those hang up instead, so a count
// of peers says nothing. It stops at the first one that answers.
//
// find is called once, and looks for peers until it returns or its ctx ends.
func Alive(ctx context.Context, d Dialer, infohash [20]byte, find func(ctx context.Context, add func([]netip.AddrPort))) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu    sync.Mutex
		seen  = map[netip.AddrPort]bool{}
		wg    sync.WaitGroup
		slots = make(chan struct{}, aliveParallel)
		found bool
	)
	id := NewPeerID()
	find(ctx, func(peers []netip.AddrPort) {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range peers {
			if seen[p] {
				continue
			}
			seen[p] = true
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case slots <- struct{}{}:
					defer func() { <-slots }()
				case <-ctx.Done():
					return
				}
				if shakes(ctx, d, p, infohash, id) {
					mu.Lock()
					found = true
					mu.Unlock()
					cancel()
				}
			}()
		}
	})
	wg.Wait()
	return found
}

// shakes reports whether a peer answers the handshake for infohash.
func shakes(ctx context.Context, d Dialer, p netip.AddrPort, infohash, id [20]byte) bool {
	ctx, cancel := context.WithTimeout(ctx, aliveDial)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", p.String())
	if err != nil {
		return false
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()
	if _, err := conn.Write(BuildHandshake(infohash, id)); err != nil {
		return false
	}
	b := make([]byte, HandshakeLen)
	if _, err := io.ReadFull(conn, b); err != nil {
		return false
	}
	hs, err := ParseHandshake(b)
	return err == nil && hs.Protocol == PSTR && hs.InfoHash == infohash
}
