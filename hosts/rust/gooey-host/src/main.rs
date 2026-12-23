//! gooey-host APP.wasm [DIR]: runs a Gooey terminal app built for WASI
//! preview 1 in this terminal, with DIR (default: the current directory)
//! as its `/`.

use std::path::PathBuf;
use std::process::ExitCode;

use gooey_host::terminal::{self, RawTerminal};
use gooey_host::{Options, run};
use wasmtime::error::Context;
use wasmtime::{Result, bail};

fn main() -> ExitCode {
    match real_main() {
        Ok(code) => ExitCode::from(gooey_host::exit_code(code)),
        Err(e) => {
            // The chain names paths and carries the module's traps, so
            // its controls are escaped; a backtrace keeps its lines.
            eprintln!(
                "gooey-host: {}",
                gooey_host::escape::lines(format!("{e:#}"))
            );
            ExitCode::FAILURE
        }
    }
}

fn real_main() -> Result<i32> {
    let mut args = std::env::args().skip(1);
    let Some(path) = args.next() else {
        bail!("usage: gooey-host APP.wasm [DIR]");
    };
    let dir = match args.next() {
        Some(d) => PathBuf::from(d),
        None => std::env::current_dir()?,
    };
    let wasm = std::fs::read(&path)
        .with_context(|| format!("reading {}", gooey_host::escape::controls(&path)))?;

    let (cols, rows) = terminal::size()?;
    let mut env = vec![
        ("COLUMNS".to_string(), cols.to_string()),
        ("LINES".to_string(), rows.to_string()),
    ];
    if let Ok(t) = std::env::var("TERM") {
        env.push(("TERM".to_string(), t));
    }
    env.extend(terminal::color_env(|k| std::env::var(k).ok()));

    // Off unix the module reads wasmtime's inherited stdin.
    #[cfg(unix)]
    let stdin = Some(gooey_host::tty::start().1);
    #[cfg(not(unix))]
    let stdin = None;
    let opts = Options {
        args: vec![path],
        env,
        dir: Some(dir),
        stdin,
    };
    #[cfg(unix)]
    terminal::restore_on_signal()?;
    let _raw = RawTerminal::enter()?;
    run(&wasm, opts)
}
