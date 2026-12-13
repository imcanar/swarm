package lists

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"canalpeer.com/core/route"
)

// logoLink is where a logo is downloaded from: GitHub's file, not its page,
// and a PNG of a Wikimedia SVG, which the apps do not draw.
func logoLink(link string) string {
	link = rawLink(link)
	u, err := url.Parse(link)
	if err != nil || !strings.EqualFold(u.Host, "upload.wikimedia.org") {
		return link
	}
	p := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	// wikipedia/commons/a/ab/Name.svg -> wikipedia/commons/thumb/a/ab/Name.svg/250px-Name.svg.png
	if len(p) != 5 || p[0] != "wikipedia" || !strings.HasSuffix(strings.ToLower(p[4]), ".svg") {
		return link
	}
	return "https://upload.wikimedia.org/" + strings.Join([]string{p[0], p[1], "thumb", p[2], p[3], p[4], "250px-" + p[4] + ".png"}, "/")
}

// logoMaxBytes is the most a logo may weigh.
const logoMaxBytes = 4 << 20

// logoClient gives up on a logo long before a guide would: a list asks for
// hundreds, and a slow host must not keep the others waiting. Like the list's,
// it never connects to this device or its LAN.
var logoClient = route.PublicHTTPClient(20 * time.Second)

// FetchLogo downloads a channel's logo as it is (PNG, JPEG, WebP, GIF…), for
// an app that draws it itself: through the app's route, from logoLink.
func FetchLogo(link string) ([]byte, error) {
	link = cleanSource(link)
	if link == "" {
		return nil, errors.New("not an http(s) link")
	}
	req, err := http.NewRequest(http.MethodGet, logoLink(link), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent())
	req.Header.Set("Accept", "image/*")
	resp, err := logoClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %q", link, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, logoMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > logoMaxBytes || len(b) == 0 || isHTML(b) {
		return nil, errors.New(link + ": not a picture")
	}
	return b, nil
}
