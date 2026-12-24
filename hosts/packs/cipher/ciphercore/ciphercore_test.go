package ciphercore

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

func TestEval(t *testing.T) {
	for _, c := range []struct{ call, want string }{
		{"Caesar|Hello, Zoe!|3", "Khoor, Crh!"},
		{"Caesar|Khoor, Crh!|-3", "Hello, Zoe!"},
		{"Caesar|abc|x", "abc"},
		{"Caesar|abc|261", "bcd"},
		{"Morse|sos 1!", "... --- ... / .----"},
		{"Binary|Hi", "01001000 01101001"},
		{"Binary|", ""},
		{"Reverse|wörld", "dlröw"},
	} {
		p := strings.Split(c.call, "|")
		if got, err := Eval(p[0], p[1:]); err != nil || got != c.want {
			t.Errorf("%s = %q, %v, want %q", c.call, got, err, c.want)
		}
	}
}

func TestCheck(t *testing.T) {
	for fn, n := range map[string]int{"Caesar": 2, "Morse": 1, "Binary": 1, "Reverse": 1} {
		if err := Check(fn, make([]pure.Arg, n)); err != nil {
			t.Error(err)
		}
		if Check(fn, make([]pure.Arg, n+1)) == nil {
			t.Errorf("%s with %d arguments passed", fn, n+1)
		}
	}
	if Check("Nope", nil) == nil {
		t.Error("Nope passed")
	}
}
