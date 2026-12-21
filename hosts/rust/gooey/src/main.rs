//! `gooey FILE.gooey` runs a markup-only Gooey document in this terminal
//! through the embedded player component (`hosts/player`).

mod args;

use std::io::IsTerminal;
use std::process::ExitCode;

use args::{Cmd, USAGE, Usage};
use gooey_host::terminal::{self, RawTerminal};
use gooey_host::{PlayerOptions, run_player};

/// The player component, built by `hosts/player/build.sh`.
static PLAYER: &[u8] = include_bytes!(env!("GOOEY_PLAYER_WASM"));

const USAGE_EXIT: u8 = 2;

fn main() -> ExitCode {
    let argv: Vec<String> = std::env::args().skip(1).collect();
    match args::parse(&argv).and_then(go) {
        Ok(code) => ExitCode::from(code),
        Err(usage) => {
            eprintln!("gooey: {usage}");
            ExitCode::from(USAGE_EXIT)
        }
    }
}

/// Runs the command and returns the exit code; a `Usage` is exit 2.
fn go(cmd: Cmd) -> Result<u8, Usage> {
    match cmd {
        Cmd::Version => {
            println!("gooey {}", env!("CARGO_PKG_VERSION"));
            Ok(0)
        }
        Cmd::Check { file } => {
            let (dir, guest) = args::document(&file)?;
            Ok(play(check_options(dir, guest)))
        }
        Cmd::Run {
            file,
            allow_process,
        } => {
            let (dir, guest) = args::document(&file)?;
            if !(std::io::stdin().is_terminal() && std::io::stdout().is_terminal()) {
                return Err(Usage(format!(
                    "{0} needs a terminal on stdin and stdout; use `gooey --check {0}` to load it without one\n{USAGE}",
                    file.display(),
                )));
            }
            // Everything that can refuse comes before the terminal changes.
            let grant = if allow_process {
                Some(terminal::process_grant().map_err(|e| Usage(e.to_string()))?)
            } else {
                None
            };
            let (cols, rows) = terminal::size().map_err(|e| Usage(format!("{e:#}")))?;
            // A document that does not load is reported here, on the
            // terminal as the shell left it: in raw mode a newline does
            // not return the cursor.
            let loaded = play(check_options(dir.clone(), guest.clone()));
            if loaded != 0 {
                return Ok(loaded);
            }
            let (processes, stdin) = match grant {
                Some(g) => (Some(g.processes), Some(g.stdin)),
                None => (None, None),
            };
            let opts = PlayerOptions {
                args: vec!["gooey".into(), guest],
                env: vec![
                    ("COLUMNS".into(), cols.to_string()),
                    ("LINES".into(), rows.to_string()),
                    (
                        "TERM".into(),
                        std::env::var("TERM").unwrap_or_else(|_| "xterm-256color".into()),
                    ),
                ],
                dir,
                processes,
                stdin,
                stdout: None,
            };
            let raw = RawTerminal::enter().map_err(|e| Usage(format!("{e:#}")))?;
            let code = play(opts);
            drop(raw);
            Ok(code)
        }
    }
}

fn check_options(dir: std::path::PathBuf, guest: String) -> PlayerOptions {
    PlayerOptions {
        args: vec!["gooey".into(), "--check".into(), guest],
        env: Vec::new(),
        dir,
        processes: None,
        stdin: None,
        stdout: None,
    }
}

fn play(opts: PlayerOptions) -> u8 {
    match run_player(PLAYER, opts) {
        Ok(code) => code.clamp(0, 255) as u8,
        Err(e) => {
            eprintln!("gooey: {e:#}");
            1
        }
    }
}
