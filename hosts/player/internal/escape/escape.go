// Package escape makes text from a document, a pack or the host safe to
// write to a UTF-8 terminal outside the renderer (the player's stderr).
package escape

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Controls writes each C0 control, DEL and byte that is not UTF-8 in s
// as \xNN and each C1 control as \u00NN. An invalid byte is escaped
// because a lone 0x9B is CSI on a terminal that reads it as one byte.
// The escape protects a terminal that reads UTF-8: on one that does
// not, valid UTF-8 can still carry a C1 byte (Û is C3 9B), and that
// passes through unchanged. A backslash is not escaped, so a name that
// holds the text \x1b prints the same as one that holds ESC. Escaping
// twice changes nothing more. These are the rules of the Rust host's
// gooey_host::escape (hosts/rust/gooey-host/src/escape.rs); both read
// the shared vectors in hosts/testdata/escape-vectors.txt.
func Controls(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, isControl) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r >= 0x80 && r <= 0x9f:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) }
