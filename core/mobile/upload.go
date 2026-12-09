package mobile

import (
	"sync/atomic"

	"canalpeer.com/core/ace"
)

// uploadKBps is how much this device serves to the swarm it watches from, for
// the whole process: kilobytes per second, 0 for no limit, negative for none.
var uploadKBps atomic.Int64

// SetUpload sets what this device serves to other peers: kbps kilobytes per
// second, 0 for no limit, a negative number to serve nothing. A channel that
// is playing follows at once; a movie, from the next one.
func SetUpload(kbps int64) { uploadKBps.Store(kbps) }

// uploadLimit is SetUpload's choice in ace's terms (bytes per second).
func uploadLimit() int64 {
	switch k := uploadKBps.Load(); {
	case k < 0:
		return ace.UploadOff
	default:
		return k * 1000
	}
}
