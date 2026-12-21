//! gooey-host [--allow-process] APP.wasm [DIR]: runs a Gooey terminal app
//! built for WASI in this terminal, with DIR (default: the current
//! directory) as its `/`. --allow-process lets it run programs on this
//! machine (gooey_host.process_run), each given the terminal until it
//! exits.

use std::io::Write;
use std::path::PathBuf;
use std::process::ExitCode;

use crossterm::terminal;
use std::sync::Arc;

use gooey_host::{Handoff, Options, run, tty};
use wasmtime::error::Context;
use wasmtime::{Result, bail};

/// Turns off what a Gooey app may have turned on: mouse tracking,
/// bracketed paste, the alternate screen, a hidden cursor, attributes.
/// An app that dies never runs its own cleanup, and a terminal left in
/// mouse mode prints every pointer move into the shell.
const RESET: &[u8] = b"\x1b[?1000l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1049l\x1b[?25h\x1b[0m";

/// Raw mode for as long as it lives; the reset when it drops, on every
/// way out of `main`, a panic included.
struct RawTerminal;

impl RawTerminal {
    fn enter() -> Result<Self> {
        terminal::enable_raw_mode().context("raw mode")?;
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

/// Gives the terminal to a child: stop reading it and leave raw mode; then
/// take it back.
struct TerminalHandoff {
    input: tty::Input,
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

fn main() -> ExitCode {
    match real_main() {
        Ok(code) => ExitCode::from(code as u8),
        Err(e) => {
            eprintln!("gooey-host: {e:#}");
            ExitCode::FAILURE
        }
    }
}

fn real_main() -> Result<i32> {
    let mut args = std::env::args().skip(1).peekable();
    let allow_process = args.next_if(|a| a == "--allow-process").is_some();
    let Some(path) = args.next() else {
        bail!("usage: gooey-host [--allow-process] APP.wasm [DIR]");
    };
    let dir = match args.next() {
        Some(d) => PathBuf::from(d),
        None => std::env::current_dir()?,
    };
    let wasm = std::fs::read(&path).with_context(|| format!("reading {path}"))?;

    // WASI has no way to ask the terminal its size, so the module reads
    // COLUMNS and LINES (term/term_wasip1.go).
    let (cols, rows) = terminal::size().context("terminal size")?;
    let mut env = vec![
        ("COLUMNS".to_string(), cols.to_string()),
        ("LINES".to_string(), rows.to_string()),
    ];
    if let Ok(t) = std::env::var("TERM") {
        env.push(("TERM".to_string(), t));
    }

    let (input, stdin) = tty::start();
    let processes: Option<Arc<dyn Handoff>> = if allow_process {
        Some(Arc::new(TerminalHandoff { input }))
    } else {
        None
    };
    let opts = Options {
        args: vec![path],
        env,
        dir: Some(dir),
        stdin: Some(stdin),
        processes,
    };
    let _raw = RawTerminal::enter()?;
    run(&wasm, opts)
}
