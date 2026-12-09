package ace

import (
	"context"
	"testing"
	"time"
)

// The bucket lets a second's worth out at once, then holds to the rate.
func TestUpBucketRate(t *testing.T) {
	var b upBucket
	ctx := context.Background()
	start := time.Now()
	for i := 0; i < 3; i++ { // 3 × 50 kB at 100 kB/s: the first 100 kB at once, the rest after ~0.5 s
		if err := b.wait(ctx, 50_000, 100_000); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 400*time.Millisecond || d > 2*time.Second {
		t.Fatalf("took %v, want about 0.5 s", d)
	}
}

// A chunk larger than a second's worth still goes, and a cancel ends the wait.
func TestUpBucketBigChunkAndCancel(t *testing.T) {
	var b upBucket
	if err := b.wait(context.Background(), 300_000, 100_000); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.wait(ctx, 300_000, 100_000); err == nil {
		t.Fatal("a cancelled wait returned no error")
	}
}

func TestUploadLimitDefault(t *testing.T) {
	var c *PeerConfig
	if c.uploadLimit() != 0 {
		t.Fatal("no config should mean no limit")
	}
	if (&PeerConfig{UploadLimit: func() int64 { return UploadOff }}).uploadLimit() != UploadOff {
		t.Fatal("the config's answer was not used")
	}
}
