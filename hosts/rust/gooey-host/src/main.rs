//! gooey-host [--allow-process] APP.wasm [DIR]: runs a Gooey terminal app
//! built for WASI in this terminal, with DIR (default: the current
//! directory) as its `/`. --allow-process lets it run programs on this
//! machine (gooey_host.process_run), each given the terminal until it
//! exits.

use std::path::PathBuf;
use std::process::ExitCode;

use gooey_host::terminal::{self, RawTerminal};
use gooey_host::{Options, run};
use wasmtime::error::Context;
use wasmtime::{Result, bail};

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

    let (cols, rows) = terminal::size()?;
    let mut env = vec![
        ("COLUMNS".to_string(), cols.to_string()),
        ("LINES".to_string(), rows.to_string()),
    ];
    if let Ok(t) = std::env::var("TERM") {
        env.push(("TERM".to_string(), t));
    }

    let (stdin, processes) = if allow_process {
        let grant = terminal::process_grant()?;
        (Some(grant.stdin), Some(grant.processes))
    } else {
        // Off unix the module reads wasmtime's inherited stdin.
        #[cfg(unix)]
        let stdin = Some(gooey_host::tty::start().1);
        #[cfg(not(unix))]
        let stdin = None;
        (stdin, None)
    };
    let opts = Options {
        args: vec![path],
        env,
        dir: Some(dir),
        stdin,
        processes,
    };
    #[cfg(unix)]
    terminal::restore_on_signal()?;
    let _raw = RawTerminal::enter()?;
    run(&wasm, opts)
}
