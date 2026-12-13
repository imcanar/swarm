package lists

import (
	"path/filepath"

	"canalpeer.com/core/internal/atomicfile"
)

// writeFileAtomic replaces dir/name whole, so a crash mid-write leaves the old one.
func writeFileAtomic(dir, name string, b []byte) error {
	return atomicfile.Write(filepath.Join(dir, name), name+".tmp*", b)
}
