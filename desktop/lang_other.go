//go:build !windows

package main

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"unicode"
)

// systemLanguage is the language the environment asks for; on a Mac, whose
// apps get no LANG from Finder, the first of the viewer's preferred languages.
func systemLanguage() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" && v != "C" && v != "POSIX" {
			return langOf(v)
		}
	}
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("defaults", "read", "-g", "AppleLanguages").Output()
		if err == nil {
			// A plist array: ( "es-ES", "en-US" ); the first is the preferred one.
			fs := strings.FieldsFunc(string(out), func(r rune) bool { return !(r == '-' || r == '_' || unicode.IsLetter(r)) })
			if len(fs) > 0 {
				return langOf(fs[0])
			}
		}
	}
	return "en"
}
