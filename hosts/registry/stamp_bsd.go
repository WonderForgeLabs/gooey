//go:build darwin || ios || freebsd || netbsd

package registry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// fileExtra is the inode and change time of fi: a rewrite in place
// changes the change time even when it keeps the size and the
// modification time.
func fileExtra(fi fs.FileInfo) [3]int64 {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return [3]int64{}
	}
	return [3]int64{int64(st.Ino), int64(st.Ctimespec.Sec), int64(st.Ctimespec.Nsec)}
}

// dirIdentity names the layout directory dir by its device and inode,
// so every name that resolves to it shares one cache entry, and stamps
// it with its change time, so a directory made again on a recycled
// inode is told from the one it replaced.
func dirIdentity(dir *os.Root, _ string) (key, stamp string, err error) {
	fi, err := dir.Stat(".")
	if err != nil {
		return "", "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", "", errors.New("no device and inode")
	}
	return fmt.Sprintf("dev %d ino %d", uint64(st.Dev), uint64(st.Ino)),
		fmt.Sprintf("ctime %d.%09d", int64(st.Ctimespec.Sec), int64(st.Ctimespec.Nsec)), nil
}
