package mobile

import (
	"canalpeer.com/core/lists"
	"sync"

	"canalpeer.com/core/route"
	"canalpeer.com/core/stats"
)

func init() { stats.Roots = roots }

var openOnce sync.Once

// SetStats turns the reports to canalpeer.com (the app opening, a channel
// starting) on or off. Resolving a channel the device does not know still
// asks the site: that is how it plays, not a report.
func SetStats(on bool) { stats.SetEnabled(on) }

// ReportOpen tells canalpeer.com the app was opened, once per process, and
// returns at once. It configures the route first, as Start does; dataDir
// keeps the install id ("" reports nothing).
func ReportOpen(platform, version, vpnMode, dataDir string) {
	lists.SetVersion(version) // downloads may be running: not lists.Version
	openOnce.Do(func() {
		route.Configure(vpnMode, dataDir)
		stats.Open(platform, version, dataDir)
	})
}
