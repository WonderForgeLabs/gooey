package escape_test

import (
	"testing"

	"github.com/WonderForgeLabs/gooey/hosts/player/internal/escape"
)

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
