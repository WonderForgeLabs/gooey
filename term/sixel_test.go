package term

import "testing"

func TestSixelFrom(t *testing.T) {
	for _, c := range []struct {
		name, resp string
		want       bool
	}{
		{"DA1 with 4", "\x1b[?62;4;22c", true},
		{"DA1 without 4", "\x1b[?62;22c", false},
		{"no DA1", "", false},
		{"14 is not 4", "\x1b[?1;14c", false},
		// tmux 3.4 in a client without sixel: the reply that drew
		// "SIXEL IMAGE (24x1)++++" placeholders in cmd/colors.
		{"tmux reports 4", "\x1bP>|tmux 3.4\x1b\\\x1b[?1;2;4c", false},
		{"another terminal's XTVERSION", "\x1bP>|XTerm(390)\x1b\\\x1b[?62;4c", true},
	} {
		if got := sixelFrom(c.resp); got != c.want {
			t.Errorf("%s: sixelFrom(%q) = %v, want %v", c.name, c.resp, got, c.want)
		}
	}
}
