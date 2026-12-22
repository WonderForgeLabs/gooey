//! `gooey FILE.gooey` runs a markup-only Gooey document in this terminal
//! through the embedded player component (`hosts/player`).

mod args;

use std::io::{IsTerminal, Write};
use std::path::Path;
use std::process::ExitCode;

use args::{Cmd, Engine, USAGE, Usage};
use gooey_host::terminal::{self, RawTerminal};
use gooey_host::{MemoryOutputPipe, PlayerOptions, run_player};

/// The player component, built by `hosts/player/build.sh`.
static PLAYER: &[u8] = include_bytes!(env!("GOOEY_PLAYER_WASM"));

/// The Web engine's page, built by `hosts/web/build.sh`.
#[cfg(feature = "gui")]
static PAGE: &str = include_str!(env!("GOOEY_WEB_PAGE"));

const USAGE_EXIT: u8 = 2;

fn main() -> ExitCode {
    let argv: Vec<String> = std::env::args().skip(1).collect();
    // An unknown executable path reads as outside an app bundle; the path
    // matters only to a bare launch on macOS.
    let exe = std::env::current_exe().unwrap_or_default();
    match args::command(&argv, &exe, cfg!(target_os = "macos")).and_then(go) {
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
            engine: Engine::Web,
            ..
        } => web(&file),
        Cmd::Picker { file } => picker(file.as_deref()),
        Cmd::Register => Err(not_built("gooey register")),
        Cmd::Unregister => Err(not_built("gooey unregister")),
        Cmd::ForgetEngine => Err(not_built("gooey settings --forget")),
        Cmd::Run {
            file,
            allow_process,
            engine: Engine::Console,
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
                view: None,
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

fn not_built(what: &str) -> Usage {
    Usage(format!("{what} is not built yet"))
}

/// `--engine web`: the document in a window.
#[cfg(feature = "gui")]
fn web(file: &Path) -> Result<u8, Usage> {
    gui(gooey_web::Gui {
        page: PAGE,
        file: Some(file.to_path_buf()),
        picker: None,
        preset: None,
    })
}

/// `--picker`: the engine picker, then the engine picked.
#[cfg(feature = "gui")]
fn picker(file: Option<&Path>) -> Result<u8, Usage> {
    use gooey_web::Engine;
    gui(gooey_web::Gui {
        page: PAGE,
        file: file.map(Path::to_path_buf),
        picker: Some(vec![Engine::Console, Engine::Web]),
        preset: None,
    })
}

/// Runs the event loop: the picker, the window, or both.
#[cfg(feature = "gui")]
fn gui(gui: gooey_web::Gui) -> Result<u8, Usage> {
    gui_exit(gooey_web::run(
        gui,
        |_file, _pick| Ok(true),
        |_file, _view| Ok(0),
    ))
}

/// The exit for what `gooey_web::run` returned: a `gooey_web::Usage` is
/// exit 2 (through [`Usage`]); any other error is printed and is 1.
#[cfg(feature = "gui")]
fn gui_exit(result: wasmtime::Result<i32>) -> Result<u8, Usage> {
    match result {
        Err(e) => match e.downcast_ref::<gooey_web::Usage>() {
            Some(usage) => Err(Usage(usage.to_string())),
            None => Ok(report(Err::<i32, _>(e))),
        },
        ok => Ok(report(ok)),
    }
}

#[cfg(not(feature = "gui"))]
fn web(_file: &Path) -> Result<u8, Usage> {
    Err(not_built("--engine web"))
}

#[cfg(not(feature = "gui"))]
fn picker(_file: Option<&Path>) -> Result<u8, Usage> {
    Err(not_built("gooey --picker"))
}

fn check_options(dir: std::path::PathBuf, guest: String) -> PlayerOptions {
    PlayerOptions {
        args: vec!["gooey".into(), "--check".into(), guest],
        env: Vec::new(),
        dir,
        processes: None,
        view: None,
        stdin: None,
        stdout: None,
        stderr: None,
    }
}

fn play(opts: PlayerOptions) -> u8 {
    report(run_player(PLAYER, opts))
}

/// The player's exit code; an error is printed and is 1. A code outside
/// 0..=255 is 1, not a wrap to 0.
fn report<E: std::fmt::Display>(result: Result<i32, E>) -> u8 {
    match result {
        Ok(code) => u8::try_from(code).unwrap_or(1),
        Err(e) => {
            eprintln!("gooey: {e:#}");
            1
        }
    }
}

#[cfg(all(test, feature = "gui"))]
mod tests {
    use super::*;

    #[test]
    fn only_a_gooey_web_usage_is_exit_2() {
        let usage = gooey_web::Usage("no display".into());
        assert_eq!(gui_exit(Err(usage.into())), Err(Usage("no display".into())));
        let other = wasmtime::Error::msg("the webview failed");
        assert_eq!(gui_exit(Err(other)), Ok(1));
        assert_eq!(gui_exit(Ok(0)), Ok(0));
        assert_eq!(gui_exit(Ok(3)), Ok(3));
        assert_eq!(gui_exit(Ok(-1)), Ok(1));
    }
}
