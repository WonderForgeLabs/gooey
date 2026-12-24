package envcore_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/handlers/env/envcore"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// source holds what a page may read; any other name is refused.
type source map[string]string

func (s source) Get(name string) (string, error) {
	if v, ok := s[name]; ok {
		return v, nil
	}
	return "", errors.New(name + " refused")
}

func (s source) Names() []string { return []string{"A", "EMPTY"} }

func lit(s string) pure.Arg   { return pure.Arg{Literal: true, Text: s} }
func bound(p string) pure.Arg { return pure.Arg{Path: p} }

func TestCheck(t *testing.T) {
	p := envcore.Pack(source{"A": "1", "EMPTY": ""})
	for _, c := range []struct {
		fn   string
		args []pure.Arg
		want string // "" passes
	}{
		{"Get", []pure.Arg{lit("A")}, ""},
		{"Get", []pure.Arg{lit("A"), bound("Fallback")}, ""},
		{"Get", []pure.Arg{lit("SECRET")}, "SECRET refused"},
		{"Get", []pure.Arg{lit("SECRET"), lit("x")}, "SECRET refused"},
		{"Get", []pure.Arg{bound("Which")}, "not .Which"},
		{"Get", nil, "got 0 arguments"},
		{"Get", []pure.Arg{lit("A"), lit("b"), lit("c")}, "got 3 arguments"},
		{"Names", nil, ""},
		{"Names", []pure.Arg{lit("A")}, "Names takes no arguments"},
		{"Set", []pure.Arg{lit("A"), lit("b")}, `unknown function "Set"; env reads: Get, Names`},
	} {
		err := p.Check(c.fn, c.args)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("Check(%s, %+v) = %v, want %q", c.fn, c.args, err, c.want)
		}
	}
}

func TestEval(t *testing.T) {
	p := envcore.Pack(source{"A": "1", "EMPTY": ""})
	for _, c := range []struct {
		fn   string
		args []string
		want string
	}{
		{"Get", []string{"A"}, "1"},
		{"Get", []string{"A", "fallback"}, "1"},
		{"Get", []string{"EMPTY", "fallback"}, "fallback"},
		{"Names", nil, "A, EMPTY"},
	} {
		if got, err := p.Eval(c.fn, c.args); err != nil || got != c.want {
			t.Errorf("Eval(%s, %q) = %q, %v, want %q", c.fn, c.args, got, err, c.want)
		}
	}
	// A name refused after the page loaded has no value, fallback or not.
	if got, err := p.Eval("Get", []string{"SECRET", "fallback"}); err == nil || got != "" {
		t.Errorf(`Eval(Get, SECRET) = %q, %v, want "" and an error`, got, err)
	}
}
