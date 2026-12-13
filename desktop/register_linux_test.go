package main

import (
	"strings"
	"testing"
)

func TestDesktopEntryQuotesTheBinaryPath(t *testing.T) {
	e := desktopEntry(`/home/a b/Down"loads/$x/canalpeer`)
	if !strings.Contains(e, `Exec="/home/a b/Down\\"loads/\\$x/canalpeer" %u`+"\n") {
		t.Fatal(e)
	}
	if !strings.Contains(e, "MimeType=x-scheme-handler/acestream;\n") {
		t.Fatal("does not claim acestream://")
	}
}

// Read back the way the spec says (and GLib does): string escapes first,
// then the quoting, then field codes; every path comes back whole.
func TestExecArgReadsBackAsThePath(t *testing.T) {
	for _, path := range []string{
		"/opt/swarm/swarm",
		`/home/a b/50% off/swarm`,
		`/home/a\b/swarm`,
		"/home/`x`/$HOME/\"q\"/swarm",
		"/home/tab\there/swarm",
	} {
		if got := readExecArg(t, execArg(path)); got != path {
			t.Errorf("%q came back as %q (Exec=%s)", path, got, execArg(path))
		}
	}
}

func readExecArg(t *testing.T, v string) string {
	var s strings.Builder // the string value's escapes
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
			s.WriteByte(map[byte]byte{'\\': '\\', 'n': '\n', 't': '\t', 'r': '\r', 's': ' '}[v[i]])
			continue
		}
		s.WriteByte(v[i])
	}
	q := s.String()
	if len(q) < 2 || q[0] != '"' || q[len(q)-1] != '"' {
		t.Fatalf("not one quoted argument: %q", q)
	}
	var arg strings.Builder // the quoting
	for i := 1; i < len(q)-1; i++ {
		switch c := q[i]; {
		case c == '\\' && i+2 < len(q) && strings.IndexByte("\"`$\\", q[i+1]) >= 0:
			i++
			arg.WriteByte(q[i])
		case strings.IndexByte("\"`$\\", c) >= 0:
			t.Fatalf("unescaped %q in %q", c, q)
		default:
			arg.WriteByte(c)
		}
	}
	return strings.ReplaceAll(arg.String(), "%%", "%") // field codes
}
