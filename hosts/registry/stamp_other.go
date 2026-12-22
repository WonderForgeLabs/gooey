//go:build !linux && !android && !darwin && !ios && !freebsd && !netbsd

package registry

import (
	"io/fs"
	"os"
	"path/filepath"
)

// fileExtra is empty here: on Windows and the platforms without a
// stamp file of their own, a change is told by the modification time
// (100 ns steps on NTFS) and the size alone.
func fileExtra(fs.FileInfo) [3]int64 { return [3]int64{} }

// dirKey names the layout directory by its real path, symlinks
// resolved, so every name that resolves to it shares one cache entry.
// The bytes served still come through os.Root; the path only keys the
// cache.
func dirKey(_ *os.Root, path string) (string, error) {
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return "path " + filepath.Clean(p), nil
}
