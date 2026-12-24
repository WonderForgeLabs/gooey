// Package execcore is the exec namespace less the running of a program:
// how a call names a command and its options, and what the program's
// output delivers. The native provider (handlers/exec) and the WASM pack
// (hosts/packs/exec) share it. Which commands there are is not decided
// here.
package execcore

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/itchyny/gojq"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// NameRun invokes one allowed command:
// {{sys:Run `name` [options] [args…] | into .Target}}.
const NameRun = "Run"

// Names lists every function, in AllNames' order.
func Names() []string { return []string{NameRun} }

// UnknownFunction is the error for a function that is not in Names.
func UnknownFunction(fn string) error {
	return fmt.Errorf("unknown function %q; exec provides: %s", fn, strings.Join(Names(), ", "))
}

// Capture selects what one invocation delivers into its target. It is
// OS-agnostic by construction: streams and exit codes are the portable
// vocabulary of processes, and nothing here names a signal or a shell.
type Capture int

const (
	// Stdout delivers standard output (the default). A non-zero exit is
	// an "ERROR: …" delivery instead.
	Stdout Capture = iota
	// Stderr delivers standard error; stdout is discarded. A non-zero
	// exit is an "ERROR: …" delivery instead.
	Stderr
	// Combined delivers both streams interleaved through one pipe, in
	// write order: the 2>&1 shape without a shell. A non-zero exit is an
	// "ERROR: …" delivery instead.
	Combined
	// Both delivers a JSON object keeping the streams tagged and
	// separate: {"exit":N,"stdout":"…","stderr":"…"}. The exit code is
	// data here, never an ERROR string: the object always arrives. This
	// is the structured form jq extraction composes with.
	Both
	// ExitCode delivers the exit code in decimal ("0", "1", …). Like
	// Both, a non-zero exit is data, not an error.
	ExitCode
)

// captureNames is the markup spelling of the enum, as it appears in a
// `capture=…` option literal.
var captureNames = map[string]Capture{
	"stdout":    Stdout,
	"stderr":    Stderr,
	"combined":  Combined,
	"both":      Both,
	"exit-code": ExitCode,
}

// ParseCapture reads a capture mode's markup spelling.
func ParseCapture(s string) (Capture, error) {
	if c, ok := captureNames[s]; ok {
		return c, nil
	}
	return 0, fmt.Errorf("unknown capture mode %q; capture= takes stdout, stderr, combined, both, or exit-code", s)
}

// CompileJq compiles a jq expression.
func CompileJq(expr string) (*gojq.Code, error) {
	q, err := gojq.Parse(expr)
	if err != nil {
		return nil, fmt.Errorf("jq %q: %w", expr, err)
	}
	code, err := gojq.Compile(q)
	if err != nil {
		return nil, fmt.Errorf("jq %q: %w", expr, err)
	}
	return code, nil
}

// Call is what one call site asks for.
type Call struct {
	// Name is the command's.
	Name    string
	Capture Capture
	Jq      *gojq.Code // nil for none
	// Args is where the program's arguments start among the call's.
	Args int
}

// Command is the command a call site names: a backtick literal, because
// which commands there are is checked when the page loads.
func Command(args []pure.Arg) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("Run takes a command name first: {{sys:Run `name` …}}")
	}
	if !args[0].Literal {
		return "", fmt.Errorf("the command name must be a `literal`, not .%s — the allowlist is checked at load time, so it cannot be a runtime value", args[0].Path)
	}
	return args[0].Text, nil
}

// NotRegistered is the error for a command that is not among names.
func NotRegistered(name string, names []string) error {
	names = slices.Clone(names)
	slices.Sort(names)
	return fmt.Errorf("command %q is not registered; registered commands: %v", name, names)
}

// TakesNone is the error for arguments to a command that takes none.
func TakesNone(name string, n int, why string) error {
	return fmt.Errorf("command %q takes no arguments from markup%s, got %d", name, why, n)
}

// Parse reads a call site's options. capture and jq are what the command
// has without one.
//
// Option literals sit between the name and the arguments:
// `capture=stderr`, `jq=.items[].name`, each at most once. A `--` literal
// ends option parsing, so a command whose FIRST argument genuinely starts
// with "capture=" or "jq=" can still receive it. Options are literals by
// definition (a bound .Path is always an argument), which keeps every
// option a load-time fact.
func Parse(args []pure.Arg, capture Capture, jq *gojq.Code) (Call, error) {
	name, err := Command(args)
	if err != nil {
		return Call{}, err
	}
	c := Call{Name: name, Capture: capture, Jq: jq, Args: 1}
	var haveCapture, haveJq bool
	for ; c.Args < len(args); c.Args++ {
		a := args[c.Args]
		if !a.Literal {
			break
		}
		if a.Text == "--" {
			c.Args++
			break
		}
		if s, ok := strings.CutPrefix(a.Text, "capture="); ok {
			if haveCapture {
				return Call{}, fmt.Errorf("command %q: more than one capture= option", name)
			}
			if c.Capture, err = ParseCapture(s); err != nil {
				return Call{}, fmt.Errorf("command %q: %w", name, err)
			}
			haveCapture = true
			continue
		}
		if s, ok := strings.CutPrefix(a.Text, "jq="); ok {
			if haveJq {
				return Call{}, fmt.Errorf("command %q: more than one jq= option", name)
			}
			if c.Jq, err = CompileJq(s); err != nil {
				return Call{}, fmt.Errorf("command %q: %w", name, err)
			}
			haveJq = true
			continue
		}
		break
	}
	return c, nil
}

// Output is what a program that ended left. For Combined, Stdout holds
// both streams.
type Output struct {
	Stdout, Stderr string
	// Exit is the exit code, when Ended is "".
	Exit int
	// Ended says how the program ended when it was not by exiting, such
	// as "signal: killed".
	Ended string
}

// both is Both's tagged delivery. A struct, so the key order is
// deterministic.
type both struct {
	Exit   int    `json:"exit"`
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
}

// Deliver is the text the call's target gets for o.
func (c Call) Deliver(o Output) string {
	switch c.Capture {
	case ExitCode:
		return c.extract(strconv.Itoa(o.Exit))
	case Both:
		b, err := json.Marshal(both{Exit: o.Exit, Stdout: o.Stdout, Stderr: o.Stderr})
		if err != nil {
			return fmt.Sprintf("ERROR: %s: %s", c.Name, err)
		}
		return c.extract(string(b))
	}
	// Stream captures treat failure as failure: an "ERROR: …" delivery
	// carrying the exit and a stderr excerpt. A page that wants exit
	// codes or failing output as data uses capture=exit-code or
	// capture=both.
	if o.Ended != "" {
		return fmt.Sprintf("ERROR: %s: %s", c.Name, o.Ended)
	}
	if o.Exit != 0 {
		msg := fmt.Sprintf("ERROR: %s: exit status %d", c.Name, o.Exit)
		if c.Capture == Stdout {
			if line := firstLine(o.Stderr); line != "" {
				msg += ": " + line
			}
		}
		return msg
	}
	if c.Capture == Stderr {
		return c.extract(o.Stderr)
	}
	return c.extract(o.Stdout)
}

// extract applies the call's jq expression, if any.
func (c Call) extract(payload string) string {
	if c.Jq == nil {
		return payload
	}
	var v any
	if err := json.Unmarshal([]byte(payload), &v); err != nil {
		return fmt.Sprintf("ERROR: %s: jq input is not JSON: %s", c.Name, err)
	}
	iter := c.Jq.Run(v)
	var parts []string
	for {
		r, ok := iter.Next()
		if !ok {
			break
		}
		if err, isErr := r.(error); isErr {
			return fmt.Sprintf("ERROR: %s: jq: %s", c.Name, err)
		}
		if s, isStr := r.(string); isStr {
			// A string result is delivered raw: the jq -r shape, which is
			// what a Text binding wants.
			parts = append(parts, s)
		} else {
			b, err := json.Marshal(r)
			if err != nil {
				return fmt.Sprintf("ERROR: %s: jq: %s", c.Name, err)
			}
			parts = append(parts, string(b))
		}
	}
	// Multiple results join with newlines, matching the jq CLI.
	return strings.Join(parts, "\n")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
