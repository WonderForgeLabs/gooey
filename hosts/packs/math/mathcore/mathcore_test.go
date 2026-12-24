package mathcore

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

func TestEval(t *testing.T) {
	for _, c := range []struct{ call, want string }{
		{"Add|1|2|3.5", "6.5"},
		{"Add|0.1|0.2", "0.3"},
		{"Add|true|false|", "1"},
		{"Sub|1,200|900", "300"},
		{"Sub|0|0", "0"},
		{"Mul|3|4|0.5", "6"},
		{"Div|1|3", "0.333333"},
		{"Div|1|0", "?"},
		{"Percent|450|1200", "38%"},
		{"Percent|1|0", "?"},
		{"Add|1|two", "?"},
		{"Add|1|NaN", "?"},
		{"Cost|$|2|14|true|1.5|false|99", "$29.50"},
		{"Cost|$|1000|1234.5", "$1,234,500.00"},
		{"Cost|€|1|-3", "-€3.00"},
		{"Bill|$|20|4|2|50", "$30.00"},
		{"Bill|$|20|0|2|50", "?"},
	} {
		p := strings.Split(c.call, "|")
		if got, err := Eval(p[0], p[1:]); err != nil || got != c.want {
			t.Errorf("%s = %q, %v, want %q", c.call, got, err, c.want)
		}
	}
}

func TestCheck(t *testing.T) {
	for fn, bad := range map[string]int{"Add": 1, "Mul": 1, "Sub": 3, "Div": 1, "Percent": 1, "Cost": 2, "Bill": 4, "Nope": 2} {
		if err := Check(fn, make([]pure.Arg, bad)); err == nil {
			t.Errorf("%s with %d arguments passed", fn, bad)
		}
	}
	for fn, good := range map[string]int{"Add": 3, "Mul": 2, "Sub": 2, "Div": 2, "Percent": 2, "Cost": 5, "Bill": 7} {
		if err := Check(fn, make([]pure.Arg, good)); err != nil {
			t.Errorf("%s with %d arguments: %v", fn, good, err)
		}
		if _, err := Eval(fn, make([]string, good)); err != nil {
			t.Errorf("%s on blanks: %v", fn, err)
		}
	}
}
