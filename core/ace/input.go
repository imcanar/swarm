package ace

import (
	"errors"
	"net/url"
	"strings"
)

// InfohashPrefix marks a channel known only by its swarm's infohash, as apps
// with their own engine hand it over (?infohash=). It is not a content id: no
// resolver takes it, only the copies of the site's archive.
const InfohashPrefix = "ih-"

// Normalize turns whatever the browser, the user or another app hands over
// into a content id, or InfohashPrefix and an infohash: any case, surrounding
// spaces, a trailing slash, a query or a fragment, "acestream:" with or without
// slashes or as acestream:?content_id=…, and a local engine's URL
// (http://127.0.0.1:6878/ace/getstream?id=…), which is what apps like Ace Serve
// hand to a player.
func Normalize(input string) (string, error) {
	s := strings.TrimSpace(input)
	if u, err := url.Parse(s); err == nil {
		q, engine := u.Query(), u.Scheme == "http" || u.Scheme == "https"
		id := q.Get("content_id") // acestream:?content_id=…, the official app's own form
		if engine {
			id = q.Get("id")
		}
		if engine || u.Scheme == "acestream" {
			if id != "" {
				return NormalizeContentID(id)
			}
			if ih := q.Get("infohash"); ih != "" {
				return withInfohash(ih)
			}
		}
		if engine {
			return "", errors.New("not an AceStream engine link")
		}
	}
	s = strings.ToLower(s)
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	// The scheme goes first: the apps write a channel known by its infohash
	// as acestream://ih-<hash> (history, copied links), and that must come back.
	s = strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(s, "acestream://"), "acestream:"), "/")
	if ih, ok := strings.CutPrefix(s, InfohashPrefix); ok {
		return withInfohash(ih)
	}
	return NormalizeContentID(s)
}

// withInfohash checks an infohash (40 hex, like a content id) and marks it.
func withInfohash(s string) (string, error) {
	h, err := NormalizeContentID(s)
	if err != nil {
		return "", errors.New("infohash must be 40 hex characters")
	}
	return InfohashPrefix + h, nil
}
