package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/render"
)

func TestAReasonIsBrokenWhereItsRowsEnd(t *testing.T) {
	for _, c := range []struct {
		text string
		w    int
		want []string
	}{
		{"one two three", 7, []string{"one two", "three"}},
		{"one\ntwo", 7, []string{"one", "two"}},
		{"a longerthanit b", 6, []string{"a", "longer", "thanit", "b"}},
		{"日本語です", 4, []string{"日本", "語で", "す"}},
		{"日", 1, []string{"日"}}, // it fits nowhere, and ends all the same
		{"a\x1b[31mb", 20, []string{`a\x1b[31mb`}},
		{"", 5, []string{""}},
	} {
		got := broken(c.text, c.w)
		if !slices.Equal(got, c.want) {
			t.Errorf("broken(%q, %d) = %q, want %q", c.text, c.w, got, c.want)
		}
		for _, l := range got {
			if c.w > 1 && render.StringWidth(l) > c.w {
				t.Errorf("%q is wider than %d", l, c.w)
			}
		}
	}
	if got := broken("x", 0); strings.Join(got, "") != "x" {
		t.Errorf("with no room it is %q", got)
	}
}
