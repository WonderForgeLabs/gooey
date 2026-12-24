package fscore

import (
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

func TestCheck(t *testing.T) {
	lit := func(s string) pure.Arg { return pure.Arg{Literal: true, Text: s} }
	bound := pure.Arg{Path: "P"}
	for _, c := range []struct {
		fn   string
		args []pure.Arg
		want string // "" is no error
	}{
		{NameRead, []pure.Arg{lit("a/b.txt")}, ""},
		{NameRead, []pure.Arg{bound}, ""},
		{NameGlob, []pure.Arg{lit("*.md")}, ""},
		{NameRead, []pure.Arg{lit("../secret")}, "not a valid path"},
		{NameList, []pure.Arg{lit("/etc")}, "not a valid path"},
		{NameGlob, []pure.Arg{lit("[")}, "not a valid pattern"},
		{NameStat, nil, "takes 1 argument (the path), got 0"},
		{NameList, []pure.Arg{bound, bound}, "takes 1 argument (the directory), got 2"},
		{"Write", []pure.Arg{bound, bound}, `unknown function "Write"; fs reads: Read, List, Stat, Glob`},
	} {
		err := Check(c.fn, c.args)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("Check(%s, %+v) = %v, want %q", c.fn, c.args, err, c.want)
		}
	}
}

func TestRun(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f := Files{
		FS: fstest.MapFS{
			"d/a.txt": {Data: []byte("hello"), ModTime: at},
			"d/b.md":  {Data: []byte("0123456789"), ModTime: at},
		},
		MaxRead: 9,
		Raise:   "!",
	}
	a := `{"name":"a.txt","size":5,"dir":false,"modTime":"2026-01-02T03:04:05Z"}`
	for _, c := range []struct{ fn, arg, want string }{
		{NameRead, "d/a.txt", "hello"},
		{NameRead, "d/b.md", "ERROR: fs:Read d/b.md: file exceeds the 9-byte cap!"},
		{NameRead, "../x", BadPath("../x")},
		{NameRead, "none", "ERROR: open none: file does not exist"},
		{NameStat, "d/a.txt", a},
		{NameList, "d", "[" + a + `,{"name":"b.md","size":10,"dir":false,"modTime":"2026-01-02T03:04:05Z"}]`},
		{NameGlob, "d/*.md", `["d/b.md"]`},
		{NameGlob, "*.none", "[]"},
	} {
		if got := f.Run(c.fn, c.arg); got != c.want {
			t.Errorf("%s(%s) = %s, want %s", c.fn, c.arg, got, c.want)
		}
	}
}
