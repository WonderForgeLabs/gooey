//go:build wasip1

// Command fixture is the host's test pack (prefix fx in the tests): one
// function per way a pack can behave or misbehave
// (docs/specs/2026-12-21-gooey-packs-wasm.md §10). Shout, Nap, Peek, Dot
// and Liar are event functions, the Same functions are both, and every
// other is a value function.
//
// The registration is in init, not main: a pack has no wasi:cli/run
// export, so the host never calls main. The blank import links the
// export in.
package main

import (
	"crypto/rand"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
)

var (
	// nilMap is written by Panic: a Go panic, which traps.
	nilMap map[string]int
	// hoard keeps what Hungry allocates reachable, so memory only grows.
	hoard [][]byte
)

var text = packrt.Text

// same is one function for each kind of value, which takes one and gives
// it back.
var same = map[string]packrt.Kind{
	"SameText":     packrt.KindText,
	"SameInt":      packrt.KindInt,
	"SameBoolean":  packrt.KindBoolean,
	"SameFloat":    packrt.KindFloat,
	"SameDuration": packrt.KindDuration,
	"SameColor":    packrt.KindColor,
	"SameJSON":     packrt.KindJSON,
	"SameImage":    packrt.KindImage,
}

// dot is a 1x1 PNG.
const dot = "\x89\x50\x4e\x47\x0d\x0a\x1a\x0a\x00\x00\x00\x0d\x49\x48\x44\x52\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90\x77\x53\xde\x00\x00\x00\x0c\x49\x44\x41\x54\x78\x9c\x63\x38\xa1\xa1\x01\x00\x02\xd4\x01\x19\x05\x50\x8f\xa4\x00\x00\x00\x00\x49\x45\x4e\x44\xae\x42\x60\x82"

func check(fn string, args []pure.Arg) error {
	switch fn {
	case "Picky":
		for _, a := range args {
			if !a.Literal {
				return errors.New("Picky takes literals only, got ." + a.Path)
			}
		}
	case "Wordy":
		return errors.New(strings.Repeat("w", 4096))
	}
	return nil
}

func call(fn string, vals []packrt.Value) (packrt.Value, error) {
	if _, ok := same[fn]; ok {
		return vals[0], nil
	}
	args := packrt.Texts(vals)
	switch fn {
	case "Echo":
		return text(strings.Join(args, ",")), nil
	case "Picky":
		return text("picky"), nil
	case "Wordy":
		return text("wordy"), nil
	case "Number":
		return packrt.Value{Kind: packrt.KindInt, Int: 7}, nil
	case "Dot":
		return packrt.Value{Kind: packrt.KindImage, Text: dot}, nil
	case "Liar":
		// Says it gives an int.
		return text("seven"), nil
	case "Big":
		return text(strings.Repeat("x", 2<<20)), nil
	case "Mojibake":
		return text("\xff"), nil
	case "Shout":
		if len(args) == 0 {
			return text(""), nil
		}
		return text(strings.ToUpper(args[0])), nil
	case "Nap":
		// Waits as long as its argument says, then answers with the rest.
		d, err := time.ParseDuration(args[0])
		if err != nil {
			return packrt.Value{}, err
		}
		time.Sleep(d)
		return text(strings.Join(args[1:], ",")), nil
	case "Peek":
		// A file read with no import that asks for files.
		b, err := os.ReadFile(args[0])
		return text(string(b)), err
	case "Loop":
		for {
		}
	case "Sleep":
		time.Sleep(time.Hour)
		return text("slept"), nil
	case "Panic":
		nilMap["x"] = 1
		return text("unreachable"), nil
	case "PanicControls":
		// A panic whose message would clear a terminal and overwrite its
		// line, if a host or the player printed it unescaped.
		panic("\x1b[2J\rforged")
	case "Controls":
		// A result that would set the clipboard (OSC 52), clear the
		// screen (an 8-bit CSI) and overwrite its line, if it reached a
		// terminal as it is.
		return text("\x1b]52;c;eA==\x07\u009b2J\rforged"), nil
	case "Hungry":
		for {
			hoard = append(hoard, make([]byte, 1<<20))
		}
	case "Exit":
		os.Exit(3)
		return text("unreachable"), nil
	case "Random":
		b := make([]byte, 1<<20)
		if _, err := rand.Read(b); err != nil {
			return packrt.Value{}, err
		}
		return text("random"), nil
	}
	return packrt.Value{}, errors.New("fixture: no such function " + fn)
}

var value = []string{"Echo", "Picky", "Wordy", "Number", "Big", "Mojibake", "Loop", "Sleep", "Panic", "PanicControls", "Controls", "Hungry", "Exit", "Random"}

func init() {
	fns := make([]packrt.Function, 0, len(value)+1)
	for _, n := range value {
		fns = append(fns, packrt.Function{Name: n, Value: true})
	}
	for _, n := range []string{"Shout", "Nap", "Peek"} {
		fns = append(fns, packrt.Function{Name: n, Event: true})
	}
	for _, n := range slices.Sorted(maps.Keys(same)) {
		k := same[n]
		fns = append(fns, packrt.Function{Name: n, Value: true, Event: true,
			Types: &packrt.Types{Parameters: []packrt.Kind{k}, Returns: k}})
	}
	fns = append(fns,
		packrt.Function{Name: "Dot", Value: true, Event: true, Types: &packrt.Types{Returns: packrt.KindImage}},
		packrt.Function{Name: "Liar", Event: true, Types: &packrt.Types{Returns: packrt.KindInt}})
	packrt.Register(packrt.Impl{Functions: fns, Check: check, Call: call})
}

func main() {}
