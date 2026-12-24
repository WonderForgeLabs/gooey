// Package mathcore is the math pack's logic as a pure.Pack: arithmetic on
// what a page holds. A markup call takes no nested call, so each function
// does a whole sum: Cost and Bill take their lines as quantity and price
// pairs.
//
// An argument is text. Blank is 0, true is 1 and false is 0, so a
// checkbox can be a quantity. Text that is not a number makes the result
// Unknown rather than an error, because a page's user is still typing.
package mathcore

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// Unknown is the result when an argument is not a number, or the sum has
// no finite answer.
const Unknown = "?"

// names is the inventory; the unknown-function error lists it.
var names = []string{"Add", "Sub", "Mul", "Div", "Percent", "Cost", "Bill"}

// Pack is math's logic.
var Pack = pure.Pack{
	Names: names,
	Check: Check,
	Eval:  Eval,
}

// Check is every load-time check for one call site.
func Check(fn string, args []pure.Arg) error {
	n := len(args)
	switch fn {
	case "Add", "Mul":
		if n < 2 {
			return fmt.Errorf("%s takes at least 2 numbers, got %d", fn, n)
		}
	case "Sub", "Div", "Percent":
		if n != 2 {
			return fmt.Errorf("%s takes 2 numbers, got %d", fn, n)
		}
	case "Cost":
		if n < 3 || n%2 != 1 {
			return fmt.Errorf("Cost takes a currency sign, then a quantity and a price for each line, got %d arguments", n)
		}
	case "Bill":
		if n < 5 || n%2 != 1 {
			return fmt.Errorf("Bill takes a currency sign, a percentage to add, the number of people sharing, then a quantity and a price for each line, got %d arguments", n)
		}
	default:
		return fmt.Errorf("unknown function %q; math provides: %s", fn, strings.Join(names, ", "))
	}
	return nil
}

// Eval runs fn on its arguments' current text.
func Eval(fn string, args []string) (string, error) {
	sign := ""
	if fn == "Cost" || fn == "Bill" {
		sign, args = args[0], args[1:]
	}
	v, ok := numbers(args)
	if !ok {
		return Unknown, nil
	}
	switch fn {
	case "Add":
		sum := 0.0
		for _, n := range v {
			sum += n
		}
		return plain(sum), nil
	case "Mul":
		product := 1.0
		for _, n := range v {
			product *= n
		}
		return plain(product), nil
	case "Sub":
		return plain(v[0] - v[1]), nil
	case "Div":
		return plain(v[0] / v[1]), nil
	case "Percent":
		p := plain(math.Round(100 * v[0] / v[1]))
		if p == Unknown {
			return p, nil
		}
		return p + "%", nil
	case "Cost":
		return money(sign, lines(v)), nil
	case "Bill":
		return money(sign, lines(v[2:])*(1+v[0]/100)/v[1]), nil
	}
	return "", fmt.Errorf("unknown function %q; math provides: %s", fn, strings.Join(names, ", "))
}

func numbers(args []string) ([]float64, bool) {
	out := make([]float64, len(args))
	for i, a := range args {
		switch a = strings.TrimSpace(a); a {
		case "", "false":
		case "true":
			out[i] = 1
		default:
			n, err := strconv.ParseFloat(strings.ReplaceAll(a, ",", ""), 64)
			if err != nil || !finite(n) {
				return nil, false
			}
			out[i] = n
		}
	}
	return out, true
}

// lines is the total of quantity and price pairs.
func lines(v []float64) float64 {
	sum := 0.0
	for i := 0; i+1 < len(v); i += 2 {
		sum += v[i] * v[i+1]
	}
	return sum
}

func finite(n float64) bool { return !math.IsNaN(n) && !math.IsInf(n, 0) }

// plain is n with at most 6 decimals and no trailing zeros.
func plain(n float64) string {
	if !finite(n) {
		return Unknown
	}
	s := strconv.FormatFloat(n, 'f', 6, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "-0" {
		return "0"
	}
	return s
}

// money is n to the cent, with the sign in front and commas in the
// thousands.
func money(sign string, n float64) string {
	if !finite(n) {
		return Unknown
	}
	s := strconv.FormatFloat(math.Abs(n), 'f', 2, 64)
	whole, cents, _ := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if n < 0 && s != "0.00" {
		sign = "-" + sign
	}
	return sign + whole + "." + cents
}
