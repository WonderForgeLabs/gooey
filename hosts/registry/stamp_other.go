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

// dirIdentity names the layout directory by its real path, symlinks
// resolved, so every name that resolves to it shares one cache entry.
// The bytes served still come through os.Root; the path only keys the
// cache. With no change time to read, the path is the stamp too.
func dirIdentity(_ *os.Root, path string) (key, stamp string, err error) {
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", err
	}
	p = filepath.Clean(p)
	return "path " + p, p, nil
}
