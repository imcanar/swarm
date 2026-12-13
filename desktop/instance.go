package main

import (
	"bufio"
	"errors"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// claimedInstance is a channel this process won, until releaseInstance.
type claimedInstance struct {
	ln   net.Listener
	busy atomic.Bool // closing: links are answered busyReply, not taken
}

// The channels this process won, by path.
var claimed sync.Map

// busyReply tells the sender its link was not taken: the open instance is
// closing (swapping an update in, say), and the sender should wait for it to
// go and take its place. An instance that says nothing took the link (every
// version before this reply, too).
const busyReply = "busy"

var errBusy = errors.New("the open instance is closing")

// claimInstance makes this process the one window: whoever listens on path
// first gets every link later instances send. A second instance gets
// primary=false and should hand its link over with sendToPrimary and exit.
// Listening comes first so two instances starting together cannot both win.
func claimInstance(path string) (links <-chan string, primary bool, err error) {
	for attempt := 0; attempt < 3; attempt++ {
		ln, err := listenInstance(path)
		if err == nil {
			inst := &claimedInstance{ln: ln}
			claimed.Store(path, inst)
			ch := make(chan string, 8)
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					c.SetDeadline(time.Now().Add(2 * time.Second))
					line, _ := bufio.NewReader(c).ReadString('\n')
					l := strings.TrimSpace(line)
					taken := l == "" // nothing to take
					if !taken && !inst.busy.Load() {
						select {
						case ch <- l:
							taken = true
						default: // nobody is reading: as good as closing
						}
					}
					if !taken {
						c.Write([]byte(busyReply + "\n"))
					}
					c.Close()
				}
			}()
			return ch, true, nil
		}
		// The winner may be between creating its socket and listening on it:
		// give it a moment before calling the socket stale.
		for try := 0; try < 5; try++ {
			if c, derr := dialInstance(path); derr == nil {
				c.Close()
				return nil, false, nil
			}
			time.Sleep(20 * time.Millisecond)
		}
		removeStaleInstance(path) // nobody answers: a crashed instance left it behind
	}
	return nil, false, errors.New("cannot claim the instance channel")
}

// sendToPrimary hands link to the open instance; errBusy when it is closing
// and did not take it.
func sendToPrimary(path, link string) error {
	if strings.ContainsAny(link, "\r\n") {
		return errors.New("link with a line break")
	}
	c, err := dialInstance(path)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err = c.Write([]byte(link + "\n")); err != nil {
		return err
	}
	// The open instance closes the connection once it has the link, or says busyReply.
	reply, _ := bufio.NewReader(c).ReadString('\n')
	if strings.TrimSpace(reply) == busyReply {
		return errBusy
	}
	return nil
}

// joinWait is how long a link waits for an open instance that is closing:
// swapping an update in may take a first start of the new version (runSelfTest).
var joinWait = 90 * time.Second

// joinInstance claims the instance channel, or hands link to the instance
// that has it. primary=false means link was delivered (or there was none) and
// this process has nothing left to do. When the open instance goes away
// between the claim and the handover, or is closing (busyInstance), this one
// waits to take its place instead of dropping the link.
func joinInstance(path, link string) (links <-chan string, primary bool, err error) {
	deadline := time.Now().Add(joinWait)
	for attempt := 0; ; attempt++ {
		links, primary, err = claimInstance(path)
		if err != nil || primary || link == "" {
			return links, primary, err
		}
		switch err := sendToPrimary(path, link); {
		case err == nil:
			return nil, false, nil
		case errors.Is(err, errBusy):
			if time.Now().After(deadline) {
				log.Print("instance: the open window never closed; the link is dropped")
				return nil, false, nil
			}
			time.Sleep(250 * time.Millisecond)
		case attempt >= 2:
			return nil, false, nil
		default:
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// busyInstance stops taking links but keeps the channel: called when the app
// is about to end and may still swap an update in. A link opened meanwhile
// waits (joinInstance) and opens a new window once this one is gone
// (releaseInstance), never a half-swapped install or a window about to close.
func busyInstance(path string) {
	if inst, ok := claimed.Load(path); ok {
		inst.(*claimedInstance).busy.Store(true)
	}
}

// releaseInstance gives the channel up: the next instance may claim it.
func releaseInstance(path string) {
	if inst, ok := claimed.LoadAndDelete(path); ok {
		inst.(*claimedInstance).ln.Close()
	}
}
