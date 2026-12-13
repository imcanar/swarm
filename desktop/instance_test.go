package main

import (
	"errors"
	"os"
	"runtime"
	"testing"
	"time"
)

func sockPath(t *testing.T) string { return testIPCPath(t) }

func TestFirstInstanceIsPrimary(t *testing.T) {
	_, primary, err := claimInstance(sockPath(t))
	if err != nil || !primary {
		t.Fatalf("primary %v err %v", primary, err)
	}
}

func TestSecondInstanceHandsOverURL(t *testing.T) {
	path := sockPath(t)
	links, _, _ := claimInstance(path)
	if _, primary, err := claimInstance(path); err != nil || primary {
		t.Fatalf("second: primary %v err %v", primary, err)
	}
	if err := sendToPrimary(path, link); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-links:
		if got != link {
			t.Fatalf("got %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("link not handed over")
	}
}

func TestStaleSocketIsReclaimed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a named pipe dies with its process: nothing is left behind")
	}
	path := sockPath(t)
	os.WriteFile(path, nil, 0o600) // left behind by a crashed instance
	if _, primary, err := claimInstance(path); err != nil || !primary {
		t.Fatalf("primary %v err %v", primary, err)
	}
}

// Review: instances starting together (a double-clicked link) must agree on one window.
func TestSimultaneousStartsHaveOnePrimary(t *testing.T) {
	for round := 0; round < 20; round++ {
		path := sockPath(t)
		results := make(chan bool, 8)
		for i := 0; i < 8; i++ {
			go func() {
				_, primary, _ := claimInstance(path)
				results <- primary
			}()
		}
		n := 0
		for i := 0; i < 8; i++ {
			if <-results {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("round %d: %d primaries", round, n)
		}
	}
}

// The open instance is closing (swapping an update in): a link waits for it
// to go and opens the next window itself, instead of reaching one that will
// never play it.
func TestJoinWaitsForAClosingInstance(t *testing.T) {
	path := sockPath(t)
	first, primary, err := joinInstance(path, "")
	if err != nil || !primary {
		t.Fatalf("first: primary %v err %v", primary, err)
	}
	busyInstance(path)
	joined := make(chan bool, 1)
	go func() {
		_, primary, _ := joinInstance(path, link)
		joined <- primary
	}()
	select {
	case p := <-joined:
		t.Fatalf("did not wait (primary %v)", p)
	case got := <-first:
		t.Fatalf("a closing instance took %q", got)
	case <-time.After(700 * time.Millisecond):
	}
	releaseInstance(path)
	select {
	case p := <-joined:
		if !p {
			t.Fatal("did not take the closed instance's place")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
	releaseInstance(path)
}

// An instance that cannot take links (nobody reads them) says so too.
func TestFullInstanceSaysBusy(t *testing.T) {
	path := sockPath(t)
	if _, primary, err := claimInstance(path); err != nil || !primary {
		t.Fatalf("primary %v err %v", primary, err)
	}
	defer releaseInstance(path)
	var err error
	for i := 0; i < 9 && err == nil; i++ {
		err = sendToPrimary(path, link)
	}
	if !errors.Is(err, errBusy) {
		t.Fatalf("the ninth link: %v", err)
	}
}

// The open instance went away (it was closing): the next one takes its place
// and keeps the link, instead of handing it to nobody.
func TestJoinAfterTheOpenInstanceReleases(t *testing.T) {
	path := sockPath(t)
	first, primary, err := joinInstance(path, "")
	if err != nil || !primary {
		t.Fatalf("first: primary %v err %v", primary, err)
	}
	if _, primary, err := joinInstance(path, link); err != nil || primary {
		t.Fatalf("second: primary %v err %v", primary, err)
	}
	if got := <-first; got != link {
		t.Fatalf("handed %q", got)
	}
	releaseInstance(path)
	if _, primary, err := joinInstance(path, link); err != nil || !primary {
		t.Fatalf("after release: primary %v err %v", primary, err)
	}
	releaseInstance(path)
}
