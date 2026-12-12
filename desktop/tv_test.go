package main

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"canalpeer.com/core/mobile"
)

// dnsAnswer builds a response by hand: dnsmessage could not write a TV name
// with a dot in it. Names after the first are compressed against it where they end alike.
type dnsAnswer struct {
	b     []byte
	names map[string]int // full name -> offset, for compression
}

func newDNSAnswer(questions int) *dnsAnswer {
	a := &dnsAnswer{b: make([]byte, 12), names: map[string]int{}}
	a.b[2] = 0x84 // a response, authoritative
	binary.BigEndian.PutUint16(a.b[4:], uint16(questions))
	return a
}

func (a *dnsAnswer) name(n dnsName) {
	for i := range n {
		key := n[i:].String()
		if off, ok := a.names[key]; ok {
			a.b = binary.BigEndian.AppendUint16(a.b, 0xc000|uint16(off))
			return
		}
		a.names[key] = len(a.b)
		a.b = append(a.b, byte(len(n[i])))
		a.b = append(a.b, n[i]...)
	}
	a.b = append(a.b, 0)
}

func (a *dnsAnswer) question(n dnsName, typ uint16) {
	a.name(n)
	a.b = binary.BigEndian.AppendUint16(a.b, typ)
	a.b = binary.BigEndian.AppendUint16(a.b, classIN)
}

// record appends one answer; data writes its rdata.
func (a *dnsAnswer) record(n dnsName, typ uint16, ttl uint32, data func()) {
	a.name(n)
	a.b = binary.BigEndian.AppendUint16(a.b, typ)
	a.b = binary.BigEndian.AppendUint16(a.b, classIN|0x8000) // cache-flush, as responders set it
	a.b = binary.BigEndian.AppendUint32(a.b, ttl)
	at := len(a.b)
	a.b = append(a.b, 0, 0)
	data()
	binary.BigEndian.PutUint16(a.b[at:], uint16(len(a.b)-at-2))
	binary.BigEndian.PutUint16(a.b[6:], binary.BigEndian.Uint16(a.b[6:])+1)
}

func (a *dnsAnswer) ptr(target dnsName, ttl uint32) {
	a.record(splitName(tvService), typePTR, ttl, func() { a.name(target) })
}

func (a *dnsAnswer) srv(instance, host dnsName, port uint16) {
	a.record(instance, typeSRV, 120, func() {
		a.b = append(a.b, 0, 0, 0, 0)
		a.b = binary.BigEndian.AppendUint16(a.b, port)
		a.name(host)
	})
}

func (a *dnsAnswer) a(host dnsName, ip string) {
	a.record(host, typeA, 120, func() { a.b = append(a.b, net.ParseIP(ip).To4()...) })
}

func tvName(label string) dnsName { return append(dnsName{label}, splitName(tvService)...) }

// One response as Android sends it: the PTR, with SRV and A as additional records.
func androidAnswer(label, ip string, port uint16) []byte {
	a := newDNSAnswer(0)
	host := dnsName{"Android-7", "local"}
	a.ptr(tvName(label), 4500)
	a.srv(tvName(label), host, port)
	a.a(host, ip)
	return a.b
}

func TestParseAndroidAnswer(t *testing.T) {
	rrs, err := parseDNSResponse(androidAnswer("Living Room", "192.168.1.20", 41234))
	if err != nil || len(rrs) != 3 {
		t.Fatalf("%v %+v", err, rrs)
	}
	b := newTVBook(nil)
	got := b.add(rrs, net.ParseIP("192.168.1.99"))
	if len(got) != 1 || got[0].target != (tvTarget{"Living Room", "192.168.1.20:41234"}) || got[0].gone {
		t.Fatalf("%+v", got)
	}
	if again := b.add(rrs, nil); len(again) != 0 {
		t.Fatalf("the same answer twice changed %+v", again)
	}
}

// A TV's name is free text: dots, spaces, accents. dnsmessage would refuse the message.
func TestParseNameWithADot(t *testing.T) {
	rrs, err := parseDNSResponse(androidAnswer("Juan's T.V. Salón", "10.0.0.5", 8080))
	if err != nil {
		t.Fatal(err)
	}
	got := newTVBook(nil).add(rrs, nil)
	if len(got) != 1 || got[0].target.Name != "Juan's T.V. Salón" {
		t.Fatalf("%+v", got)
	}
}

// Answers come in pieces, in any order, with the question repeated (a legacy
// unicast answer) and records of other services mixed in.
func TestBookPutsPiecesTogether(t *testing.T) {
	b := newTVBook(nil)
	host := dnsName{"tv", "local"}

	a := newDNSAnswer(1)
	a.question(splitName(tvService), typePTR)
	a.ptr(tvName("Bedroom"), 4500)
	a.record(dnsName{"_googlecast", "_tcp", "local"}, typePTR, 4500, func() { a.name(dnsName{"Chromecast", "_googlecast", "_tcp", "local"}) })
	rrs, err := parseDNSResponse(a.b)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.add(rrs, net.ParseIP("10.0.0.7")); len(got) != 0 {
		t.Fatalf("a TV without a port: %+v", got)
	}
	// The next query asks for its SRV.
	q := b.questions()
	if binary.BigEndian.Uint16(q[4:]) != 2 {
		t.Fatalf("questions: %d", binary.BigEndian.Uint16(q[4:]))
	}

	a = newDNSAnswer(0)
	a.srv(tvName("Bedroom"), host, 9000)
	rrs, _ = parseDNSResponse(a.b)
	got := b.add(rrs, net.ParseIP("10.0.0.7"))
	if len(got) != 1 || got[0].target.Addr != "10.0.0.7:9000" { // no A yet: who answered
		t.Fatalf("%+v", got)
	}

	// An A on this machine's network is preferred to one on another.
	_, lan, _ := net.ParseCIDR("192.168.1.0/24")
	b.nets = []*net.IPNet{lan}
	a = newDNSAnswer(0)
	a.a(host, "172.17.0.1")
	a.a(host, "192.168.1.30")
	rrs, _ = parseDNSResponse(a.b)
	got = b.add(rrs, net.ParseIP("10.0.0.7"))
	if len(got) != 1 || got[0].target.Addr != "192.168.1.30:9000" {
		t.Fatalf("%+v", got)
	}

	// Goodbye.
	a = newDNSAnswer(0)
	a.ptr(tvName("Bedroom"), 0)
	rrs, _ = parseDNSResponse(a.b)
	got = b.add(rrs, nil)
	if len(got) != 1 || !got[0].gone || got[0].target.Name != "Bedroom" {
		t.Fatalf("%+v", got)
	}
}

func TestParseRefusesBrokenMessages(t *testing.T) {
	good := androidAnswer("TV", "10.0.0.5", 8080)
	query := buildQuery([]dnsQuestion{{splitName(tvService), typePTR}})
	loop := newDNSAnswer(0)
	loop.b = append(loop.b, 0xc0, 12) // a name pointing at itself
	loop.b = append(loop.b, 0, typePTR, 0, 1, 0, 0, 0, 1, 0, 0)
	binary.BigEndian.PutUint16(loop.b[6:], 1)
	for name, msg := range map[string][]byte{
		"empty":     nil,
		"a query":   query,
		"truncated": good[:len(good)-3],
		"loop":      loop.b,
	} {
		rrs, err := parseDNSResponse(msg)
		if err == nil {
			t.Errorf("%s: accepted, %+v", name, rrs)
		}
	}
	for cut := range good { // nothing panics on any prefix
		parseDNSResponse(good[:cut])
	}
}

func TestBuildQuery(t *testing.T) {
	q := buildQuery([]dnsQuestion{{splitName(tvService), typePTR}})
	want := []byte{0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0,
		10, '_', 'c', 'a', 'n', 'a', 'l', 'p', 'e', 'e', 'r', 4, '_', 't', 'c', 'p', 5, 'l', 'o', 'c', 'a', 'l', 0,
		0, typePTR, 0x80, 1}
	if string(q) != string(want) {
		t.Fatalf("%v", q)
	}
}

// The whole browse against a responder on this machine, answering the way a
// TV answers a query from a port other than 5353: straight back to it.
func TestFindTVsEndToEnd(t *testing.T) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	old := mdnsGroup
	mdnsGroup = c.LocalAddr().(*net.UDPAddr)
	t.Cleanup(func() { mdnsGroup = old })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 || buf[2]&0x80 != 0 {
				continue
			}
			c.WriteTo(androidAnswer("Living Room", "127.0.0.1", 4242), from)
		}
	}()
	tvs := findTVs(context.Background(), 600*time.Millisecond)
	if len(tvs) != 1 || tvs[0] != (tvTarget{"Living Room", "127.0.0.1:4242"}) {
		t.Fatalf("%+v", tvs)
	}
}

// The LAN for real; prints what answers. SWARM_TV_LIVE=1 go test -run TestFindTVsLive -v
func TestFindTVsLive(t *testing.T) {
	if testing.Short() || os.Getenv("SWARM_TV_LIVE") != "1" {
		t.Skip("set SWARM_TV_LIVE=1")
	}
	for _, tv := range findTVs(context.Background(), 3*time.Second) {
		t.Logf("%q at %s", tv.Name, tv.Addr)
	}
}

type fakeReceiver struct {
	mu    sync.Mutex
	plays []string
	stops int
}

func (r *fakeReceiver) Play(id string) { r.mu.Lock(); r.plays = append(r.plays, id); r.mu.Unlock() }
func (r *fakeReceiver) Stop()          { r.mu.Lock(); r.stops++; r.mu.Unlock() }

// Against the TV's real receiver (core/mobile), which refuses what a web page
// could send: the Host, headers and body must be what it takes.
func TestSendAndStopReachTheRealReceiver(t *testing.T) {
	r := &fakeReceiver{}
	port, err := mobile.Listen(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mobile.StopListening)
	tv := tvTarget{"TV", "127.0.0.1:" + strconv.Itoa(port)}
	const id = "f16d68fa5ff64f3894a45062ca28e4e66f142c6a"
	ctx := context.Background()
	if err := sendTV(ctx, tv, id); err != nil {
		t.Fatal(err)
	}
	if err := sendTV(ctx, tv, "acestream://"+id); err != nil { // the TV normalizes
		t.Fatal(err)
	}
	if err := stopTV(ctx, tv); err != nil {
		t.Fatal(err)
	}
	if err := sendTV(ctx, tv, "not an id"); err == nil {
		t.Fatal("the TV took a bad id")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.plays) != 2 || r.plays[0] != id || r.plays[1] != id || r.stops != 1 {
		t.Fatalf("plays %q stops %d", r.plays, r.stops)
	}
}

func TestSendToNoTV(t *testing.T) {
	ln, _ := net.Listen("tcp4", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close() // nobody there
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if sendTV(ctx, tvTarget{"TV", addr}, "x") == nil || sendTV(ctx, tvTarget{"TV", "nonsense"}, "x") == nil {
		t.Fatal("sent to nobody")
	}
}

// The finder answers from its cache, and follows a TV that moved.
func TestTVFinder(t *testing.T) {
	var mu sync.Mutex
	where := "10.0.0.1:1"
	browsed := make(chan struct{}, 10)
	var posted []string
	f := newTVFinder()
	f.every, f.wait = 20*time.Millisecond, time.Millisecond
	f.browse = func(ctx context.Context, wait time.Duration, seen func(tvTarget, bool)) {
		mu.Lock()
		addr := where
		mu.Unlock()
		seen(tvTarget{"Kitchen", addr}, false)
		seen(tvTarget{"Bedroom", "10.0.0.9:1"}, false)
		select {
		case browsed <- struct{}{}:
		default:
		}
	}
	f.post = func(ctx context.Context, tv tvTarget, path string, body []byte) error {
		mu.Lock()
		defer mu.Unlock()
		posted = append(posted, tv.Addr+path+" "+string(body))
		if tv.Addr != where {
			return &net.OpError{Op: "dial", Err: errors.New("refused")}
		}
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.start(ctx)
	<-browsed
	if got := f.TVs(); len(got) != 2 || got[0] != "Bedroom" || got[1] != "Kitchen" {
		t.Fatalf("TVs %q", got)
	}
	if err := f.Send("Kitchen", "abc"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	where = "10.0.0.2:1" // a new address from the router
	mu.Unlock()
	if err := f.Stop("Kitchen"); err != nil {
		t.Fatal(err)
	}
	if f.Send("Nowhere", "abc") == nil {
		t.Fatal("sent to a TV that is not there")
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{`10.0.0.1:1/play {"id":"abc"}`, `10.0.0.1:1/stop {}`, `10.0.0.2:1/stop {}`}
	if len(posted) != 3 || posted[0] != want[0] || posted[1] != want[1] || posted[2] != want[2] {
		t.Fatalf("posted %q", posted)
	}
}

// A TV unheard for a while goes from the list; one that said goodbye goes at once.
func TestTVFinderForgets(t *testing.T) {
	f := newTVFinder()
	f.every, f.forget = time.Hour, time.Minute
	f.tvs["Old"] = tvSeen{"10.0.0.3:1", time.Now().Add(-2 * time.Minute)}
	f.tvs["Leaving"] = tvSeen{"10.0.0.4:1", time.Now()}
	done := make(chan struct{})
	f.browse = func(ctx context.Context, wait time.Duration, seen func(tvTarget, bool)) {
		seen(tvTarget{"Leaving", "10.0.0.4:1"}, true)
		seen(tvTarget{"New", "10.0.0.5:1"}, false)
		close(done)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.start(ctx)
	<-done
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if got := f.TVs(); len(got) == 1 && got[0] == "New" {
			return
		}
	}
	t.Fatalf("TVs %q", f.TVs())
}

// The receiver's refusals are errors with the TV's reason.
func TestSendReportsRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden host", http.StatusForbidden)
	}))
	defer srv.Close()
	err := sendTV(context.Background(), tvTarget{"TV", srv.Listener.Addr().String()}, "x")
	if err == nil || !strings.Contains(err.Error(), "forbidden host") {
		t.Fatalf("err %v", err)
	}
}
