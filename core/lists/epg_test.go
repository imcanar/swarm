package lists

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testXMLTV = `<?xml version="1.0" encoding="UTF-8"?>
<tv>
  <channel id="La1.es"><display-name>La 1</display-name><display-name>TVE 1</display-name></channel>
  <channel id="DAZN1.es"><display-name>DAZN 1</display-name></channel>
  <programme start="20261208190000 +0000" stop="20261208200000 +0000" channel="La1.es"><title>Old news</title></programme>
  <programme start="20261208200000 +0000" stop="20261208210000 +0000" channel="La1.es"><title lang="es">Telediario</title><title lang="en">News</title></programme>
  <programme start="20261208210000 +0000" stop="20261208223000 +0000" channel="La1.es"><title>Cine &amp; más</title></programme>
  <programme start="20261208200000 +0000" channel="DAZN1.es"><title>Fútbol</title></programme>
  <programme start="20261208213000 +0000" channel="DAZN1.es"><title>Tenis</title></programme>
  <programme start="20261215200000 +0000" stop="20261215210000 +0000" channel="La1.es"><title>Next week</title></programme>
</tv>`

var guideNow = time.Date(2026, 12, 8, 20, 30, 0, 0, time.UTC)

func TestReadXMLTV(t *testing.T) {
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write([]byte(testXMLTV))
	w.Close()
	for name, in := range map[string][]byte{"plain": []byte(testXMLTV), "gzip": z.Bytes()} {
		g, err := readXMLTV(bytes.NewReader(in), guideNow)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		at := guideNow.Unix()
		n := g.at("La1.es", "", at)
		if n == nil || n.Title != "Telediario" || n.Next != "Cine & más" {
			t.Fatalf("%s: by tvg-id %+v", name, n)
		}
		// By name, without a tvg-id: quality words, case and accents do not matter.
		if n := g.at("", "TVE 1 HD", at); n == nil || n.Title != "Telediario" {
			t.Errorf("%s: by name %+v", name, n)
		}
		if n := g.at("la1", "", at); n == nil {
			t.Errorf("%s: tvg-id without its country", name)
		}
		// No stop: a show lasts until the next one.
		if n := g.at("", "DAZN 1 (1080p)", at); n == nil || n.Title != "Fútbol" || n.Stop != guideNow.Add(time.Hour).Unix() || n.Next != "Tenis" {
			t.Errorf("%s: without stop %+v", name, n)
		}
		if g.at("", "Antena 3", at) != nil {
			t.Errorf("%s: an unknown channel matched", name)
		}
		if len(g.Progs["la1.es"]) != 3 { // next week's left out; the one that ended 30 min ago kept
			t.Errorf("%s: kept %+v", name, g.Progs["la1.es"])
		}
	}
}

func TestReadXMLTVLatin1AndJunk(t *testing.T) {
	latin1 := strings.Replace(testXMLTV, "UTF-8", "ISO-8859-1", 1)
	latin1 = strings.ReplaceAll(latin1, "más", "m\xe1s")
	g, err := readXMLTV(strings.NewReader(latin1), guideNow)
	if err != nil {
		t.Fatal(err)
	}
	if n := g.at("La1.es", "", guideNow.Unix()); n == nil || n.Next != "Cine & más" {
		t.Fatalf("latin-1: %+v", n)
	}
	if _, err := readXMLTV(strings.NewReader("#EXTM3U\nnot a guide"), guideNow); err == nil {
		t.Error("a non-guide was read as one")
	}
}

func TestNameKey(t *testing.T) {
	for in, want := range map[string]string{
		"La 1 HD": "la1", "LA1 (1080p)": "la1", "la1.es": "la1", "Antena 3": "antena3",
		"M+ LaLiga FHD": "m+laliga", "Teledeporte [ES]": "teledeporte", "Cuatro.HD": "cuatro", "TV3 Catalunya": "tv3catalunya",
		"Canal Sur Andalucía": "canalsurandalucia",
	} {
		if got := nameKey(in); got != want {
			t.Errorf("nameKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// The launcher asks; the first answer is pending, then the guide arrives and
// is stored, so the next start reads it from disk.
func TestGuideReply(t *testing.T) {
	serveLocally(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(strings.ReplaceAll(testXMLTV, "20261208", time.Now().UTC().Format("20060102"))))
	}))
	defer srv.Close()
	dir := t.TempDir()
	link := srv.URL + "/guide.xml"
	chans := []listChannel{{ID: idA, Name: "La 1", Tvg: "La1.es"}, {ID: idB, Name: "Nobody"}}
	if r := guideReply(dir, link, chans); r["pending"] != true {
		t.Fatalf("first answer %v", r)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r := guideReply(dir, link, chans)
		if now, ok := r["now"].([]*onNow); ok {
			if len(now) != 2 || now[1] != nil {
				t.Fatalf("got %+v", now)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no guide: %v", r)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if g := readGuide(guidePath(dir, link)); g == nil || len(g.Progs) == 0 {
		t.Fatal("the guide was not stored")
	}
	if hits != 1 {
		t.Errorf("downloaded %d times", hits)
	}
}

func TestReadXMLTVWebPage(t *testing.T) {
	_, err := readXMLTV(strings.NewReader("\n  <!DOCTYPE html><html><head><title>guide.xml</title></head></html>"), time.Now())
	if err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("a web page read as %v", err)
	}
}

func TestReadXMLTVSaysWhatItIs(t *testing.T) {
	for in, want := range map[string]string{
		"version https://git-lfs.github.com/spec/v1\noid sha256:ab\nsize 9\n": "Git LFS",
		"\xfd7zXZ\x00\x00":                    "xz",
		`{"channels": []}`:                    "JSON",
		"#EXTM3U url-tvg=\"x\"\n#EXTINF:-1,A": `it begins "#EXTM3U url-tvg=`,
		"":                                    "empty",
	} {
		_, err := readXMLTV(strings.NewReader(in), time.Now())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q read as %v, want %q in it", in, err, want)
		}
	}
	if _, err := readXMLTV(strings.NewReader("version https://git-lfs.github.com/spec/v1\n"), time.Now()); !errors.Is(err, errLFS) {
		t.Errorf("an LFS pointer read as %v", err)
	}
}

func TestReadZippedGuide(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, _ := z.Create("readme.txt")
	w.Write([]byte("hello"))
	w, _ = z.Create("guia.xml")
	w.Write([]byte(`<tv><channel id="a"><display-name>Canal A</display-name></channel>` +
		`<programme channel="a" start="20261209110000 +0000" stop="20261209130000 +0000"><title>Noticias</title></programme></tv>`))
	z.Close()
	zipped := buf.Bytes()
	// Spooled to a temporary file, or held in memory where there is none.
	for _, tmp := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
		t.Setenv("TMPDIR", tmp)
		g, err := readXMLTV(bytes.NewReader(zipped), now)
		if err != nil {
			t.Fatal(err)
		}
		if on := g.at("a", "", now.Unix()); on == nil || on.Title != "Noticias" {
			t.Fatalf("on now %+v", on)
		}
		if es, _ := os.ReadDir(tmp); len(es) != 0 {
			t.Fatalf("%d temporary files left", len(es))
		}
	}
}

func TestReadXMLTVOtherRoot(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	g, err := readXMLTV(strings.NewReader(`<?xml version="1.0" encoding="UTF-8"?><EPG><CHANNEL id="a"><DISPLAY-NAME>Canal A</DISPLAY-NAME></CHANNEL>`+
		`<PROGRAMME channel="a" start="20261209110000 +0000" stop="20261209130000 +0000"><TITLE>Noticias</TITLE></PROGRAMME></EPG>`), now)
	if err != nil {
		t.Fatal(err)
	}
	if on := g.at("a", "", now.Unix()); on == nil || on.Title != "Noticias" {
		t.Fatalf("on now %+v", on)
	}
	_, err = readXMLTV(strings.NewReader(`<?xml version="1.0" encoding="UTF-8"?><rss><item>x</item></rss>`), now)
	if err == nil || !strings.Contains(err.Error(), "<rss>") {
		t.Errorf("an RSS feed read as %v", err)
	}
	_, err = readXMLTV(strings.NewReader("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<<tv>"), now)
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("broken XML read as %v", err)
	}
}

func TestGuideCounts(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	// An old guide: its shows ended days ago, so none is kept.
	g, err := readXMLTV(strings.NewReader(`<tv><channel id="a"><display-name>Canal A</display-name></channel><channel id="b"/>`+
		`<programme channel="a" start="20261201100000 +0000" stop="20261201110000 +0000"><title>X</title></programme>`+
		`<programme channel="a" start="20261202100000 +0000" stop="20261202120000 +0000"><title>Y</title></programme></tv>`), now)
	if err != nil {
		t.Fatal(err)
	}
	if g.Chans != 2 || g.Total != 2 || len(g.Progs["a"]) != 0 {
		t.Fatalf("chans %d, total %d, kept %d", g.Chans, g.Total, len(g.Progs["a"]))
	}
	if g.First != time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).Unix() || g.Last != time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("first %d, last %d", g.First, g.Last)
	}
	knows := func(tvg, name string) bool { _, ok := g.progs(tvg, name); return ok }
	if !knows("", "Canal A") || !knows("A", "") || knows("c", "Canal C") {
		t.Error("knows is wrong")
	}
}

func TestReadXMLTVCapitalsAndEarlyBreak(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	g, err := readXMLTV(strings.NewReader(`<TV><CHANNEL ID="a"><DISPLAY-NAME>Canal A</DISPLAY-NAME></CHANNEL>`+
		`<PROGRAMME CHANNEL="a" START="20261209110000 +0000" STOP="20261209130000 +0000"><TITLE>Noticias</TITLE></PROGRAMME></TV>`), now)
	if err != nil {
		t.Fatal(err)
	}
	if on := g.at("a", "", now.Unix()); on == nil || on.Title != "Noticias" || g.Chans != 1 {
		t.Fatalf("on now %+v, %d channels", on, g.Chans)
	}
	_, err = readXMLTV(strings.NewReader("<tv>\n<channel id=\"a\" <<"), now)
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("a guide broken at its start read as %v", err)
	}
}

func TestReadXMLTVWebGrabSettings(t *testing.T) {
	_, err := readXMLTV(strings.NewReader(`<?xml version="1.0" encoding="UTF-8"?>
<site generator-info-name="WebGrab+Plus/w MDB &amp; REX Postprocess" site="example.com">
  <channels>
    <channel update="i" site="example.com" site_id="1" xmltv_id="Canal A">Canal A</channel>
  </channels>
</site>`), time.Now())
	if err == nil || !strings.Contains(err.Error(), "WebGrab+Plus settings") {
		t.Errorf("WebGrab+Plus settings read as %v", err)
	}
}

// The text between the fields read is skipped undecoded, whatever is in it.
func TestReadXMLTVSkipsSynopses(t *testing.T) {
	now := time.Date(2026, 12, 8, 21, 0, 0, 0, time.UTC)
	long := strings.Repeat("a synopsis & more; ", 8000) // past the read buffer
	doc := `<?xml version="1.0"?><tv><channel id="a"><display-name>Canal A</display-name></channel>
<programme start="20261208200000 +0000" stop="20261208210000 +0000" channel="a"><title>One</title><desc>` + long + `</desc></programme>
<programme start="20261208210000 +0000" stop="20261208220000 +0000" channel="a"><desc><![CDATA[<title>no</title>]]>` + long + `</desc><title>T&amp;wo</title><icon src="x"/></programme>
<channel id="b"><display-name>Canal B</display-name></channel></tv>`
	g, err := readXMLTV(strings.NewReader(doc), now)
	if err != nil {
		t.Fatal(err)
	}
	if ps := g.Progs["a"]; len(ps) != 2 || ps[0].Title != "One" || ps[1].Title != "T&wo" || g.Names["canalb"] != "b" {
		t.Fatalf("%+v %+v", g.Progs, g.Names)
	}
}
