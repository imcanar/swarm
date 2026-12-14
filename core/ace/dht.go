package ace

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/netip"
	"sort"
	"sync"
	"time"
)

// FindPeers looks a swarm up in BitTorrent's DHT (BEP5 get_peers): many
// channels name trackers that are gone, and their peers are only found here.
//
// It only asks. It never announces this device, says it is read-only (BEP43)
// so no node keeps it, and picks a new node id each time. Every question goes
// out through the Dialer, so it follows the VPN like the rest of the core.

const (
	dhtParallel = 16              // questions out at once
	dhtTimeout  = 2 * time.Second // per question: a node that is up answers well within it
	dhtMaxAsked = 120             // nodes asked in one lookup
	dhtClosest  = 8               // BEP5's K: done once the K closest nodes have answered
	dhtMaxPeers = 300
	dhtRemember = 64 // nodes kept to start the next lookup from
)

// dhtRouters are where a first lookup starts. Tests replace it.
var dhtRouters = []string{
	"router.bittorrent.com:6881",
	"dht.transmissionbt.com:6881",
	"router.utorrent.com:6881",
	"dht.libtorrent.org:25401",
}

// ErrDHT is a lookup nobody answered: it says nothing about the swarm.
var ErrDHT = errors.New("no DHT node answered")

type dhtNode struct {
	id   [20]byte
	addr string
}

// dhtKnown are nodes that answered lately, so a lookup needs no router.
var dhtKnown struct {
	sync.Mutex
	nodes []dhtNode
}

// FindPeers answers the peers of infohash known to the DHT, handing each new
// batch to found (which may be nil) as it arrives. It ends when the nodes
// closest to the infohash have answered, or with ctx.
func FindPeers(ctx context.Context, d Dialer, infohash [20]byte, found func([]netip.AddrPort)) ([]netip.AddrPort, error) {
	var self [20]byte
	rand.Read(self[:])

	type answer struct {
		from  dhtNode
		peers []netip.AddrPort
		nodes []dhtNode
		err   error
	}
	var (
		todo    []dhtNode // not asked yet, closest first
		closest []dhtNode // that answered, closest first
		seen    = map[string]bool{}
		have    = map[netip.AddrPort]bool{}
		peers   []netip.AddrPort
		answers = make(chan answer)
		out     = 0
		asked   = 0
		heard   = false
	)
	nearer := func(a, b dhtNode) bool { return dhtNearer(infohash, a.id, b.id) }
	add := func(n dhtNode) {
		if !seen[n.addr] {
			seen[n.addr] = true
			todo = append(todo, n)
		}
	}
	dhtKnown.Lock()
	for _, n := range dhtKnown.nodes {
		add(n)
	}
	dhtKnown.Unlock()
	sort.Slice(todo, func(i, j int) bool { return nearer(todo[i], todo[j]) })
	if len(todo) > dhtParallel/2 {
		todo = todo[:dhtParallel/2]
	}
	for _, r := range dhtRouters { // no id: they sort last, after any known node
		n := dhtNode{addr: r}
		for i := range n.id {
			n.id[i] = ^infohash[i]
		}
		add(n)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // the questions still out are dropped
	for {
		for out < dhtParallel && len(todo) > 0 && asked < dhtMaxAsked && len(peers) < dhtMaxPeers {
			n := todo[0]
			if len(closest) >= dhtClosest && !nearer(n, closest[dhtClosest-1]) {
				break // nobody left could be closer than those that answered
			}
			todo = todo[1:]
			out++
			asked++
			go func() {
				a := answer{from: n}
				a.from.id, a.peers, a.nodes, a.err = dhtAsk(ctx, d, n.addr, self, infohash)
				select {
				case answers <- a:
				case <-ctx.Done():
				}
			}()
		}
		if out == 0 {
			break
		}
		var a answer
		select {
		case a = <-answers:
		case <-ctx.Done():
			if !heard {
				return nil, ErrDHT
			}
			return peers, nil
		}
		out--
		if a.err != nil {
			continue
		}
		heard = true
		closest = append(closest, a.from)
		sort.Slice(closest, func(i, j int) bool { return nearer(closest[i], closest[j]) })
		for _, n := range a.nodes {
			add(n)
		}
		sort.Slice(todo, func(i, j int) bool { return nearer(todo[i], todo[j]) })
		var fresh []netip.AddrPort
		for _, p := range a.peers {
			if !have[p] {
				have[p] = true
				fresh = append(fresh, p)
			}
		}
		if len(fresh) > 0 {
			peers = append(peers, fresh...)
			if found != nil {
				found(fresh)
			}
		}
	}
	if !heard {
		return nil, ErrDHT
	}
	dhtKeep(closest)
	return peers, nil
}

// dhtKeep remembers nodes that answered, the newest first.
func dhtKeep(nodes []dhtNode) {
	dhtKnown.Lock()
	defer dhtKnown.Unlock()
	seen := map[string]bool{}
	var keep []dhtNode
	for _, n := range append(nodes, dhtKnown.nodes...) {
		if !seen[n.addr] && len(keep) < dhtRemember {
			seen[n.addr] = true
			keep = append(keep, n)
		}
	}
	dhtKnown.nodes = keep
}

// dhtNearer reports whether a is closer to target than b (BEP5: XOR distance).
func dhtNearer(target, a, b [20]byte) bool {
	for i := range target {
		if x, y := a[i]^target[i], b[i]^target[i]; x != y {
			return x < y
		}
	}
	return false
}

// dhtAsk sends one get_peers question and reads its answer.
func dhtAsk(ctx context.Context, d Dialer, addr string, self, infohash [20]byte) (id [20]byte, peers []netip.AddrPort, nodes []dhtNode, err error) {
	ctx, cancel := context.WithTimeout(ctx, dhtTimeout)
	defer cancel()
	conn, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		return id, nil, nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()

	txn := binary.BigEndian.AppendUint32(nil, randUint32())
	var q bytes.Buffer
	q.WriteString("d1:ad2:id20:")
	q.Write(self[:])
	q.WriteString("9:info_hash20:")
	q.Write(infohash[:])
	q.WriteString("e1:q9:get_peers2:roi1e1:t4:")
	q.Write(txn)
	q.WriteString("1:y1:qe")
	if _, err := conn.Write(q.Bytes()); err != nil {
		return id, nil, nil, err
	}
	buf := make([]byte, 4096)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return id, nil, nil, err
		}
		v, err := Decode(buf[:n])
		if err != nil {
			continue
		}
		m, _ := v.(map[string]any)
		if t, _ := m["t"].([]byte); !bytes.Equal(t, txn) {
			continue // not the answer to this question
		}
		r, ok := m["r"].(map[string]any)
		rid, _ := r["id"].([]byte)
		if !ok || len(rid) != 20 {
			return id, nil, nil, errors.New("DHT error answer")
		}
		copy(id[:], rid)
		values, _ := r["values"].([]any)
		for _, v := range values {
			if b, _ := v.([]byte); len(b) == 6 {
				if p := compactPeer(b); dialablePeer(p) {
					peers = append(peers, p)
				}
			}
		}
		compact, _ := r["nodes"].([]byte)
		for ; len(compact) >= 26; compact = compact[26:] {
			if p := compactPeer(compact[20:26]); dialablePeer(p) {
				nodes = append(nodes, dhtNode{id: [20]byte(compact[:20]), addr: p.String()})
			}
		}
		return id, peers, nodes, nil
	}
}

// compactPeer reads BEP23's 6 bytes: an IPv4 address and a port.
func compactPeer(b []byte) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[:4])), binary.BigEndian.Uint16(b[4:6]))
}
