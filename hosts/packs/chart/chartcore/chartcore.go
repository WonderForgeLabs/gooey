// Package chartcore is the chart pack's logic as a pure.Pack: bars and
// sparklines out of block characters. A blank or unreadable number draws
// as 0.
package chartcore

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// maxWidth bounds a bar: no terminal is wider in practice.
const maxWidth = 400

// names is the inventory; the unknown-function error lists it.
var names = []string{"Bar", "Spark"}

// Pack is chart's logic.
var Pack = pure.Pack{Names: names, Check: Check, Eval: Eval}

// Check is every load-time check for one call site. A width is layout
// configuration, so it is a literal, as in the str pack.
func Check(fn string, args []pure.Arg) error {
	switch fn {
	case "Bar":
		if len(args) != 3 {
			return fmt.Errorf("Bar takes 3 arguments (the value, the full value and a width), got %d", len(args))
		}
		if !args[2].Literal {
			return fmt.Errorf("Bar width must be a backtick literal, not .%s", args[2].Path)
		}
		_, err := width(args[2].Text)
		return err
	case "Spark":
		if len(args) < 2 {
			return fmt.Errorf("Spark takes at least 2 values, got %d", len(args))
		}
		return nil
	}
	return fmt.Errorf("unknown function %q; chart provides: %s", fn, strings.Join(names, ", "))
}

func width(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > maxWidth {
		return 0, fmt.Errorf("Bar width `%s` is not a whole number from 1 to %d", s, maxWidth)
	}
	return n, nil
}

// Eval runs fn on its arguments' current text.
func Eval(fn string, args []string) (string, error) {
	switch fn {
	case "Bar":
		w, err := width(args[2])
		if err != nil {
			return "", err
		}
		share := 0.0
		if full := number(args[1]); full > 0 {
			share = math.Max(0, math.Min(1, number(args[0])/full))
		}
		eighths := int(math.Round(share * float64(w) * 8))
		bar := strings.Repeat("█", eighths/8)
		if r := eighths % 8; r > 0 {
			bar += string([]rune("▏▎▍▌▋▊▉")[r-1])
		}
		return bar + strings.Repeat("·", w-(eighths+7)/8), nil
	case "Spark":
		top := 0.0
		for _, a := range args {
			top = math.Max(top, number(a))
		}
		var b strings.Builder
		for _, a := range args {
			level := 0
			if n := number(a); top > 0 && n > 0 {
				level = int(math.Round(n / top * 7))
			}
			b.WriteRune([]rune("▁▂▃▄▅▆▇█")[level])
		}
		return b.String(), nil
	}
	return "", fmt.Errorf("unknown function %q; chart provides: %s", fn, strings.Join(names, ", "))
}

func number(s string) float64 {
	n, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0
	}
	return n
}
