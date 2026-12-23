//! `gooey FILE.gooey` runs a markup-only Gooey document in this terminal
//! through the embedded player component (`hosts/player`).

mod args;

use std::io::{IsTerminal, Write};
use std::process::ExitCode;

use args::{Cmd, USAGE, Usage};
use gooey_host::packs::PackTrace;
use gooey_host::terminal::{self, RawTerminal};
use gooey_host::{MemoryOutputPipe, PackPolicy, PlayerOptions, run_player};

/// The player component, built by `hosts/player/build.sh`.
static PLAYER: &[u8] = include_bytes!(env!("GOOEY_PLAYER_WASM"));

const USAGE_EXIT: u8 = 2;

/// Names a file that gets one line per call the document makes into a
/// WASM pack ([`gooey_host::packs::PackEvent`]). The lines hold what is
/// typed into the page, so it is off unless set.
const TRACE_PACKS: &str = "GOOEY_TRACE_PACKS";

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
            Ok(play(check_options(dir, guest, pack_policy()?)))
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
            let packs = pack_policy()?;
            let (cols, rows) = terminal::size().map_err(|e| Usage(format!("{e:#}")))?;
            let err = MemoryOutputPipe::new(1 << 20);
            let (processes, stdin) = match grant {
                Some(g) => (Some(g.processes), Some(g.stdin)),
                None => (None, None),
            };
            let mut env = vec![
                ("COLUMNS".into(), cols.to_string()),
                ("LINES".into(), rows.to_string()),
                (
                    "TERM".into(),
                    std::env::var("TERM").unwrap_or_else(|_| "xterm-256color".into()),
                ),
            ];
            env.extend(terminal::color_env(|k| std::env::var(k).ok()));
            let opts = PlayerOptions {
                args: vec!["gooey".into(), guest],
                env,
                dir,
                processes,
                packs,
                stdin,
                stdout: None,
                stderr: Some(Box::new(err.clone())),
            };
            #[cfg(unix)]
            if let Err(e) = terminal::restore_on_signal() {
                eprintln!("gooey: {e:#}");
                return Ok(1);
            }
            let raw = match RawTerminal::enter() {
                Ok(raw) => raw,
                Err(e) => {
                    eprintln!("gooey: {e:#}");
                    return Ok(1);
                }
            };
            let result = run_player(PLAYER, opts);
            // The player's errors go out only now: raw mode includes the
            // alternate screen, which would hide them, and a newline does
            // not return the cursor there.
            drop(raw);
            let _ = std::io::stderr().write_all(&err.contents());
            Ok(report(result))
        }
    }
}

/// The default policy, traced to the file [`TRACE_PACKS`] names, which is
/// created or emptied.
fn pack_policy() -> Result<PackPolicy, Usage> {
    let mut policy = PackPolicy::default();
    if let Some(path) = std::env::var_os(TRACE_PACKS) {
        let file = std::fs::File::create(&path)
            .map_err(|e| Usage(format!("{TRACE_PACKS}: {}: {e}", path.display())))?;
        policy.trace = Some(PackTrace::new(move |event| {
            // A full disk loses lines, not the page.
            let _ = writeln!(&file, "{event}");
        }));
    }
    Ok(policy)
}

fn check_options(dir: std::path::PathBuf, guest: String, packs: PackPolicy) -> PlayerOptions {
    PlayerOptions {
        args: vec!["gooey".into(), "--check".into(), guest],
        env: Vec::new(),
        dir,
        processes: None,
        packs,
        stdin: None,
        stdout: None,
        stderr: None,
    }
}

fn play(opts: PlayerOptions) -> u8 {
    report(run_player(PLAYER, opts))
}

/// The player's exit code ([`gooey_host::exit_code`]); an error is
/// printed and is 1.
fn report<E: std::fmt::Display>(result: Result<i32, E>) -> u8 {
    match result {
        Ok(code) => gooey_host::exit_code(code),
        Err(e) => {
            eprintln!("gooey: {e:#}");
            1
        }
    }
}
