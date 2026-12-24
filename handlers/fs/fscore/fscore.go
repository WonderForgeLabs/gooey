// Package fscore is the fs namespace's reads as functions over an fs.FS:
// the logic the native provider (handlers/fs) and the WASM pack
// (hosts/packs/fs) share. What may be read is not decided here: the fs.FS
// is the grant's extent.
package fscore

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// The functions a page reads files with.
const (
	NameRead = "Read"
	NameList = "List"
	NameStat = "Stat"
	NameGlob = "Glob"
)

// Names lists them, in AllNames' order.
func Names() []string { return []string{NameRead, NameList, NameStat, NameGlob} }

// DefaultMaxRead is Read's cap unless the host sets another.
const DefaultMaxRead = 1 << 20

// Check is the load-time checks of one call: the function, its arity, and
// a literal path or pattern.
func Check(fn string, args []pure.Arg) error {
	what := "the path"
	switch fn {
	case NameRead, NameStat:
	case NameList:
		what = "the directory"
	case NameGlob:
		what = "the pattern"
	default:
		return fmt.Errorf("unknown function %q; fs reads: %s", fn, strings.Join(Names(), ", "))
	}
	if len(args) != 1 {
		return fmt.Errorf("%s takes 1 argument (%s), got %d", fn, what, len(args))
	}
	a := args[0]
	if !a.Literal {
		return nil
	}
	if fn == NameGlob {
		if _, err := path.Match(a.Text, ""); err != nil {
			return fmt.Errorf("Glob: %q is not a valid pattern: %v", a.Text, err)
		}
		return nil
	}
	if !fs.ValidPath(a.Text) {
		return fmt.Errorf("%s: %q is not a valid path — fs paths are relative, slash-separated, without \"..\" (fs.ValidPath)", fn, a.Text)
	}
	return nil
}

// Files is what a page may read.
type Files struct {
	FS fs.FS
	// MaxRead is the most bytes Read gives. A larger file is an error and
	// not a part of the file: a silently cut file is corrupt data.
	MaxRead int64
	// Raise ends the message about a file over MaxRead: how to raise it.
	Raise string
}

// Run is fn of arg, a function and an argument that passed Check. A
// failure is an "ERROR: …" text, the house v1 convention.
func (f Files) Run(fn, arg string) string {
	if fn == NameGlob {
		return f.glob(arg)
	}
	if !fs.ValidPath(arg) {
		return BadPath(arg)
	}
	switch fn {
	case NameList:
		return f.list(arg)
	case NameStat:
		return f.stat(arg)
	}
	return f.read(arg)
}

// BadPath is the text for a path that is not an fs.ValidPath.
func BadPath(name string) string {
	return fmt.Sprintf("ERROR: %q: not a valid path — fs paths are relative, slash-separated, without \"..\"", name)
}

// read enforces the cap by reading one byte past it: no Stat round-trip,
// no time-of-check gap, works on FSes that report no size.
func (f Files) read(name string) string {
	file, err := f.FS.Open(name)
	if err != nil {
		return "ERROR: " + err.Error()
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, f.MaxRead+1))
	if err != nil {
		return fmt.Sprintf("ERROR: fs:Read %s: %s", name, err)
	}
	if int64(len(data)) > f.MaxRead {
		return fmt.Sprintf("ERROR: fs:Read %s: file exceeds the %d-byte cap%s", name, f.MaxRead, f.Raise)
	}
	return string(data)
}

// entry is the JSON shape List and Stat deliver, documented in package
// fshandlers' comment; change it there too or not at all.
type entry struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Dir     bool   `json:"dir"`
	ModTime string `json:"modTime"`
}

func entryOf(info fs.FileInfo) entry {
	e := entry{Name: info.Name(), Size: info.Size(), Dir: info.IsDir()}
	if t := info.ModTime(); !t.IsZero() {
		e.ModTime = t.UTC().Format(time.RFC3339Nano)
	}
	return e
}

func (f Files) list(name string) string {
	des, err := fs.ReadDir(f.FS, name)
	if err != nil {
		return "ERROR: " + err.Error()
	}
	entries := make([]entry, 0, len(des))
	for _, de := range des {
		info, err := de.Info()
		if err != nil {
			return fmt.Sprintf("ERROR: fs:List %s: %s", name, err)
		}
		entries = append(entries, entryOf(info))
	}
	return mustJSON(entries)
}

func (f Files) stat(name string) string {
	info, err := fs.Stat(f.FS, name)
	if err != nil {
		return "ERROR: " + err.Error()
	}
	return mustJSON(entryOf(info))
}

func (f Files) glob(pattern string) string {
	matches, err := fs.Glob(f.FS, pattern)
	if err != nil {
		return fmt.Sprintf("ERROR: fs:Glob %s: %s", pattern, err)
	}
	if matches == nil {
		matches = []string{}
	}
	return mustJSON(matches)
}

// mustJSON marshals values whose types cannot fail to marshal.
func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "ERROR: " + err.Error() // unreachable for entry/[]string
	}
	return string(b)
}
