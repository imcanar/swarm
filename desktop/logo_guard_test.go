package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
	"time"
)

// A small file that says it is a picture of gigapixels is refused before
// its pixels are read: lists are anyone's.
func TestDecodeLogoRefusesHuge(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 4, 4)))
	b := buf.Bytes()
	if _, err := decodeLogo(b); err != nil {
		t.Fatalf("a small logo: %v", err)
	}
	// IHDR follows the 8-byte signature: length, "IHDR", width, height, ..., CRC.
	ihdr := b[8+8 : 8+8+13]
	binary.BigEndian.PutUint32(ihdr[0:], 100000)
	binary.BigEndian.PutUint32(ihdr[4:], 100000)
	binary.BigEndian.PutUint32(b[8+8+13:], crc32.ChecksumIEEE(b[8+4:8+8+13]))
	if _, err := decodeLogo(b); err == nil {
		t.Fatal("a 100000×100000 logo was decoded")
	}
}

// A logo that failed for a reason that may pass is asked again later; one
// that is no picture, not this run.
func TestLogoFailedRetries(t *testing.T) {
	now := time.Now()
	logos.Lock()
	logos.failed["https://a.example/busy.png"] = now.Add(logoRetry)
	logos.failed["https://a.example/bad.png"] = time.Time{}
	busy, bad, later := failedNow("https://a.example/busy.png", now), failedNow("https://a.example/bad.png", now.Add(time.Hour)),
		failedNow("https://a.example/busy.png", now.Add(logoRetry+time.Second))
	delete(logos.failed, "https://a.example/busy.png")
	delete(logos.failed, "https://a.example/bad.png")
	logos.Unlock()
	if !busy || !bad || later {
		t.Errorf("busy %v, bad %v, busy later %v", busy, bad, later)
	}
}
