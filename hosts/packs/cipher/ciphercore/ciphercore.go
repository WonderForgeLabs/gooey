// Package ciphercore is the cipher pack's logic as a pure.Pack: toy codes
// for a page to play with. None of them keeps a secret.
package ciphercore

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// names is the inventory; the unknown-function error lists it.
var names = []string{"Caesar", "Morse", "Binary", "Reverse"}

// Pack is cipher's logic.
var Pack = pure.Pack{Names: names, Check: Check, Eval: Eval}

// Check is every load-time check for one call site.
func Check(fn string, args []pure.Arg) error {
	want := 1
	switch fn {
	case "Caesar":
		want = 2
	case "Morse", "Binary", "Reverse":
	default:
		return fmt.Errorf("unknown function %q; cipher provides: %s", fn, strings.Join(names, ", "))
	}
	if len(args) != want {
		return fmt.Errorf("%s takes %d argument(s), got %d", fn, want, len(args))
	}
	return nil
}

var morse = map[rune]string{
	'A': ".-", 'B': "-...", 'C': "-.-.", 'D': "-..", 'E': ".", 'F': "..-.",
	'G': "--.", 'H': "....", 'I': "..", 'J': ".---", 'K': "-.-", 'L': ".-..",
	'M': "--", 'N': "-.", 'O': "---", 'P': ".--.", 'Q': "--.-", 'R': ".-.",
	'S': "...", 'T': "-", 'U': "..-", 'V': "...-", 'W': ".--", 'X': "-..-",
	'Y': "-.--", 'Z': "--..",
	'0': "-----", '1': ".----", '2': "..---", '3': "...--", '4': "....-",
	'5': ".....", '6': "-....", '7': "--...", '8': "---..", '9': "----.",
	' ': "/",
}

// Eval runs fn on its arguments' current text.
func Eval(fn string, args []string) (string, error) {
	s := args[0]
	switch fn {
	case "Caesar":
		// A shift that does not read is no shift: its user is typing it.
		n, err := strconv.Atoi(strings.TrimSpace(args[1]))
		if err != nil {
			n = 0
		}
		n = (n%26 + 26) % 26
		return strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z':
				return 'a' + (r-'a'+rune(n))%26
			case r >= 'A' && r <= 'Z':
				return 'A' + (r-'A'+rune(n))%26
			}
			return r
		}, s), nil
	case "Morse":
		var out []string
		for _, r := range s {
			if m, ok := morse[unicode.ToUpper(r)]; ok {
				out = append(out, m)
			}
		}
		return strings.Join(out, " "), nil
	case "Binary":
		out := make([]string, len(s))
		for i := range len(s) {
			out[i] = fmt.Sprintf("%08b", s[i])
		}
		return strings.Join(out, " "), nil
	case "Reverse":
		r := []rune(s)
		slices.Reverse(r)
		return string(r), nil
	}
	return "", fmt.Errorf("unknown function %q; cipher provides: %s", fn, strings.Join(names, ", "))
}
