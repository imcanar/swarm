package main

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// The player's channel panel (controls.lua): the channels of one of the
// viewer's lists, with their logos and what each shows now, to change channel
// without leaving the player. The app sends it as JSON with script-message
// canalpeer-channels; the panel answers "play <id>", and Page Up / Page Down
// go to the previous or next channel of the list.

const (
	panelMaxItems = 2000
	panelEvery    = 30 * time.Second // what is on changes: sent again
	panelLiveNear = 20               // channels either side of the one playing whose signal is checked
)

type panelItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group,omitempty"`
	Logo  string `json:"logo,omitempty"` // a stored picture (logo.go), logoPx square
	Now   *onNow `json:"now,omitempty"`
	Live  string `json:"live,omitempty"` // "on" someone broadcasts it, "off" nobody (status.go)
}

type panelData struct {
	List    string      `json:"list"`
	Current string      `json:"current"`
	Px      int         `json:"px"`
	Items   []panelItem `json:"items"`
}

// panelList is the list the panel shows while id plays: the launcher's open
// list if id is in it, else the first list with id, else the open list.
func panelList(ls []channelList, open int, id string) (channelList, bool) {
	if len(ls) == 0 {
		return channelList{}, false
	}
	has := func(l channelList) bool {
		return slices.ContainsFunc(l.Channels, func(c listChannel) bool { return c.ID == id })
	}
	if open >= 0 && open < len(ls) && has(ls[open]) {
		return ls[open], true
	}
	for _, l := range ls {
		if has(l) {
			return l, true
		}
	}
	if open < 0 || open >= len(ls) {
		open = 0
	}
	return ls[open], true
}

// channelPanel is what the panel shows while id plays. Closed (not open), it
// asks for no signal, and for no logo but those where it will open.
func channelPanel(dir, id string, now time.Time, open bool) panelData {
	p := panelData{Current: id, Px: logoPx, Items: []panelItem{}}
	l, ok := panelList(loadLists(dir), int(openList.Load()), id)
	if !ok {
		return p
	}
	p.List = l.Name
	g := panelGuide(dir, l.Epg)
	ids := make([]string, 0, len(l.Channels))
	for _, c := range l.Channels {
		ids = append(ids, c.ID)
	}
	// As the launcher shows them: a group's channels together, one name each.
	order, groups := groupOrder(l.Channels)
	near := panelNear(ids, order, id)
	if open {
		liveStates(dir, near)
	}
	live := liveSeen(ids)
	for _, i := range order {
		c := l.Channels[i]
		if len(p.Items) == panelMaxItems {
			break
		}
		name := c.Name
		if name == "" {
			name = txtUnnamed + shortID(c.ID)
		}
		logo := storedLogo(dir, c.Logo)
		if logo == "" && (open || slices.Contains(near, c.ID)) {
			logo = logoFile(dir, c.Logo)
		}
		p.Items = append(p.Items, panelItem{ID: c.ID, Name: name, Group: groups[strings.ToLower(strings.TrimSpace(c.Group))], Logo: logo, Now: showsAt(g, c, now), Live: live[c.ID]})
	}
	return p
}

// panelNear are the channels around the one playing, which is where the panel
// opens: only their signal is asked.
func panelNear(ids []string, order []int, id string) []string {
	at := max(0, slices.IndexFunc(order, func(i int) bool { return ids[i] == id }))
	var near []string
	for _, i := range order[max(0, at-panelLiveNear):min(len(order), at+panelLiveNear)] {
		near = append(near, ids[i])
	}
	return near
}

// neighbour is the channel step places after id in the panel's list
// (wrapping round), or "" when there is none.
func neighbour(p panelData, id string, step int) string {
	n := len(p.Items)
	if n == 0 {
		return ""
	}
	i := slices.IndexFunc(p.Items, func(it panelItem) bool { return it.ID == id })
	if i < 0 {
		if step > 0 {
			return p.Items[0].ID
		}
		return p.Items[n-1].ID
	}
	return p.Items[((i+step)%n+n)%n].ID
}

// sendPanel hands the controls the panel when it changed, or when force.
func (p *player) sendPanel(force bool) {
	if p.settingsDir == "" {
		return
	}
	ver := [3]int{guideVersion(), logoVersion(), statusVersion()}
	if !p.panelOpen { // nobody sees its logos and dots: with the next one
		ver[1], ver[2] = p.panelVer[1], p.panelVer[2]
	}
	if !force && ver == p.panelVer && p.now()-p.panelAt < panelEvery.Milliseconds() {
		return
	}
	p.panelVer, p.panelAt = ver, p.now()
	p.panel = channelPanel(p.settingsDir, p.id, time.UnixMilli(p.now()), p.panelOpen)
	b, _ := json.Marshal(p.panel)
	if s := string(b); s != p.panelSent || force {
		p.panelSent = s
		p.m.command("script-message", "canalpeer-channels", s)
	}
}

// panelShown: the controls opened or closed the panel.
func (p *player) panelShown(open bool) {
	p.panelOpen = open
	if open {
		p.panelAt = 0 // made again now: closed, it was let grow old
		p.sendPanel(false)
	}
}

// zap plays the channel step places from the one playing in the panel's list.
func (p *player) zap(step int) {
	if p.panel.Items == nil {
		p.panel = channelPanel(p.settingsDir, p.id, time.UnixMilli(p.now()), p.panelOpen)
	}
	if next := neighbour(p.panel, p.id, step); next != "" {
		p.switchTo(next)
	}
}
