package ace

import (
	"context"
	"sync"
	"time"
)

// UploadOff, as an answer of PeerConfig.UploadLimit, serves no peer: INTERESTED
// is never answered with UNCHOKE and REQUESTs are dropped.
const UploadOff int64 = -1

// uploadLimit is the viewer's choice right now: bytes per second, 0 for no
// limit, UploadOff for none at all. It is asked at every chunk, so a change
// applies to a swarm that is already running.
func (c *PeerConfig) uploadLimit() int64 {
	if c == nil || c.UploadLimit == nil {
		return 0
	}
	return c.UploadLimit()
}

// upBucket shares one upload budget between every peer of a coordinator: a
// token bucket that holds at most a second's worth (or one chunk, if larger).
type upBucket struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
}

// wait returns once n bytes may go out at rate bytes per second.
func (b *upBucket) wait(ctx context.Context, n int, rate int64) error {
	for {
		b.mu.Lock()
		now, r := time.Now(), float64(rate)
		capacity := max(r, float64(n))
		if b.last.IsZero() {
			b.tokens = capacity
		} else {
			b.tokens = min(capacity, b.tokens+now.Sub(b.last).Seconds()*r)
		}
		b.last = now
		if b.tokens >= float64(n) {
			b.tokens -= float64(n)
			b.mu.Unlock()
			return nil
		}
		wait := time.Duration((float64(n) - b.tokens) / r * float64(time.Second))
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}
