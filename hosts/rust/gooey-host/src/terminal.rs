//! The terminal work WASI cannot do: raw mode, its size, the reset on the
//! way out, and the handoff to a child process.

use std::io::Write;

use crossterm::terminal;
use wasmtime::Result;
use wasmtime::error::Context;

use crate::process::Handoff;
use crate::tty;

/// Turns off what a Gooey app may have turned on: mouse tracking,
/// bracketed paste, the alternate screen, a hidden cursor, attributes.
/// An app that dies never runs its own cleanup, and a terminal left in
/// mouse mode prints every pointer move into the shell.
const RESET: &[u8] = b"\x1b[?1000l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1049l\x1b[?25h\x1b[0m";

/// Raw mode for as long as it lives; the reset and cooked mode when it
/// drops, on every way out of its scope, a panic included.
pub struct RawTerminal;

impl RawTerminal {
    pub fn enter() -> Result<Self> {
        terminal::enable_raw_mode().context("raw mode")?;
        #[cfg(windows)]
        windows_vt::enable();
        Ok(RawTerminal)
    }
}

impl Drop for RawTerminal {
    fn drop(&mut self) {
        let mut out = std::io::stdout();
        let _ = out.write_all(RESET);
        let _ = out.flush();
        let _ = terminal::disable_raw_mode();
    }
}

/// The terminal's (columns, rows). WASI has no way to ask it, so a guest
/// reads `COLUMNS` and `LINES` (`term/term_wasip1.go`).
pub fn size() -> Result<(u16, u16)> {
    terminal::size().context("terminal size")
}

/// Gives the terminal to a child: stop reading it and leave raw mode; then
/// take it back.
pub struct TerminalHandoff {
    pub input: tty::Input,
}

impl Handoff for TerminalHandoff {
    fn before(&self) {
        self.input.pause();
        let _ = terminal::disable_raw_mode();
    }

    fn after(&self) {
        let _ = terminal::enable_raw_mode();
        self.input.resume();
    }
}

#[cfg(windows)]
mod windows_vt {
    //! Windows consoles send escape sequences for keys and the mouse only
    //! with virtual-terminal input on, and draw them only with
    //! virtual-terminal processing on; Gooey speaks those sequences.

    const STD_INPUT_HANDLE: u32 = -10i32 as u32;
    const STD_OUTPUT_HANDLE: u32 = -11i32 as u32;
    const ENABLE_VIRTUAL_TERMINAL_INPUT: u32 = 0x0200;
    const ENABLE_VIRTUAL_TERMINAL_PROCESSING: u32 = 0x0004;

    unsafe extern "system" {
        fn GetStdHandle(n: u32) -> *mut core::ffi::c_void;
        fn GetConsoleMode(h: *mut core::ffi::c_void, mode: *mut u32) -> i32;
        fn SetConsoleMode(h: *mut core::ffi::c_void, mode: u32) -> i32;
    }

    pub fn enable() {
        for (std, flag) in [
            (STD_INPUT_HANDLE, ENABLE_VIRTUAL_TERMINAL_INPUT),
            (STD_OUTPUT_HANDLE, ENABLE_VIRTUAL_TERMINAL_PROCESSING),
        ] {
            // SAFETY: plain console calls on this process's standard handles.
            unsafe {
                let h = GetStdHandle(std);
                let mut mode = 0u32;
                if GetConsoleMode(h, &mut mode) != 0 {
                    SetConsoleMode(h, mode | flag);
                }
            }
        }
    }
}
