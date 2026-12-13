package ace

import "testing"

// A channel known by its infohash is written acestream://ih-<hash> by the
// apps (history, copied links, a phone sending it to a TV): it must come back.
func TestNormalizeInfohashLinks(t *testing.T) {
	const h = "0123456789abcdef0123456789abcdef01234567"
	for _, in := range []string{
		"ih-" + h, "IH-" + h, "acestream://ih-" + h, "acestream:ih-" + h, "acestream://ih-" + h + "/",
		"acestream://?infohash=" + h, "http://127.0.0.1:6878/ace/getstream?infohash=" + h,
	} {
		got, err := Normalize(in)
		if err != nil || got != InfohashPrefix+h {
			t.Errorf("Normalize(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{h, "acestream://" + h, "acestream:" + h + "?x=1", "  acestream://" + h + "/ "} {
		got, err := Normalize(in)
		if err != nil || got != h {
			t.Errorf("Normalize(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"ih-123", "acestream://ih-zz", "acestream://", ""} {
		if got, err := Normalize(in); err == nil {
			t.Errorf("Normalize(%q) = %q, want an error", in, got)
		}
	}
}
