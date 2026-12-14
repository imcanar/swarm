package mobile

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"

	"canalpeer.com/core/ace"
)

// Peers that are listed and hang up do not make a channel "on": one must answer.
func TestProbe(t *testing.T) {
	onTracker, onDHT := strings.Repeat("a", 40), strings.Repeat("b", 40)
	gone, empty := strings.Repeat("c", 40), strings.Repeat("d", 40)
	unknown, movie, silent := strings.Repeat("e", 40), strings.Repeat("f", 40), strings.Repeat("1", 40)
	resolve := func(_ context.Context, id string) (ace.Descriptor, error) {
		switch id {
		case unknown:
			return ace.Descriptor{}, ace.ErrNotFound
		case movie:
			return ace.Descriptor{Torrent: []byte("x"), Trackers: []string{"udp://t"}}, nil
		}
		return ace.Descriptor{InfoHash: [20]byte{id[0]}, Trackers: []string{"udp://t"}}, nil
	}
	peer := func(answers bool) netip.AddrPort {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				b := make([]byte, ace.HandshakeLen)
				if _, err := io.ReadFull(c, b); err == nil && answers {
					c.Write(b)
				}
				c.Close()
			}
		}()
		return netip.MustParseAddrPort(ln.Addr().String())
	}
	good, bad := peer(true), peer(false)
	old := lookup
	t.Cleanup(func() { lookup = old })
	lookup.announce = func(_ context.Context, _ ace.Dialer, _ string, ih, _ [20]byte, port uint16, _ int) ([]netip.AddrPort, error) {
		if port != 0 {
			t.Errorf("announced port %d: other peers would be sent here", port)
		}
		switch ih[0] {
		case 'a':
			return []netip.AddrPort{good}, nil
		case 'c':
			return []netip.AddrPort{bad}, nil
		}
		return nil, errors.New("timeout")
	}
	lookup.dht = func(_ context.Context, _ ace.Dialer, ih [20]byte, found func([]netip.AddrPort)) ([]netip.AddrPort, error) {
		switch ih[0] {
		case 'b':
			found([]netip.AddrPort{good})
		case '1':
			return nil, ace.ErrDHT
		}
		return nil, nil
	}
	got := probe(context.Background(), resolve, &net.Dialer{},
		[]string{onTracker, onDHT, gone, empty, unknown, movie, silent, "acestream://" + onTracker, "junk"})
	want := map[string]int{onTracker: 1, onDHT: 1, gone: 0, empty: 0, unknown: -1, movie: -1, silent: -1}
	if len(got) != len(want) {
		t.Fatalf("probe = %v, want %v", got, want)
	}
	for id, n := range want {
		if got[id] != n {
			t.Errorf("%s: %d, want %d", id[:1], got[id], n)
		}
	}
}
