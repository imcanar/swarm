package mobile

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"canalpeer.com/core/ace"
)

func TestProbe(t *testing.T) {
	live, empty, unknown, movie := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)
	resolve := func(_ context.Context, id string) (ace.Descriptor, error) {
		switch id {
		case live:
			return ace.Descriptor{InfoHash: [20]byte{1}, Trackers: []string{"udp://t1", "udp://t2"}}, nil
		case empty:
			return ace.Descriptor{InfoHash: [20]byte{2}, Trackers: []string{"udp://t1"}}, nil
		case movie:
			return ace.Descriptor{Torrent: []byte("x"), Trackers: []string{"udp://t1"}}, nil
		}
		return ace.Descriptor{}, ace.ErrNotFound
	}
	old := scrape
	defer func() { scrape = old }()
	scrape = func(_ context.Context, _ ace.Dialer, tracker string, hs [][20]byte) ([]int, error) {
		if tracker == "udp://t2" { // knows more of the live swarm
			return []int{5}, nil
		}
		n := make([]int, len(hs))
		for i, h := range hs {
			if h[0] == 1 {
				n[i] = 2
			}
		}
		return n, nil
	}
	got := probe(context.Background(), resolve, &net.Dialer{}, []string{live, empty, unknown, movie, "acestream://" + live, "junk"})
	want := map[string]int{live: 5, empty: 0, unknown: -1, movie: -1}
	if len(got) != len(want) {
		t.Fatalf("probe = %v, want %v", got, want)
	}
	for id, n := range want {
		if got[id] != n {
			t.Errorf("%s: %d peers, want %d", id[:1], got[id], n)
		}
	}

	// No tracker answers: nothing can be told.
	scrape = func(context.Context, ace.Dialer, string, [][20]byte) ([]int, error) {
		return nil, errors.New("timeout")
	}
	if got := probe(context.Background(), resolve, &net.Dialer{}, []string{live}); got[live] != -1 {
		t.Errorf("silent trackers: %d", got[live])
	}
}
