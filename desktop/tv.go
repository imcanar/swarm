package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/ipv4"
)

// Send to TV: Swarm and CanalPeer TVs on the LAN advertise _canalpeer._tcp
// over DNS-SD (android TvReceiver.kt) and take POST /play {"id": …} and
// POST /stop (core/mobile/receiver.go), as the iPhone sends them
// (ios/Swarm/SendSheet.swift). Discovery is plain multicast DNS: a PTR query,
// then the SRV and A records the TVs answer with.
//
// Everything here is the LAN's: none of it goes through WARP or a proxy.

// tvTarget is a TV found on the LAN: its advertised name and "ip:port".
type tvTarget struct{ Name, Addr string }

const tvService = "_canalpeer._tcp.local"

// mdnsGroup is where queries go; a variable so a test can answer them itself.
var mdnsGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// DNS record types and the class bits multicast DNS uses.
const (
	typeA       = 1
	typePTR     = 12
	typeSRV     = 33
	classIN     = 1
	unicastBit  = 0x8000 // in a question: answer me directly (QU)
	classMask   = 0x7fff // in an answer, the top bit is cache-flush
	maxDNSLabel = 63
)

// findTVs browses the LAN for wait (or until ctx ends) and returns the TVs
// that answered, sorted by name.
func findTVs(ctx context.Context, wait time.Duration) []tvTarget {
	found := map[string]tvTarget{}
	browseTVs(ctx, wait, func(t tvTarget, gone bool) { // called on this goroutine
		if gone {
			delete(found, t.Name)
		} else {
			found[t.Name] = t
		}
	})
	out := make([]tvTarget, 0, len(found))
	for _, t := range found {
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b tvTarget) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// browseTVs queries every second for wait and calls seen, on its own
// goroutine, for each TV as its answer completes it (gone: it said goodbye). Answers come to the query's own
// port (asked for with the QU bit; a query from a port other than 5353 must be
// answered there) and, when this machine can share port 5353, also to the
// multicast group, for responders that answer only there.
func browseTVs(ctx context.Context, wait time.Duration, seen func(t tvTarget, gone bool)) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	uc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return
	}
	defer uc.Close()
	conns := []net.PacketConn{uc}
	if mdnsGroup.IP.IsMulticast() {
		if mc, err := net.ListenMulticastUDP("udp4", nil, mdnsGroup); err == nil {
			defer mc.Close()
			p := ipv4.NewPacketConn(mc)
			for _, ifi := range multicastInterfaces() {
				p.JoinGroup(&ifi, mdnsGroup) // the default interface has joined already
			}
			conns = append(conns, mc)
		}
	}
	type packet struct {
		b   []byte
		src net.IP
	}
	packets := make(chan packet, 16)
	for _, c := range conns {
		go func() {
			buf := make([]byte, 9000)
			for {
				n, from, err := c.ReadFrom(buf)
				if err != nil {
					return // closed when browsing ends
				}
				ip := net.IP(nil)
				if a, ok := from.(*net.UDPAddr); ok {
					ip = a.IP
				}
				select {
				case packets <- packet{bytes.Clone(buf[:n]), ip}:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() { // the readers end when their socket closes
		<-ctx.Done()
		for _, c := range conns {
			c.SetReadDeadline(time.Now())
		}
	}()

	b := newTVBook(localNets())
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	sendQuery(uc, b.questions())
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			sendQuery(uc, b.questions())
		case p := <-packets:
			rrs, err := parseDNSResponse(p.b)
			if err != nil {
				continue
			}
			for _, ch := range b.add(rrs, p.src) {
				seen(ch.target, ch.gone)
			}
		}
	}
}

// sendQuery sends q out of every interface that does multicast (a laptop on
// Wi-Fi and Ethernet, a VPN that would take the default route), or the
// system's way when it cannot pick.
func sendQuery(c *net.UDPConn, q []byte) {
	if !mdnsGroup.IP.IsMulticast() {
		c.WriteTo(q, mdnsGroup)
		return
	}
	p := ipv4.NewPacketConn(c)
	p.SetMulticastTTL(255) // what multicast DNS expects
	sent := false
	for _, ifi := range multicastInterfaces() {
		if p.SetMulticastInterface(&ifi) == nil {
			if _, err := p.WriteTo(q, nil, mdnsGroup); err == nil {
				sent = true
			}
		}
	}
	if !sent {
		c.WriteTo(q, mdnsGroup)
	}
}

// multicastInterfaces are the interfaces up, with multicast and an IPv4
// address: the receiver listens on IPv4 only.
func multicastInterfaces() []net.Interface {
	all, _ := net.Interfaces()
	var out []net.Interface
	for _, ifi := range all {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				out = append(out, ifi)
				break
			}
		}
	}
	return out
}

// localNets are this machine's IPv4 networks: a TV with an address in one is
// reachable from here, one on another network (a TV's second interface) may not be.
func localNets() []*net.IPNet {
	addrs, _ := net.InterfaceAddrs()
	var out []*net.IPNet
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			out = append(out, n)
		}
	}
	return out
}

// tvBook puts together what the answers say over one browse: which TVs
// there are (PTR), the host and port of each (SRV) and the host's addresses (A).
type tvBook struct {
	nets      []*net.IPNet
	instances map[string]*tvInstance // by lower-case full name
	hosts     map[string][]net.IP    // by lower-case host name
}

type tvInstance struct {
	name     string // as advertised, for the viewer
	host     string // lower-case SRV target
	port     uint16
	from     net.IP // who answered: the address when there is no A record
	reported string // the Addr last reported, "" when none yet
	gone     bool
}

// tvChange is a TV that came, moved, or said goodbye.
type tvChange struct {
	target tvTarget
	gone   bool
}

func newTVBook(nets []*net.IPNet) *tvBook {
	return &tvBook{nets: nets, instances: map[string]*tvInstance{}, hosts: map[string][]net.IP{}}
}

// add takes the records of one response, from src, and returns what changed.
func (b *tvBook) add(rrs []dnsRecord, src net.IP) []tvChange {
	service := strings.ToLower(tvService)
	for _, r := range rrs {
		key := strings.ToLower(r.name.String())
		switch r.typ {
		case typePTR:
			if key != service || !r.target.under(service) {
				continue
			}
			in := b.instance(r.target, src)
			in.gone = r.ttl == 0 // a goodbye
		case typeSRV:
			if !r.name.under(service) {
				continue
			}
			in := b.instance(r.name, src)
			in.host, in.port, in.gone = strings.ToLower(r.target.String()), r.port, r.ttl == 0
		case typeA:
			if !slices.ContainsFunc(b.hosts[key], r.ip.Equal) {
				b.hosts[key] = append(b.hosts[key], r.ip)
			}
		}
	}
	var changes []tvChange
	for _, in := range b.instances {
		switch {
		case in.gone && in.reported != "":
			changes = append(changes, tvChange{tvTarget{in.name, in.reported}, true})
			in.reported = ""
		case in.gone || in.port == 0:
		default:
			ip := b.pick(b.hosts[in.host], in.from)
			if ip == nil {
				continue
			}
			addr := net.JoinHostPort(ip.String(), strconv.Itoa(int(in.port)))
			if addr != in.reported {
				in.reported = addr
				changes = append(changes, tvChange{target: tvTarget{in.name, addr}})
			}
		}
	}
	return changes
}

func (b *tvBook) instance(n dnsName, src net.IP) *tvInstance {
	key := strings.ToLower(n.String())
	in := b.instances[key]
	if in == nil {
		in = &tvInstance{name: n[0]}
		b.instances[key] = in
	}
	if src.To4() != nil {
		in.from = src.To4()
	}
	return in
}

// pick is the address to reach a TV at: an A record on one of this machine's
// networks, else any A record, else whoever answered.
func (b *tvBook) pick(ips []net.IP, from net.IP) net.IP {
	for _, ip := range ips {
		for _, n := range b.nets {
			if n.Contains(ip) {
				return ip
			}
		}
	}
	if len(ips) > 0 {
		return ips[0]
	}
	return from
}

// questions are the next query's: always the TVs (PTR), plus the SRV of a
// TV whose answer lacked it.
func (b *tvBook) questions() []byte {
	qs := []dnsQuestion{{splitName(tvService), typePTR}}
	for _, in := range b.instances {
		if in.port == 0 && !in.gone {
			qs = append(qs, dnsQuestion{append(dnsName{in.name}, splitName(tvService)...), typeSRV})
		}
	}
	return buildQuery(qs)
}

// dnsName is a name as its labels, which may hold any byte, a dot or a space
// included: an advertised TV name is free text ("Juan's T.V.").
type dnsName []string

// String is the name with dots between labels, a dot or backslash inside one
// escaped: a key, never parsed back.
func (n dnsName) String() string {
	esc := strings.NewReplacer(`\`, `\\`, `.`, `\.`)
	parts := make([]string, len(n))
	for i, l := range n {
		parts[i] = esc.Replace(l)
	}
	return strings.Join(parts, ".")
}

// under reports whether n is one label below the name parent (lower-case).
func (n dnsName) under(parent string) bool {
	return len(n) > 1 && strings.ToLower(n[1:].String()) == parent
}

func splitName(s string) dnsName { return strings.Split(s, ".") }

type dnsQuestion struct {
	name dnsName
	typ  uint16
}

// buildQuery is a multicast DNS query: id 0, no flags, the questions asking
// for a direct answer.
func buildQuery(qs []dnsQuestion) []byte {
	b := make([]byte, 12, 512)
	binary.BigEndian.PutUint16(b[4:], uint16(len(qs)))
	for _, q := range qs {
		for _, l := range q.name {
			if len(l) == 0 || len(l) > maxDNSLabel {
				continue
			}
			b = append(b, byte(len(l)))
			b = append(b, l...)
		}
		b = append(b, 0)
		b = binary.BigEndian.AppendUint16(b, q.typ)
		b = binary.BigEndian.AppendUint16(b, classIN|unicastBit)
	}
	return b
}

// dnsRecord is one answer of the kinds browsing needs.
type dnsRecord struct {
	name   dnsName
	typ    uint16
	ttl    uint32
	target dnsName // PTR, SRV
	port   uint16  // SRV
	ip     net.IP  // A
}

var errDNS = errors.New("malformed DNS message")

// parseDNSResponse reads the PTR, SRV and A records of a response, from all
// three sections (answers come with the rest as additional records). Written
// out rather than with x/net's dnsmessage, which refuses a name whose label
// holds a dot, and with it the whole message.
func parseDNSResponse(msg []byte) ([]dnsRecord, error) {
	if len(msg) < 12 || msg[2]&0x80 == 0 { // not a response
		return nil, errDNS
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	rr := int(binary.BigEndian.Uint16(msg[6:])) + int(binary.BigEndian.Uint16(msg[8:])) + int(binary.BigEndian.Uint16(msg[10:]))
	off := 12
	for range qd {
		_, next, err := readName(msg, off)
		if err != nil || next+4 > len(msg) {
			return nil, errDNS
		}
		off = next + 4
	}
	var out []dnsRecord
	for range rr {
		name, next, err := readName(msg, off)
		if err != nil || next+10 > len(msg) {
			return out, errDNS
		}
		typ := binary.BigEndian.Uint16(msg[next:])
		class := binary.BigEndian.Uint16(msg[next+2:]) & classMask
		ttl := binary.BigEndian.Uint32(msg[next+4:])
		size := int(binary.BigEndian.Uint16(msg[next+8:]))
		data := next + 10
		if data+size > len(msg) {
			return out, errDNS
		}
		off = data + size
		if class != classIN {
			continue
		}
		r := dnsRecord{name: name, typ: typ, ttl: ttl}
		switch typ {
		case typeA:
			if size != 4 {
				continue
			}
			r.ip = net.IP(bytes.Clone(msg[data : data+4]))
		case typePTR:
			if r.target, _, err = readName(msg[:data+size], data); err != nil {
				continue
			}
		case typeSRV:
			if size < 7 {
				continue
			}
			r.port = binary.BigEndian.Uint16(msg[data+4:])
			if r.target, _, err = readName(msg[:data+size], data+6); err != nil {
				continue
			}
		default:
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// readName reads the name at off, following compression pointers, and returns
// where the record goes on after it.
func readName(msg []byte, off int) (dnsName, int, error) {
	var name dnsName
	next, jumps, size := -1, 0, 0
	for {
		if off >= len(msg) {
			return nil, 0, errDNS
		}
		c := int(msg[off])
		switch c & 0xc0 {
		case 0x00:
			if c == 0 {
				if next < 0 {
					next = off + 1
				}
				return name, next, nil
			}
			if off+1+c > len(msg) {
				return nil, 0, errDNS
			}
			if size += c + 1; size > 255 {
				return nil, 0, errDNS
			}
			name = append(name, string(msg[off+1:off+1+c]))
			off += 1 + c
		case 0xc0:
			if off+1 >= len(msg) {
				return nil, 0, errDNS
			}
			if jumps++; jumps > 16 { // a loop
				return nil, 0, errDNS
			}
			if next < 0 {
				next = off + 2
			}
			off = int(binary.BigEndian.Uint16(msg[off:]) & 0x3fff)
		default:
			return nil, 0, errDNS
		}
	}
}

// lanClient talks to TVs: directly, never through WARP or a system proxy.
var lanClient = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}

// sendTV asks t to play content id (a 40-hex id; the TV normalizes it).
func sendTV(ctx context.Context, t tvTarget, id string) error {
	body, _ := json.Marshal(map[string]string{"id": id})
	return postTV(ctx, t, "/play", body)
}

// stopTV asks t to stop playing.
func stopTV(ctx context.Context, t tvTarget) error {
	return postTV(ctx, t, "/stop", []byte("{}"))
}

// postTV posts JSON to the TV's receiver. The Host is the TV's ip:port, which
// the receiver takes (an IP literal), and there is no Origin: it refuses
// what a web page could send.
func postTV(ctx context.Context, t tvTarget, path string, body []byte) error {
	if _, _, err := net.SplitHostPort(t.Addr); err != nil {
		return fmt.Errorf("tv %q: bad address %q", t.Name, t.Addr)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+t.Addr+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := lanClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("tv %q: %s %s", t.Name, resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

// tvFinder is the player's tvSender: the TVs on the LAN, kept fresh in the
// background, so TVs answers at once from what is known.
type tvFinder struct {
	every, wait, forget time.Duration // a browse every every, lasting wait; a TV unheard for forget goes
	browse              func(ctx context.Context, wait time.Duration, seen func(tvTarget, bool))
	post                func(ctx context.Context, t tvTarget, path string, body []byte) error

	once sync.Once
	mu   sync.Mutex
	tvs  map[string]tvSeen // by name
}

type tvSeen struct {
	addr string
	at   time.Time
}

func newTVFinder() *tvFinder {
	return &tvFinder{
		every: 30 * time.Second, wait: 3 * time.Second, forget: 75 * time.Second,
		browse: browseTVs, post: postTV,
		tvs: map[string]tvSeen{},
	}
}

// start begins browsing in the background, for as long as ctx lasts; TVs
// starts it too. Safe to repeat.
func (f *tvFinder) start(ctx context.Context) {
	f.once.Do(func() { go f.run(ctx) })
}

func (f *tvFinder) run(ctx context.Context) {
	for {
		f.browse(ctx, f.wait, func(t tvTarget, gone bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if gone {
				delete(f.tvs, t.Name)
			} else {
				f.tvs[t.Name] = tvSeen{t.Addr, time.Now()}
			}
		})
		f.mu.Lock()
		for name, s := range f.tvs {
			if time.Since(s.at) > f.forget { // switched off without a goodbye
				delete(f.tvs, name)
			}
		}
		f.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(f.every):
		}
	}
}

// TVs are the names of the TVs found, sorted; it never waits on the network.
func (f *tvFinder) TVs() []string {
	f.start(context.Background())
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(f.tvs))
	for name := range f.tvs {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Send plays content id on the TV called name.
func (f *tvFinder) Send(name, id string) error {
	body, _ := json.Marshal(map[string]string{"id": id})
	return f.do(name, "/play", body)
}

// Stop stops the TV called name.
func (f *tvFinder) Stop(name string) error { return f.do(name, "/stop", []byte("{}")) }

// do posts to the TV called name. A TV that does not answer may have a new
// address: one quick browse, and a second try if it moved.
func (f *tvFinder) do(name, path string, body []byte) error {
	addr, ok := f.addr(name)
	if !ok {
		return fmt.Errorf("tv %q: not found", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	err := f.post(ctx, tvTarget{name, addr}, path, body)
	cancel()
	var netErr net.Error
	if err == nil || !errors.As(err, &netErr) && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	moved := ""
	f.browse(context.Background(), 1500*time.Millisecond, func(t tvTarget, gone bool) {
		if t.Name == name && !gone && t.Addr != addr {
			moved = t.Addr
		}
	})
	if moved == "" {
		return err
	}
	f.mu.Lock()
	f.tvs[name] = tvSeen{moved, time.Now()}
	f.mu.Unlock()
	ctx, cancel = context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	return f.post(ctx, tvTarget{name, moved}, path, body)
}

func (f *tvFinder) addr(name string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.tvs[name]
	return s.addr, ok
}
