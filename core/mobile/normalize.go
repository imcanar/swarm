package mobile

import "canalpeer.com/core/ace"

// infohashPrefix marks a channel known only by its swarm's infohash (ace.InfohashPrefix).
const infohashPrefix = ace.InfohashPrefix

// Normalize turns whatever the browser, the user or another app hands over
// into a content id, or infohashPrefix and an infohash (ace.Normalize).
func Normalize(input string) (string, error) { return ace.Normalize(input) }
