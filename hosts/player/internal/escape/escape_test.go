package escape_test

import (
	"bufio"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/hosts/player/internal/escape"
)

// The vectors the Rust host's escape tests read too
// (hosts/rust/gooey-host/src/escape.rs): one `hex(input) hex(output)`
// per line, "-" for no bytes.
func TestControlsMatchesTheSharedVectors(t *testing.T) {
	f, err := os.Open("../../../testdata/escape-vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	decode := func(h string) string {
		if h == "-" {
			return ""
		}
		b, err := hex.DecodeString(h)
		if err != nil {
			t.Fatalf("%q: %v", h, err)
		}
		return string(b)
	}
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		in, out, ok := strings.Cut(line, " ")
		if !ok {
			t.Fatalf("not two fields: %q", line)
		}
		if got, want := escape.Controls(decode(in)), decode(out); got != want {
			t.Errorf("Controls(%q) = %q, want %q", decode(in), got, want)
		}
		n++
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no vectors read")
	}
}

func TestControlsWritesEachControlAsAnEscape(t *testing.T) {
	for in, want := range map[string]string{
		"a\x1bb\x07c\u009bd\x7fe": `a\x1bb\x07c\u009bd\x7fe`,
		"a\nb\rc\td":              `a\x0ab\x0dc\x09d`,
		"a\x9bb":                  `a\x9bb`,
		"a\xffb":                  `a\xffb`,
		"héllo 日本 �":              "héllo 日本 �",
	} {
		if got := escape.Controls(in); got != want {
			t.Errorf("Controls(%q) = %q, want %q", in, got, want)
		}
		if got := escape.Controls(escape.Controls(in)); got != want {
			t.Errorf("Controls twice of %q = %q, want %q", in, got, want)
		}
	}
}
