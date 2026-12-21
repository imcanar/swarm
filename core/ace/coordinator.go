package ace

import (
	"bytes"
	"math"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// Tuning holds the live-window knobs, calibrated by hand on the Python client.
// The real network will move them, so they stay configurable.
type Tuning struct {
	BufferDepth    int           // pieces between the playback front and the live edge (latency vs smoothness)
	RequestAhead   int           // request missing chunks this many pieces ahead of the front
	SkipAfter      int           // skip a stuck piece once this many later pieces are ready
	MaxLag         int           // fallen this far behind live: jump forward to BufferDepth again
	AssignCooldown time.Duration // don't hand the same chunk to another peer within this
}

func DefaultTuning() Tuning {
	return Tuning{
		BufferDepth:    12,
		RequestAhead:   24, // past SkipAfter: the skip needs that many complete with some still missing
		SkipAfter:      16,
		MaxLag:         48,
		AssignCooldown: 1500 * time.Millisecond,
	}
}

// soloist is the one peer a piece is being fetched from again. Without one
// yet (at is zero) nobody's chunks of it are taken.
type soloist struct {
	src string
	at  time.Time // its last chunk, or when it was given the piece
}

// soloFor is how long a soloist may stay silent before another peer gets the
// piece.
const soloFor = 3 * time.Second

type ChunkRef struct {
	Piece int64
	Chunk int
}

// assignment is who a chunk was last handed to, and the peer before: a reply
// that arrives past AssignCooldown, after the chunk went to another, is still
// the chunk we asked for.
type assignment struct {
	at        time.Time
	src, prev string
}

// Coordinator tracks the live edge and the received chunks, tells peers which
// chunks to (re-)request, and writes the reassembled window out in order.
//
// Playing a few pieces BEHIND the live edge (BufferDepth) leaves time to fill
// every chunk of a piece before it is due, so pieces complete instead of
// leaving gaps. Peers re-request missing chunks until complete; only a truly
// stuck piece is skipped.
type Coordinator struct {
	out     func([]byte)
	tune    Tuning
	npp     int
	now     func() time.Time
	mu      sync.Mutex
	reasm   *Reassembler
	edge    int64 // highest piece any peer claims
	trusted int64 // the edge two peers agree on (see NoteEdge)
	lone    bool  // trusted was last moved by a lone peer, unconfirmed
	// peerEdge holds each session's claim, grouped by voter (the peer's IP):
	// one host on several ports is one vote, and one of its sessions ending
	// leaves the others' claims standing.
	peerEdge map[string]map[string]int64
	chunkLen int
	synced   bool
	written  int64
	skipped  int64
	played   int64 // the piece after the last one written out
	rejected int64 // pieces that failed their signature
	// solo holds the pieces that failed their signature, each fetched again
	// from one peer alone: a second failure then names the liar.
	solo map[int64]*soloist
	// assigned records when each chunk was last handed to some peer, which is
	// how many peers calling Wanted split the window between them, and to
	// whom: a peer's chunk is only taken if it was asked of that peer.
	assigned map[ChunkRef]assignment

	seed     *seedStore   // the recent pieces, raw, to pass on
	shares   func() bool  // whether anything is passed on; nil for always
	uploaded atomic.Int64 // PIECE payload bytes sent to peers
	up       upBucket     // the upload budget all peers share, when limited
}

// NewCoordinator writes in-order TS to out, starting at the first TS sync. out
// is called with the coordinator's lock held, so it must not block for long.
func NewCoordinator(out func([]byte), pieceLen, chunkLen, sigLen int, t Tuning) *Coordinator {
	return &Coordinator{
		out:      out,
		tune:     t,
		npp:      max(1, pieceLen/chunkLen),
		now:      time.Now,
		reasm:    NewReassembler(pieceLen, chunkLen, sigLen),
		edge:     -1,
		trusted:  -1,
		peerEdge: map[string]map[string]int64{},
		chunkLen: chunkLen,
		assigned: map[ChunkRef]assignment{},
		solo:     map[int64]*soloist{},
		seed:     newSeedStore(max(1, pieceLen/chunkLen)),
	}
}

// StartAt pins playback to a piece, instead of BufferDepth behind the live
// edge: a successor continues where the previous ingestor was. If that turns
// out to be too far behind live, the MaxLag resync still applies.
func (c *Coordinator) StartAt(piece int64) {
	c.mu.Lock()
	c.reasm.SetStart(piece)
	c.mu.Unlock()
}

// NoteEdge records the newest piece a peer advertises (HAVE, ext-handshake
// max_piece). src identifies the peer session: "ip:port" for real peers, whose
// IP is the voter (see voterOf).
//
// Two edges come out of it:
//   - edge, the highest anyone claims, bounds what is requested. That is safe
//     with a liar among the peers, because each peer is only asked for pieces
//     inside its own advertised window: a lie only misleads requests to the liar.
//   - trusted, the second-highest of the peers' claims, decides where playback
//     starts and where a too-far-behind stream jumps to: the two decisions one
//     lying peer could otherwise poison, freezing the channel on pieces nobody
//     holds. With a single peer there is nobody to confirm it, and it is trusted.
//
// Measured on a live channel: a "second-highest" edge alone stalls the stream
// when one peer leaves and the only one sending HAVEs is the seeder, since the
// others only state max_piece once, at the handshake.
func (c *Coordinator) NoteEdge(src string, piece int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := voterOf(src)
	sessions := c.peerEdge[v]
	prev, known := sessions[src]
	if piece < 0 || piece > maxPiece || known && piece <= prev || sessions == nil && len(c.peerEdge) >= maxEdgeSources {
		return
	}
	if sessions == nil {
		sessions = map[string]int64{}
		c.peerEdge[v] = sessions
	}
	sessions[src] = piece
	c.updateEdges()
}

// Forget drops a peer session that went away from the edge vote. Its voter
// keeps voting while another of its sessions is alive.
func (c *Coordinator) Forget(src string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := voterOf(src)
	delete(c.peerEdge[v], src)
	if len(c.peerEdge[v]) == 0 {
		delete(c.peerEdge, v)
	}
}

// voterOf is who casts src's vote on the edge: the IP of an "ip:port", or src
// itself. Ports are free to open, so counting them would let one host outvote
// the rest.
func voterOf(src string) string {
	if ap, err := netip.ParseAddrPort(src); err == nil {
		return ap.Addr().Unmap().String()
	}
	return src
}

// maxLoneJump is how far a single unconfirmed peer may move the trusted edge
// at once: about a day of one-second pieces.
const maxLoneJump = 1 << 16

// maxEdgeSources bounds the vote's bookkeeping; MaxPeers is far below it.
const maxEdgeSources = 4096

// maxPiece is past any real live channel (35,000 years of one-second pieces):
// a claim beyond it is a lie, and would overflow the window arithmetic.
const maxPiece = 1 << 40

// addSat is a+b for b >= 0, saturating instead of overflowing.
func addSat(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func (c *Coordinator) updateEdges() {
	first, second := int64(-1), int64(-1)
	for _, sessions := range c.peerEdge {
		v := int64(-1)
		for _, e := range sessions {
			v = max(v, e)
		}
		if v > first {
			first, second = v, first
		} else if v > second {
			second = v
		}
	}
	if len(c.peerEdge) == 1 {
		second = first
		// Nobody confirms a lone peer: it may move the edge on (far, after the
		// process slept), but not by more than a day of pieces, which would
		// pin playback for good on pieces nobody holds (and the next swarm
		// with it, through StartPiece).
		// shortcut: a lone liar within maxLoneJump still freezes this swarm;
		// the session replaces a swarm that stalls, and the next one starts
		// from what really played (Stats.Played), not from here.
		if c.trusted >= 0 && first > c.trusted+maxLoneJump {
			second = c.trusted
		}
		if second > c.trusted {
			c.lone = true
		}
	} else if c.lone && second >= 0 && second < c.trusted-maxLoneJump && c.played == 0 {
		// The first peer alone set the edge, and nothing it pointed at ever
		// played: peers that agree on one far below it outvote it. Without
		// this a lying first peer freezes the swarm for good.
		c.trusted = second
		c.lone = false
		if front, started := c.reasm.Front(); started && front > second {
			for _, p := range c.reasm.Reset() {
				c.seed.drop(p)
			}
			clear(c.solo)
			c.synced = false
		}
	} else if c.trusted >= 0 && second > c.trusted+maxLoneJump {
		// Two hosts agreeing on a jump of over a day of pieces lie together
		// (a live edge moves a piece a second), and would pin playback on
		// pieces nobody holds, as a lone liar would: their claims are set
		// aside, and the highest one within reach moves the edge on,
		// unconfirmed, as a lone peer's would.
		// shortcut: liars stepping up within maxLoneJump still get through;
		// the session replaces a swarm that stalls.
		reach := c.trusted
		for _, sessions := range c.peerEdge {
			for _, e := range sessions {
				if e <= c.trusted+maxLoneJump {
					reach = max(reach, e)
				}
			}
		}
		if reach > c.trusted {
			c.trusted, c.lone = reach, true
		}
		c.edge = max(c.edge, first)
		return
	}
	if second > c.trusted && len(c.peerEdge) > 1 {
		c.lone = false
	}
	// Both only move forward, but for the case above.
	c.trusted = max(c.trusted, second)
	c.edge = max(c.edge, first)
}

// Sink takes one received chunk. It returns false for a chunk no honest peer
// sends (wrong size), and the caller should drop that peer: holding oversized
// chunks of pieces that never complete is a memory exhaustion attack.
func (c *Coordinator) Sink(piece int64, chunk int, data []byte) bool {
	ok, _ := c.sink("", Piece{Index: piece, Chunk: chunk, Data: data})
	return ok
}

// Take is Sink for a chunk from the peer src, plus Keep when the chunk was
// stored: one outside the window, or not asked of src, is never passed on, so
// a peer cannot fill the seed store with junk. It also returns false when src
// alone sent a piece that failed its signature, or sent a chunk nobody asked
// it for.
func (c *Coordinator) Take(src string, p Piece) bool {
	ok, _ := c.sink(src, p)
	return ok
}

// sink stores a chunk; from a peer (src not empty), only one handed to it by
// WantedBy, and it is kept to pass on under the same lock, so the seed store
// holds exactly the chunks the reassembler verifies.
func (c *Coordinator) sink(src string, p Piece) (ok, stored bool) {
	piece, chunk, data := p.Index, p.Chunk, p.Data
	if len(data) != c.chunkLen {
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.edge < 0 || piece > c.edge {
		return true, false // nobody advertised it: unrequested, not stored
	}
	front, started := c.reasm.Front()
	switch {
	case !started:
		// pin playback a buffer's depth behind the live edge
		c.reasm.SetStart(max(0, c.trusted-int64(c.tune.BufferDepth)))
	case c.trusted-front > int64(c.tune.MaxLag):
		// drifted too far behind live: jump forward (stay current, one glitch)
		c.reasm.ResyncTo(max(0, c.trusted-int64(c.tune.BufferDepth)))
		c.skipped++
		c.synced = false // the next piece starts mid-packet
	}
	if front, _ := c.reasm.Front(); piece > addSat(front, 2*int64(c.tune.RequestAhead)) {
		return true, false // far past anything requested: an honest peer does not send it
	}
	solo := c.solo[piece]
	if solo != nil {
		if solo.at.IsZero() || solo.src != src {
			return true, false // asked of several peers before it failed: late
		}
	}
	if src != "" {
		if !c.reasm.Wants(piece, chunk) {
			return true, false // held already, complete or behind: a late duplicate
		}
		a, asked := c.assigned[ChunkRef{piece, chunk}]
		if !asked {
			return false, false // pushed unasked: no honest peer does that
		}
		if a.src != src && a.prev != src {
			return true, false // asked long ago, and of others since: late
		}
	}
	if solo != nil {
		solo.at = c.now()
	}
	took := c.reasm.Wants(piece, chunk)
	done, bad := c.reasm.Add(piece, chunk, data)
	if bad {
		c.rejected++
		c.seed.drop(piece)
		for pi := range c.solo {
			if pi < front {
				delete(c.solo, pi)
			}
		}
		c.solo[piece] = &soloist{} // whoever asks next fetches all of it
		// Sent by several peers, any of them may have lied; sent by one, it did.
		return solo == nil, false
	}
	if !took {
		return true, false
	}
	if src != "" {
		c.Keep(p)
	}
	if done != nil {
		delete(c.solo, piece)
	}
	pieces := c.reasm.Drain(c.tune.SkipAfter)
	if len(pieces) > 0 {
		c.played, _ = c.reasm.Front()
	}
	for _, p := range pieces {
		if p == nil { // a skipped gap: the piece after it starts mid-packet
			c.skipped++
			c.synced = false
			continue
		}
		if !c.synced {
			o := FindTSSync(p, 8)
			if o < 0 {
				continue // not enough bytes to lock sync yet
			}
			p = p[o:]
			c.synced = true
			// After a gap, finish the packet it cut short: the stream stays
			// on the 188-byte grid for players that do not hunt for sync.
			if rem := c.written % TSPacket; rem != 0 {
				pad := bytes.Repeat([]byte{0xff}, int(TSPacket-rem))
				c.out(pad)
				c.written += int64(len(pad))
			}
		}
		c.out(p)
		c.written += int64(len(p))
	}
	return true, true
}

// Wanted returns up to limit (piece, chunk) pairs still missing in the playback
// window, restricted to the pieces this peer holds ([peerMin, peerMax]; -1 means
// unbounded). Only the returned chunks are marked handed out, each to one peer
// per AssignCooldown, so many peers calling this split the window between them
// instead of all grabbing it.
func (c *Coordinator) Wanted(peerMin, peerMax int64, limit int) []ChunkRef {
	return c.WantedBy("", peerMin, peerMax, limit)
}

// WantedBy is Wanted for the peer src. A piece that failed its signature goes
// to one peer at a time, whole.
func (c *Coordinator) WantedBy(src string, peerMin, peerMax int64, limit int) []ChunkRef {
	c.mu.Lock()
	defer c.mu.Unlock()
	front, started := c.reasm.Front()
	if !started {
		if c.trusted < 0 {
			return nil
		}
		front = max(0, c.trusted-int64(c.tune.BufferDepth))
	}
	start := front
	hi := min(c.edge, addSat(front, int64(c.tune.RequestAhead)))
	if peerMax >= 0 {
		hi = min(hi, peerMax)
	}
	if peerMin >= 0 {
		front = max(front, peerMin)
	}
	now := c.now()
	// Peers poll at a steady pace: without a head start for the others, one
	// that never delivers can be first to ask again every time, and starve
	// the peers that would.
	others := c.sessions() > 1
	var want []ChunkRef
	for pi := front; pi <= hi && len(want) < limit; pi++ {
		if c.reasm.Complete(pi) {
			continue
		}
		if solo := c.solo[pi]; solo != nil && solo.src != src || solo != nil && solo.at.IsZero() {
			if !solo.at.IsZero() && now.Sub(solo.at) < soloFor {
				continue
			}
			// src takes it over, from nothing: what is held came from another.
			c.reasm.Drop(pi)
			c.seed.drop(pi)
			for ci := 0; ci < c.npp; ci++ {
				delete(c.assigned, ChunkRef{pi, ci})
			}
			*solo = soloist{src: src, at: now}
		}
		for ci := 0; ci < c.npp && len(want) < limit; ci++ {
			ref := ChunkRef{pi, ci}
			if c.reasm.Has(pi, ci) {
				continue
			}
			a, ok := c.assigned[ref]
			if ok && now.Sub(a.at) < c.tune.AssignCooldown {
				continue // recently handed to another peer; let it try
			}
			if ok && a.src == src && others && c.solo[pi] == nil && now.Sub(a.at) < c.tune.AssignCooldown*3/2 {
				continue // src did not deliver it: the others choose first
			}
			if a.src != src {
				a.prev = a.src
			}
			a.at, a.src = now, src
			c.assigned[ref] = a
			want = append(want, ref)
		}
	}
	if len(c.assigned) > 100000 { // bound the bookkeeping
		// Pieces behind playback are never taken again; the rest go once no
		// reply can still be on its way (a peer silent this long is dropped).
		for ref, a := range c.assigned {
			if ref.Piece < start || now.Sub(a.at) > time.Minute {
				delete(c.assigned, ref)
			}
		}
	}
	return want
}

// sessions is how many connected peers have claimed an edge.
func (c *Coordinator) sessions() int {
	n := 0
	for _, s := range c.peerEdge {
		n += len(s)
	}
	return n
}

// Stats is a snapshot for status reporting.
type CoordinatorStats struct {
	Edge, Front  int64
	BytesWritten int64
	Skips        int64
	Played       int64 // the piece after the last one written out; 0 before any
	Rejected     int64 // pieces that failed their signature
	Pending      int
}

func (c *Coordinator) Stats() CoordinatorStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	front, _ := c.reasm.Front()
	return CoordinatorStats{Edge: c.edge, Front: front, BytesWritten: c.written, Skips: c.skipped, Played: c.played, Rejected: c.rejected, Pending: c.reasm.Pending()}
}
