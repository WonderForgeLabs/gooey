package host

import (
	"errors"
	"path/filepath"
	"strings"
)

// processRequest encodes a request for gooey_host.process_run: dir made
// absolute, then name and its args, each ended by a NUL byte. It returns
// the absolute dir too, for errors. It has no build tag so that native
// tests reach it; only the wasip1 Run calls it.
func processRequest(dir, name string, args ...string) (abs string, req []byte, err error) {
	abs, err = filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	parts := append([]string{abs, name}, args...)
	for _, p := range parts {
		if strings.IndexByte(p, 0) >= 0 {
			return "", nil, errors.New("host: a NUL byte in a process request")
		}
	}
	return abs, []byte(strings.Join(parts, "\x00") + "\x00"), nil
}
