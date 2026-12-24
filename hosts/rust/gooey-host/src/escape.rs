//! Text from a document, a guest, a file name, an argument, an
//! environment value or a server, made safe to write to a UTF-8
//! terminal outside the renderer: every C0 control, DEL and byte that is
//! not UTF-8 becomes `\xNN`, and every C1 control `\u00NN`, the rules of
//! the Go player's `escape.Controls` (`hosts/player/internal/escape`).
//! Both read the shared vectors in `hosts/testdata/escape-vectors.txt`.
//!
//! The escape protects a terminal that reads UTF-8. On one that does not,
//! valid UTF-8 can still carry a C1 byte (`Û` is C3 9B, and 9B is CSI
//! there), and that passes through unchanged. A backslash is not
//! escaped, so a name that holds the text `\x1b` prints the same as one
//! that holds ESC. Escaping twice changes nothing more: the output is
//! printable text (and, from [`lines`] and [`Lines`], line feeds).

use std::fmt::Write;
use std::path::Path;

/// `text` with every control escaped, a line feed included: for one value
/// (a file name, an argument, an environment value) put inside a
/// message.
pub fn controls(text: impl AsRef<[u8]>) -> String {
    let mut out = String::new();
    escape(text.as_ref(), false, &mut out);
    out
}

/// [`controls`] of a path's bytes, so a byte that is not UTF-8 shows as
/// `\xNN` rather than U+FFFD.
pub fn path(p: &Path) -> String {
    controls(p.as_os_str().as_encoded_bytes())
}

/// `text` with every control escaped but the line feed, which stays the
/// line break: for line-oriented text that is not the host's (an error
/// chain, a guest's stderr). A carriage return is escaped, so a line
/// cannot overwrite the one before it.
pub fn lines(text: impl AsRef<[u8]>) -> String {
    let mut out = String::new();
    escape(text.as_ref(), true, &mut out);
    out
}

/// [`lines`] over a stream that arrives in pieces: a UTF-8 sequence split
/// between two pieces is held back until the rest of it arrives, so it
/// is not escaped as invalid bytes.
#[derive(Default)]
pub struct Lines {
    held: Vec<u8>,
}

impl Lines {
    /// The escaped text of everything given so far that is not held back.
    pub fn push(&mut self, bytes: &[u8]) -> String {
        let mut all = std::mem::take(&mut self.held);
        all.extend_from_slice(bytes);
        let keep = incomplete_tail(&all);
        let mut out = String::new();
        escape(&all[..all.len() - keep], true, &mut out);
        self.held = all[all.len() - keep..].to_vec();
        out
    }

    /// What is still held back, escaped as the invalid bytes it is now
    /// that no more is coming.
    pub fn finish(&mut self) -> String {
        lines(std::mem::take(&mut self.held))
    }
}

/// How many bytes at the end of `bytes` are the start of a UTF-8
/// sequence that the end cuts off: at most three.
fn incomplete_tail(bytes: &[u8]) -> usize {
    (bytes.len().saturating_sub(3)..bytes.len())
        .find(|&i| {
            // A valid start that ends too soon, not an invalid byte.
            matches!(std::str::from_utf8(&bytes[i..]),
                Err(e) if e.valid_up_to() == 0 && e.error_len().is_none())
        })
        .map_or(0, |i| bytes.len() - i)
}

fn escape(bytes: &[u8], keep_lf: bool, out: &mut String) {
    for chunk in bytes.utf8_chunks() {
        for c in chunk.valid().chars() {
            match c {
                '\n' if keep_lf => out.push(c),
                '\0'..='\x1f' | '\x7f' => {
                    let _ = write!(out, "\\x{:02x}", c as u32);
                }
                '\u{80}'..='\u{9f}' => {
                    let _ = write!(out, "\\u{:04x}", c as u32);
                }
                _ => out.push(c),
            }
        }
        for b in chunk.invalid() {
            let _ = write!(out, "\\x{b:02x}");
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The Go player's test string, and its expected output.
    const HOSTILE: &str = "a\x1bb\x07c\u{9b}d\x7fe";
    const ESCAPED: &str = r"a\x1bb\x07c\u009bd\x7fe";

    #[test]
    fn controls_writes_each_control_as_an_escape() {
        assert_eq!(controls(HOSTILE), ESCAPED);
        assert_eq!(controls("héllo 日本 \u{fffd}"), "héllo 日本 \u{fffd}");
        assert_eq!(controls(b"a\x9bb"), r"a\x9bb");
        assert_eq!(controls(b"a\xffb"), r"a\xffb");
        assert_eq!(controls("a\nb\rc\td"), r"a\x0ab\x0dc\x09d");
        assert_eq!(controls(controls(HOSTILE)), ESCAPED, "escaping twice");
    }

    #[test]
    fn a_path_shows_a_byte_that_is_not_utf8() {
        assert_eq!(path(Path::new("a\x1b[2J.gooey")), r"a\x1b[2J.gooey");
        #[cfg(unix)]
        {
            use std::os::unix::ffi::OsStrExt;
            let p = Path::new(std::ffi::OsStr::from_bytes(b"doc\xff.gooey"));
            assert_eq!(path(p), r"doc\xff.gooey");
        }
    }

    #[test]
    fn lines_keeps_the_line_feed_and_escapes_the_carriage_return() {
        assert_eq!(
            lines(b"load \x1b[31mfailed\r\x07\xc2\x9b\xff\nnext\n"),
            "load \\x1b[31mfailed\\x0d\\x07\\u009b\\xff\nnext\n"
        );
        assert_eq!(lines(lines("a\x1b\nb")), "a\\x1b\nb", "escaping twice");
    }

    #[test]
    fn a_stream_holds_back_a_sequence_split_between_pieces() {
        let mut s = Lines::default();
        // 日 is e6 97 a5; U+009B is c2 9b.
        assert_eq!(s.push(b"x\xe6"), "x");
        assert_eq!(s.push(b"\x97"), "");
        assert_eq!(s.push(b"\xa5\xc2"), "日");
        assert_eq!(s.push(b"\x9b\x1b\n"), "\\u009b\\x1b\n");
        // An invalid byte is escaped at once, not held.
        assert_eq!(s.push(b"\xff"), "\\xff");
        // A start the stream ends inside is escaped at the finish.
        assert_eq!(s.push(b"ok\xf0\x9f"), "ok");
        assert_eq!(s.finish(), "\\xf0\\x9f");
        assert_eq!(s.finish(), "");
    }

    /// The vectors the Go player's test reads too, each `hex(input)
    /// hex(output)`, `-` for no bytes.
    fn vectors() -> Vec<(Vec<u8>, String)> {
        let text = include_str!(concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../../testdata/escape-vectors.txt"
        ));
        let hex = |h: &str| -> Vec<u8> {
            if h == "-" {
                return Vec::new();
            }
            (0..h.len())
                .step_by(2)
                .map(|i| u8::from_str_radix(&h[i..i + 2], 16).expect("hex"))
                .collect()
        };
        let all: Vec<(Vec<u8>, String)> = text
            .lines()
            .filter(|l| !l.is_empty() && !l.starts_with('#'))
            .map(|l| {
                let (input, output) = l.split_once(' ').expect("two fields");
                let output = String::from_utf8(hex(output)).expect("UTF-8 output");
                (hex(input), output)
            })
            .collect();
        assert!(!all.is_empty(), "no vectors read");
        all
    }

    #[test]
    fn the_shared_vectors_escape_as_the_go_player_does() {
        for (input, want) in vectors() {
            assert_eq!(controls(&input), want, "{input:02x?}");
            assert_eq!(controls(&want), want, "escaping twice: {input:02x?}");
            // lines differs only in keeping the line feed.
            assert_eq!(lines(&input).replace('\n', r"\x0a"), want, "{input:02x?}");
        }
    }

    /// A stream cut at any point escapes as the whole text does.
    #[test]
    fn the_shared_vectors_stream_alike_at_every_split() {
        for (input, _) in vectors() {
            let whole = lines(&input);
            for at in 0..=input.len() {
                let mut s = Lines::default();
                let mut got = s.push(&input[..at]);
                got += &s.push(&input[at..]);
                got += &s.finish();
                assert_eq!(got, whole, "{input:02x?} split at {at}");
            }
        }
    }
}
