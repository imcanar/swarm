// Package atomicfile replaces files whole: after a crash or a power cut the
// old file or the new one is there, never a torn or empty one.
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write replaces path with b, through a temporary file in its directory named
// by pattern (as os.CreateTemp's), readable by the owner only.
func Write(path, pattern string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(f.Name())
		return err
	}
	return Commit(f, path)
}

// Commit makes the written temporary file f the file at path: synced before
// the rename, so the rename never lands ahead of the data, and the directory
// synced after, so the rename itself survives a power cut. f is closed, and
// removed if anything fails.
func Commit(f *os.File, path string) error {
	err := f.Sync()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// syncDir flushes a directory's entries. Some systems cannot (Windows):
// the rename is done all the same.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	d.Sync()
	d.Close()
}
