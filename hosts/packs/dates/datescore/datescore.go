// Package datescore is the dates pack's logic as a pure.Pack: calendar
// arithmetic on yyyy-mm-dd dates. A pack has no clock, so there is no
// "today": the page says which days it means. A date that does not read
// gives Unknown, because a page's user is still typing.
package datescore

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// Unknown is the result when a date or a number of days does not read.
const Unknown = "?"

// maxDays bounds Later: a century either way.
const maxDays = 36525

// names is the inventory; the unknown-function error lists it.
var names = []string{"Weekday", "Between", "Later", "Long"}

// Pack is dates' logic.
var Pack = pure.Pack{Names: names, Check: Check, Eval: Eval}

// Check is every load-time check for one call site.
func Check(fn string, args []pure.Arg) error {
	want := 0
	switch fn {
	case "Weekday", "Long":
		want = 1
	case "Between", "Later":
		want = 2
	default:
		return fmt.Errorf("unknown function %q; dates provides: %s", fn, strings.Join(names, ", "))
	}
	if len(args) != want {
		return fmt.Errorf("%s takes %d argument(s), got %d", fn, want, len(args))
	}
	return nil
}

// Eval runs fn on its arguments' current text.
func Eval(fn string, args []string) (string, error) {
	d, err := day(args[0])
	if err != nil {
		return Unknown, nil
	}
	switch fn {
	case "Weekday":
		return d.Weekday().String(), nil
	case "Long":
		return d.Format("Monday, January 2, 2006"), nil
	case "Between":
		e, err := day(args[1])
		if err != nil {
			return Unknown, nil
		}
		// By seconds: a time.Duration holds no more than 292 years.
		return strconv.FormatInt((e.Unix()-d.Unix())/(24*60*60), 10), nil
	case "Later":
		n, err := strconv.Atoi(strings.TrimSpace(args[1]))
		if err != nil || n < -maxDays || n > maxDays {
			return Unknown, nil
		}
		return d.AddDate(0, 0, n).Format(time.DateOnly), nil
	}
	return "", fmt.Errorf("unknown function %q; dates provides: %s", fn, strings.Join(names, ", "))
}

func day(s string) (time.Time, error) { return time.Parse(time.DateOnly, strings.TrimSpace(s)) }
