package datescore

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

func TestEval(t *testing.T) {
	for _, c := range []struct{ call, want string }{
		{"Weekday|2027-01-01", "Friday"},
		{"Long|2028-02-29", "Tuesday, February 29, 2028"},
		{"Between|2027-02-27|2027-03-02", "3"},
		{"Between|2028-02-27|2028-03-02", "4"},
		{"Between|2027-03-02|2027-02-27", "-3"},
		{"Between|1600-01-01|2000-01-01", "146097"},
		{"Later|2026-12-31|1", "2027-01-01"},
		{"Later|2026-12-31|soon", "?"},
		{"Later|2026-12-31|999999", "?"},
		{"Weekday|2027-02-29", "?"},
		{"Between|2027-01-01|", "?"},
	} {
		p := strings.Split(c.call, "|")
		if got, err := Eval(p[0], p[1:]); err != nil || got != c.want {
			t.Errorf("%s = %q, %v, want %q", c.call, got, err, c.want)
		}
	}
}

func TestCheck(t *testing.T) {
	for fn, n := range map[string]int{"Weekday": 1, "Long": 1, "Between": 2, "Later": 2} {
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
