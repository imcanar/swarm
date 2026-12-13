package mobile

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"
)

// The page a phone's browser gets from the TV: a field for the link
// and a button that posts it to /play.
//
//go:embed receiver.html
var receiverPage []byte

// Receiver is what the TV app does when a phone sends it a channel.
type Receiver interface {
	Play(id string) // a normalized content id
	Stop()
}

var receiver struct {
	mu   sync.Mutex
	srv  *http.Server
	port int
}

// Listen starts the TV's receiver on all IPv4 interfaces and returns its port,
// for the NSD record: POST /play {"id":"…"} calls r.Play, POST /stop calls
// r.Stop, and GET / is the page that posts to /play. A plain listener, never through WARP. A new Listen replaces the
// previous one.
func Listen(r Receiver) (int, error) {
	ln, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		return 0, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(receiverPage)
	})
	mux.HandleFunc("POST /play", func(w http.ResponseWriter, req *http.Request) {
		if !fromSender(w, req) {
			return
		}
		var body struct{ ID string }
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4<<10)).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		id, err := Normalize(body.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.Play(id)
	})
	mux.HandleFunc("POST /stop", func(w http.ResponseWriter, req *http.Request) {
		if fromSender(w, req) {
			r.Stop()
		}
	})
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if receiver.srv != nil {
		receiver.srv.Close()
	}
	receiver.srv = lanServer(mux)
	receiver.port = ln.Addr().(*net.TCPAddr).Port
	go receiver.srv.Serve(ln)
	return receiver.port, nil
}

// lanServer serves h to the LAN, Host checked (lanHost). Anyone there may
// connect, so a connection that never sends its headers, or sits idle
// between requests, is dropped. No read or write timeout: /live.ts streams
// for hours.
func lanServer(h http.Handler) *http.Server {
	return &http.Server{Handler: lanHost(h), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
}

// lanHost refuses a Host that is not an IP literal or a .local name: a web
// page could rebind its own DNS name to the TV's address. "canalpeer" is what
// the iOS sender sends.
func lanHost(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		host := req.Host
		if hh, _, err := net.SplitHostPort(host); err == nil {
			host = hh
		}
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		if net.ParseIP(host) == nil && !strings.HasSuffix(host, ".local") && host != "canalpeer" && host != "localhost" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, req)
	})
}

// fromSender refuses a POST that any web page could make: one from another
// origin, or not JSON (a JSON body makes a browser ask first, and the
// receiver answers no preflight). The apps send no Origin; the receiver's
// page sends its own.
func fromSender(w http.ResponseWriter, req *http.Request) bool {
	if o := req.Header.Get("Origin"); o != "" && o != "http://"+req.Host {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return false
	}
	if t, _, err := mime.ParseMediaType(req.Header.Get("Content-Type")); err != nil || t != "application/json" {
		http.Error(w, "JSON only", http.StatusUnsupportedMediaType)
		return false
	}
	return true
}

// StopListening closes the receiver. Safe to repeat.
func StopListening() {
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if receiver.srv != nil {
		receiver.srv.Close()
		receiver.srv = nil
	}
}

// ReceiverURL is where a phone on the LAN opens the receiver's page, or ""
// while it is not listening or the device has no network.
func ReceiverURL() string {
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if receiver.srv == nil {
		return ""
	}
	// What the system would send from: nothing is sent, and it does not list
	// the interfaces, which Android no longer allows.
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer c.Close()
	return fmt.Sprintf("http://%s:%d/", c.LocalAddr().(*net.UDPAddr).IP, receiver.port)
}

// QR is text as a QR code, a PNG.
func QR(text string) ([]byte, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	return c.PNG(), nil
}
