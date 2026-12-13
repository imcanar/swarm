package main

import (
	"slices"
	"strings"
	"testing"
)

func TestParseMpvVersion(t *testing.T) {
	for in, want := range map[string][3]int{
		"mpv 0.37.0 Copyright © 2000-2023 mpv/MPlayer/mplayer2 projects": {0, 37, 0},
		"mpv v0.38.0-12-gabcdef":         {0, 38, 0},
		"mpv 0.32.0-3ubuntu1":            {0, 32, 0},
		"mpv 0.41":                       {0, 41, 0},
		"mpv 0.36.0+git20230901.abc-1+b": {0, 36, 0},
	} {
		if got, ok := parseMpvVersion(in); !ok || got != want {
			t.Errorf("%q: %v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "mpv git-2024-01-01", "MPlayer 1.5"} {
		if _, ok := parseMpvVersion(in); ok {
			t.Errorf("%q understood", in)
		}
	}
}

// mpv 0.38 put an index before loadfile's options; before it, the options
// went third, and a version not understood is taken for a recent one.
func TestLoadfileIndex(t *testing.T) {
	for v, want := range map[string]bool{"mpv 0.37.0": false, "mpv 0.32.0": false, "mpv 0.38.0": true,
		"mpv 0.41.0": true, "mpv 1.0.0": true, "mpv git-2024": true, "unknown": true} {
		if got := loadfileIndex(v); got != want {
			t.Errorf("%s: %v", v, got)
		}
	}
}

// An mpv that does not list an optional option is started without it: an
// unknown option stops mpv from starting at all.
func TestCompatArgsDropsWhatOldMpvLacks(t *testing.T) {
	list := []byte("Options:\n\n --focus-on                       Choices: never open all (default: open)\n" +
		" --x11-name                       String (default: )\n --idle                           Choices: no once yes\n\nTotal: 3 options\n")
	known := parseMpvOptions(list)
	if !known["focus-on"] || !known["x11-name"] || known["wayland-app-id"] {
		t.Fatalf("parsed %v", known)
	}
	args := []string{"--idle=yes", "--focus-on=all", "--x11-name=swarm", "--wayland-app-id=swarm", "--gpu-sw=yes"}
	got := compatArgs(args, known)
	if want := []string{"--idle=yes", "--focus-on=all", "--x11-name=swarm"}; !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
	if got := compatArgs(args, nil); !slices.Equal(got, args) {
		t.Fatalf("no list must keep everything: %v", got)
	}
	// Only the optional ones go: what mpv must have stays even if unlisted.
	if got := strings.Join(compatArgs(mpvArgs("/s", "/c", "/l"), map[string]bool{}), " "); !strings.Contains(got, "--input-ipc-server=/s") ||
		strings.Contains(got, "--focus-on") {
		t.Fatalf("got %s", got)
	}
}

func TestMinMpv(t *testing.T) {
	if !mpvOlder([3]int{0, 32, 0}, minMpv) || mpvOlder([3]int{0, 33, 0}, minMpv) || mpvOlder([3]int{1, 0, 0}, minMpv) {
		t.Fatal("minimum")
	}
	if mpvVersionString(minMpv) != "0.33.0" {
		t.Fatal(mpvVersionString(minMpv))
	}
}
