package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

// A fixed key, archive, version and platform: desktop/update_test.go checks
// the same signatures, so the app and this command agree on the bytes signed.
var (
	testSeed    = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	testArchive = []byte("the release")
	goldenSig2  = "NQsp5Zt+a67zQRM6HThVyDYn5KagWajfbZ2puHnn4+kRA5CR/Bxt2qFuNr+Wl6uM5MqDhc4xaMtMJTpJtqijCw=="
	goldenSig   = "jlk9EUlJCbIVQj/bpU3YTvyAtwZjoYnAVVzXwxSpy7yn2KA8+8isSZH1JOFbuW+c/RX5djJxk4g4xugt4YfYBQ=="
)

func TestSignatures(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "Swarm-1.2.3-mac.zip")
	os.WriteFile(archive, testArchive, 0o600)
	sig2, err := sign(testSeed, []string{archive, "1.2.3", "mac"})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := sign(testSeed, []string{archive})
	if err != nil {
		t.Fatal(err)
	}
	if sig2 != goldenSig2 || sig != goldenSig {
		t.Fatalf("sig2 %s, sig %s", sig2, sig)
	}
	// What the message is, spelled out.
	sum := sha256.Sum256(testArchive)
	want := append(append(sum[:], "1.2.3"...), append([]byte{0}, "mac"...)...)
	if !bytes.Equal(message(sum[:], "1.2.3", "mac"), want) {
		t.Fatal("message")
	}
	pub := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	s, _ := base64.StdEncoding.DecodeString(sig2)
	if !ed25519.Verify(pub, want, s) {
		t.Fatal("sig2 does not verify")
	}
}

func TestSignRefusesWhatNoAppAsksFor(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "a.zip")
	os.WriteFile(archive, testArchive, 0o600)
	for _, args := range [][]string{
		{archive, "1.2", "mac"},
		{archive, "v1.2.3", "mac"},
		{archive, "1.2.3", "darwin"},
		{archive, "1.2.3", "linux-x64"},
		{filepath.Join(t.TempDir(), "missing"), "1.2.3", "mac"},
	} {
		if _, err := sign(testSeed, args); err == nil {
			t.Errorf("signed %v", args)
		}
	}
	if _, err := sign("not a key", []string{archive}); err == nil {
		t.Error("signed without a key")
	}
}
