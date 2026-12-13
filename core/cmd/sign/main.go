// Command sign makes the signatures the desktop app demands of an update,
// ed25519 with the key whose public half is updateKey in desktop/update.go:
//
//	sign gen <env-file>                    writes a new private key there,
//	                                       prints the public one
//	sign <archive> <version> <platform>    prints "sig2": over the archive's
//	                                       SHA-256, version and platform
//	                                       (message below); what every app
//	                                       after 1.0.0 demands
//	sign <archive>                         prints "sig": over the archive's
//	                                       SHA-256 alone, which 1.0.0 demands
//
// The private key comes from $CANALPEER_UPDATE_KEY. platform is the
// download's name in desktop.json: windows, mac, linuxX64 or linuxArm64.
//
// The message "sig2" signs is, byte for byte: the archive's SHA-256 (32
// bytes), the version ("1.2.3", ASCII), one zero byte, and the platform
// (ASCII). desktop/update.go (signedMessage) checks exactly these bytes.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"regexp"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sign:", err)
		os.Exit(1)
	}
}

var (
	semver    = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	platforms = map[string]bool{"windows": true, "mac": true, "linuxX64": true, "linuxArm64": true}
)

// message is what "sig2" signs (see the package comment).
func message(sum []byte, version, platform string) []byte {
	msg := append(append([]byte{}, sum...), version...)
	return append(append(msg, 0), platform...)
}

func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "gen":
		pub, priv, err := ed25519.GenerateKey(nil)
		if err != nil {
			return err
		}
		// O_EXCL: a key already there signs the releases installed apps accept.
		f, err := os.OpenFile(args[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(f, "CANALPEER_UPDATE_KEY=%s\n", base64.StdEncoding.EncodeToString(priv.Seed())); err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return nil
	case len(args) == 1 || len(args) == 3:
		sig, err := sign(os.Getenv("CANALPEER_UPDATE_KEY"), args)
		if err != nil {
			return err
		}
		fmt.Println(sig)
		return nil
	}
	return fmt.Errorf("usage: sign gen <env-file> | sign <archive> <version> <platform> | sign <archive>")
}

// sign signs args' archive with the base64 seed: over its SHA-256 alone, or
// over message when a version and platform follow it.
func sign(seed64 string, args []string) (string, error) {
	seed, err := base64.StdEncoding.DecodeString(seed64)
	if err != nil || len(seed) != ed25519.SeedSize {
		return "", fmt.Errorf("CANALPEER_UPDATE_KEY is not a key")
	}
	if len(args) == 3 {
		if !semver.MatchString(args[1]) {
			return "", fmt.Errorf("version %q is not major.minor.patch", args[1])
		}
		if !platforms[args[2]] {
			return "", fmt.Errorf("platform %q is not windows, mac, linuxX64 or linuxArm64", args[2])
		}
	}
	f, err := os.Open(args[0])
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	msg := h.Sum(nil)
	if len(args) == 3 {
		msg = message(msg, args[1], args[2])
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.NewKeyFromSeed(seed), msg)), nil
}
