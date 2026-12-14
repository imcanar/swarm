package ace

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

// fakeDHT is one DHT node: it knows some nodes and some peers.
type fakeDHT struct {
	conn  net.PacketConn
	id    [20]byte
	nodes []*fakeDHT
	peers []netip.AddrPort
	mu    sync.Mutex
	asked []map[string]any
}

func startFakeDHT(t *testing.T, id byte) *fakeDHT {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDHT{conn: conn, id: [20]byte{id}}
	t.Cleanup(func() { conn.Close() })
	return f
}

func compactAddr(p netip.AddrPort) string {
	a := p.Addr().As4()
	return string(append(a[:], byte(p.Port()>>8), byte(p.Port())))
}

func (f *fakeDHT) addr() netip.AddrPort { return netip.MustParseAddrPort(f.conn.LocalAddr().String()) }

func (f *fakeDHT) serve() {
	buf := make([]byte, 2048)
	for {
		n, from, err := f.conn.ReadFrom(buf)
		if err != nil {
			return
		}
		v, err := Decode(buf[:n])
		if err != nil {
			continue
		}
		q := v.(map[string]any)
		f.mu.Lock()
		f.asked = append(f.asked, q)
		f.mu.Unlock()
		r := map[string]any{"id": string(f.id[:])}
		if len(f.peers) > 0 {
			var vs []any
			for _, p := range f.peers {
				vs = append(vs, compactAddr(p))
			}
			r["values"] = vs
		}
		nodes := ""
		for _, o := range f.nodes {
			nodes += string(o.id[:]) + compactAddr(o.addr())
		}
		r["nodes"] = nodes
		stray, _ := Encode(map[string]any{"t": "zzzz", "y": "r", "r": r})
		f.conn.WriteTo(stray, from) // an answer to something else is passed over
		b, _ := Encode(map[string]any{"t": q["t"], "y": "r", "r": r})
		f.conn.WriteTo(b, from)
	}
}

func useDHTRouters(t *testing.T, addrs ...string) {
	old := dhtRouters
	forget := func() { dhtKnown.Lock(); dhtKnown.nodes = nil; dhtKnown.Unlock() }
	dhtRouters = addrs
	forget()
	t.Cleanup(func() { dhtRouters = old; forget() })
}

func TestFindPeersWalksToTheSwarm(t *testing.T) {
	allowLoopbackPeers(t)
	router, mid, holder := startFakeDHT(t, 0x00), startFakeDHT(t, 0x80), startFakeDHT(t, 0xc2)
	router.nodes, mid.nodes = []*fakeDHT{mid}, []*fakeDHT{holder, router}
	want := netip.MustParseAddrPort("9.9.9.9:8621")
	holder.peers = []netip.AddrPort{want, want, netip.MustParseAddrPort("1.2.3.4:0")}
	for _, f := range []*fakeDHT{router, mid, holder} {
		go f.serve()
	}
	useDHTRouters(t, router.addr().String())

	var found []netip.AddrPort
	got, err := FindPeers(context.Background(), &net.Dialer{}, testIH, func(p []netip.AddrPort) { found = append(found, p...) })
	if err != nil || len(got) != 1 || got[0] != want || len(found) != 1 {
		t.Fatalf("got %v, found %v, %v", got, found, err)
	}
	holder.mu.Lock()
	defer holder.mu.Unlock()
	q := holder.asked[0]
	a := q["a"].(map[string]any)
	if string(q["q"].([]byte)) != "get_peers" || q["ro"] != int64(1) || string(a["info_hash"].([]byte)) != string(testIH[:]) {
		t.Errorf("asked %v", q)
	}
	for _, q := range holder.asked {
		if string(q["q"].([]byte)) != "get_peers" {
			t.Errorf("sent %s: it must only ask", q["q"])
		}
	}
}

func TestFindPeersNobodyAnswers(t *testing.T) {
	silent := startFakeDHT(t, 1)
	useDHTRouters(t, silent.addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := FindPeers(ctx, &net.Dialer{}, testIH, nil); !errors.Is(err, ErrDHT) {
		t.Fatalf("err = %v", err)
	}
}

// shaker listens as a peer does: answering the handshake for ih, or hanging
// up as one that left the swarm.
func shaker(t *testing.T, answer bool, ih [20]byte) netip.AddrPort {
	t.Helper()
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
			io.ReadFull(c, make([]byte, HandshakeLen))
			if answer {
				c.Write(BuildHandshake(ih, NewPeerID()))
			}
			c.Close()
		}
	}()
	return netip.MustParseAddrPort(ln.Addr().String())
}

func TestAlive(t *testing.T) {
	gone, other, good := shaker(t, false, testIH), shaker(t, true, [20]byte{9}), shaker(t, true, testIH)
	alive := func(peers ...netip.AddrPort) bool {
		return Alive(context.Background(), &net.Dialer{}, testIH, func(_ context.Context, add func([]netip.AddrPort)) { add(peers) })
	}
	if alive() || alive(gone, other) {
		t.Error("alive with nobody answering")
	}
	if !alive(gone, other, good) {
		t.Error("not alive with a peer answering")
	}
}
