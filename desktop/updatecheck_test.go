package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A version that failed (a forged 99.0.0 announcing an old archive, say) is
// offered by hand from then on; a later version still installs itself.
func TestFailedVersionDoesNotBlockALaterOne(t *testing.T) {
	data := t.TempDir()
	os.WriteFile(filepath.Join(data, "update-failed"), []byte("99.0.0"), 0o600)
	announced := "99.0.0"
	u := &updateCheck{version: "1.0.0", data: data, canUpdate: true, up: &appUpdate{},
		check: func(string) (release, bool, bool) {
			return release{announced, []string{"https://example.com/s.zip"}, "sig", "https://example.com/s.exe"}, true, true
		},
		prepare: func(v string, _ []string, _ string) (*staged, error) { return &staged{version: v}, nil },
	}
	if r := u.run(); r.State != "available" {
		t.Fatalf("the failed version: %+v", r)
	}
	announced = "1.1.0"
	if r := u.run(); r.State != "staged" || r.Version != "1.1.0" {
		t.Fatalf("the next one: %+v", r)
	}
}

// A release without a signature is not downloaded (it could not be
// installed); one whose download is not signed is not downloaded again.
func TestUnsignedReleasesAreNotDownloaded(t *testing.T) {
	data := t.TempDir()
	sig, prepared := "", 0
	u := &updateCheck{version: "1.0.0", data: data, canUpdate: true, up: &appUpdate{},
		check: func(string) (release, bool, bool) {
			return release{"1.1.0", []string{"https://example.com/s.zip"}, sig, "https://example.com/s.exe"}, true, true
		},
		prepare: func(string, []string, string) (*staged, error) {
			prepared++
			return nil, fmt.Errorf("%w: bad", errUnverified)
		},
	}
	if r := u.run(); r.State != "available" || prepared != 0 {
		t.Fatalf("no signature: %+v, prepared %d", r, prepared)
	}
	sig = "c2ln"
	if r := u.run(); r.State != "failed" || prepared != 1 {
		t.Fatalf("not signed: %+v, prepared %d", r, prepared)
	}
	if r := u.run(); r.State != "available" || prepared != 1 {
		t.Fatalf("downloaded again: %+v, prepared %d", r, prepared)
	}
	if _, url := u.up.banner(); url != "https://example.com/s.exe" {
		t.Fatalf("offered %q", url)
	}
	// A failed download (no network) is tried again next time.
	data2 := t.TempDir()
	u.data, u.prepare = data2, func(string, []string, string) (*staged, error) { prepared++; return nil, errors.New("offline") }
	u.run()
	u.run()
	if prepared != 3 {
		t.Fatalf("prepared %d", prepared)
	}
}

// A check by hand says what it found, and only one runs at a time.
func TestUpdateCheck(t *testing.T) {
	type found struct {
		version string
		ok      bool
		reached bool
	}
	cases := []struct {
		name      string
		found     found
		canUpdate bool
		prepErr   error
		want      updateResult
		offer     bool
		staged    bool
	}{
		{"offline", found{}, true, nil, updateResult{State: "offline"}, false, false},
		{"latest", found{reached: true}, true, nil, updateResult{State: "latest", Version: "1.0.0"}, false, false},
		{"download", found{"1.1.0", true, true}, false, nil, updateResult{State: "available", Version: "1.1.0"}, true, false},
		{"staged", found{"1.1.0", true, true}, true, nil, updateResult{State: "staged", Version: "1.1.0"}, false, true},
		{"bad download", found{"1.1.0", true, true}, true, errors.New("not signed"), updateResult{State: "failed", Version: "1.1.0"}, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gate := make(chan struct{})
			up := &appUpdate{}
			u := &updateCheck{
				version: "1.0.0", data: t.TempDir(), canUpdate: c.canUpdate, up: up,
				check: func(string) (release, bool, bool) {
					<-gate
					r := release{c.found.version, []string{"https://example.com/s.zip"}, "sig", "https://example.com/s.exe"}
					return r, c.found.ok, c.found.reached
				},
				prepare: func(v string, _ []string, _ string) (*staged, error) {
					if c.prepErr != nil {
						return nil, c.prepErr
					}
					return &staged{version: v}, nil
				},
			}
			get := func(req string) updateResult {
				t.Helper()
				s, ok := u.reply(req)
				if !ok {
					t.Fatalf("%s not taken", req)
				}
				var r updateResult
				if err := json.Unmarshal([]byte(s), &r); err != nil {
					t.Fatal(err)
				}
				return r
			}
			if r := get(`{"update":"check"}`); r.State != "busy" {
				t.Fatalf("check = %+v", r)
			}
			if u.start() {
				t.Fatal("a second check started while the first runs")
			}
			close(gate)
			var r updateResult
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if r = get(`{"update":"poll"}`); r.State != "busy" {
					break
				}
			}
			if r != c.want {
				t.Errorf("result = %+v, want %+v", r, c.want)
			}
			if _, url := up.banner(); (url != "") != c.offer || c.offer && url != "https://example.com/s.exe" {
				t.Errorf("download offered = %q", url)
			}
			if (up.staged() != nil) != c.staged {
				t.Errorf("staged = %v", up.staged() != nil)
			}
		})
	}
	u := &updateCheck{}
	if _, ok := u.reply(`{"save":[]}`); ok {
		t.Error("took a lists request")
	}
}
