package main

import (
	"regexp"
	"strings"
	"testing"
)

// Both languages have every word the page asks for, and no other.
func TestLauncherTextKeys(t *testing.T) {
	for k := range launcherEN {
		if launcherES[k] == "" {
			t.Errorf("Spanish lacks %q", k)
		}
	}
	for k := range launcherES {
		if launcherEN[k] == "" {
			t.Errorf("English lacks %q", k)
		}
	}
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`\bT\.([a-zA-Z]+)`).FindAllStringSubmatch(launcherPage, -1) {
		used[m[1]] = true
		if launcherEN[m[1]] == "" {
			t.Errorf("the page uses T.%s, which has no text", m[1])
		}
	}
	for k := range launcherEN {
		if !used[k] {
			t.Errorf("%q is never used by the page", k)
		}
	}
	// The script fills in the same {0}, {1}... in both languages.
	ph := regexp.MustCompile(`\{\d\}`)
	for k, en := range launcherEN {
		if a, b := ph.FindAllString(en, -1), ph.FindAllString(launcherES[k], -1); strings.Join(sortedCopy(a), "") != strings.Join(sortedCopy(b), "") {
			t.Errorf("%q: placeholders %v and %v differ", k, a, b)
		}
	}
}

func sortedCopy(s []string) []string {
	c := append([]string(nil), s...)
	for i := range c {
		for j := i + 1; j < len(c); j++ {
			if c[j] < c[i] {
				c[i], c[j] = c[j], c[i]
			}
		}
	}
	return c
}

func TestLangOf(t *testing.T) {
	for in, want := range map[string]string{
		"es_ES.UTF-8": "es", "es-419": "es", "ES": "es", "es": "es", "es.UTF-8": "es",
		"en_US.UTF-8": "en", "estonian": "en", "": "en", "C.UTF-8": "en", "eu_ES": "en",
	} {
		if got := langOf(in); got != want {
			t.Errorf("langOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// The launcher in Spanish: its words, its language tag, and the words its script reads.
func TestLauncherSpanish(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.9.0", Lang: "es", Vpn: "auto", Upload: "off"})
	for _, want := range []string{`lang="es"`, ">Mis listas<", ">Ver<", "Versión 1.9.0", ">Automática<",
		"Compartir con otros", `class="opt on" data-upload="off"`, "Estadísticas de uso", `"newListTitle":`} {
		if !strings.Contains(page, want) {
			t.Errorf("Spanish launcher lacks %q", want)
		}
	}
	if strings.Contains(page, ">My lists<") {
		t.Error("Spanish launcher still shows English")
	}
}
