//! `gooey FILE.gooey` runs a markup-only Gooey document in this terminal
//! through the embedded player component (`hosts/player`);
//! `--engine web` runs it in a desktop window, `--picker` asks which, and
//! `register` makes gooey the handler for `.gooey` files
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surfaces 4 to 6).

mod args;
mod engine;
mod launch;
mod register;

use std::io::{IsTerminal, Write};
use std::path::{Path, PathBuf};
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
        Cmd::Register => registration(true),
        Cmd::Unregister => registration(false),
        Cmd::ForgetEngine => forget(),
        Cmd::Run {
            file,
            allow_process,
            engine: Engine::Console,
        } => console(&file, allow_process),
    }
}

/// The document in this terminal.
fn console(file: &Path, allow_process: bool) -> Result<u8, Usage> {
    let (dir, guest) = args::document(file)?;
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
    let opts = PlayerOptions {
        args: vec!["gooey".into(), guest],
        env: player_env(cols, rows),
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
    // alternate screen, which would hide them, and a newline does not
    // return the cursor there.
    drop(raw);
    let _ = std::io::stderr().write_all(&err.contents());
    Ok(report(result))
}

/// The player's environment: its screen size, the terminal type, and the
/// variables it chooses a colour depth by.
fn player_env(cols: u16, rows: u16) -> Vec<(String, String)> {
    let mut env = vec![
        ("COLUMNS".into(), cols.to_string()),
        ("LINES".into(), rows.to_string()),
        (
            "TERM".into(),
            std::env::var("TERM").unwrap_or_else(|_| "xterm-256color".into()),
        ),
    ];
    env.extend(terminal::color_env(|k| std::env::var(k).ok()));
    env
}

/// `settings --forget`.
fn forget() -> Result<u8, Usage> {
    let Some(config) = engine::config_dir() else {
        eprintln!("gooey: this user has no config directory, so nothing is remembered");
        return Ok(0);
    };
    match engine::forget(&config) {
        Ok(()) => Ok(0),
        Err(e) => {
            eprintln!("gooey: removing {}: {e}", engine::file(&config).display());
            Ok(1)
        }
    }
}

/// `register` (`on`) or `unregister`.
#[cfg(feature = "gui")]
fn registration(on: bool) -> Result<u8, Usage> {
    let mut warn = |w: String| eprintln!("gooey: {w}");
    let done = if on {
        register::register(&mut warn)
    } else {
        register::unregister(&mut warn)
    };
    match done {
        Ok(()) => Ok(0),
        Err(e) => {
            eprintln!("gooey: {e}");
            Ok(1)
        }
    }
}

/// A registered document opens with `--picker`, which this build lacks.
#[cfg(not(feature = "gui"))]
fn registration(_on: bool) -> Result<u8, Usage> {
    Err(Usage(
        "this gooey has no GUI (built without the gui feature), and a registered .gooey file \
         opens with --picker, which needs it; run documents with `gooey FILE.gooey`"
            .into(),
    ))
}

/// `--engine web`: the document in a window.
#[cfg(feature = "gui")]
fn web(file: &Path) -> Result<u8, Usage> {
    // A missing document is a usage error here, before any window.
    args::document(file)?;
    desktop()?;
    gui(gooey_web::Gui {
        page: PAGE,
        file: Some(absolute(file)?),
        picker: None,
    })
}

/// `file` as an absolute path, for a process that starts elsewhere.
#[cfg(feature = "gui")]
fn absolute(file: &Path) -> Result<PathBuf, Usage> {
    std::path::absolute(file).map_err(|e| Usage(format!("cannot open {}: {e}", file.display())))
}

/// Refuses a window where there is no desktop to show it on.
#[cfg(feature = "gui")]
fn desktop() -> Result<(), Usage> {
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        let set = |k: &str| std::env::var_os(k).is_some_and(|v| !v.is_empty());
        if !set("DISPLAY") && !set("WAYLAND_DISPLAY") {
            return Err(Usage(
                "there is no desktop to open a window on (neither DISPLAY nor WAYLAND_DISPLAY \
                 is set); run the document in this terminal with --engine console"
                    .into(),
            ));
        }
    }
    Ok(())
}

/// `--picker`: the remembered engine, else the engine picker; then a
/// terminal for Console, or the window for Web.
#[cfg(feature = "gui")]
fn picker(file: Option<&Path>) -> Result<u8, Usage> {
    use gooey_web::Engine as Offered;
    #[cfg(windows)]
    launch::free_explorer_console();
    let file = file.map(absolute).transpose()?;
    let remembered = engine::config_dir().as_deref().and_then(engine::load);
    let picker = match (remembered, &file) {
        (Some(Engine::Console), Some(file)) => return Ok(console_window(file)),
        (Some(Engine::Web), _) => None,
        // No document yet (macOS hands it over in the loop), so the
        // terminal cannot start before the loop: the picker, offering
        // the remembered engine only.
        (Some(Engine::Console), None) => Some(vec![Offered::Console]),
        (None, _) => Some(vec![Offered::Console, Offered::Web]),
    };
    gui(gooey_web::Gui {
        page: PAGE,
        file,
        picker,
    })
}

/// Starts a terminal running this executable on `file`: 0, or 1 with the
/// reason on stderr.
#[cfg(feature = "gui")]
fn console_window(file: &Path) -> u8 {
    match std::env::current_exe().and_then(|exe| launch::console(&exe, file)) {
        Ok(()) => 0,
        Err(e) => {
            eprintln!("gooey: starting a terminal for {}: {e}", file.display());
            1
        }
    }
}

/// Runs the event loop: the picker, the window, or both. The window's
/// player runs the document in view mode on a fixed 120 x 40 screen with
/// no terminal: its input comes from the window, and its cells go
/// nowhere.
#[cfg(feature = "gui")]
fn gui(gui: gooey_web::Gui) -> Result<u8, Usage> {
    use gooey_web::{Engine as Picked, Pick};
    use std::sync::Arc;

    let config = engine::config_dir();
    let on_pick = move |file: &Path, pick: &Pick| {
        if pick.always
            && let Some(config) = &config
        {
            let engine = match pick.engine {
                Picked::Console => Engine::Console,
                Picked::Web => Engine::Web,
            };
            if let Err(e) = engine::save(config, engine) {
                eprintln!(
                    "gooey: remembering the engine in {}: {e}",
                    engine::file(config).display()
                );
            }
        }
        match pick.engine {
            Picked::Web => Ok(true),
            Picked::Console => {
                let exe = std::env::current_exe()?;
                launch::console(&exe, &std::path::absolute(file)?)?;
                Ok(false)
            }
        }
    };
    let play = |file: &Path, view: Arc<dyn gooey_host::View>| {
        let (dir, guest) = args::document(file).map_err(|u| std::io::Error::other(u.0))?;
        let err = MemoryOutputPipe::new(1 << 20);
        let opts = PlayerOptions {
            args: vec!["gooey".into(), "--view".into(), guest],
            env: player_env(120, 40),
            dir,
            processes: None,
            view: Some(view),
            stdin: Some(terminal::no_input()),
            stdout: Some(terminal::no_output()),
            stderr: Some(Box::new(err.clone())),
        };
        let result = run_player(PLAYER, opts);
        let text = err.contents();
        let _ = std::io::stderr().write_all(&text);
        match result {
            // A load or runtime error: the player's own words, for the
            // window to show.
            Ok(code) if code != 0 && !text.is_empty() => {
                let text = String::from_utf8_lossy(&text);
                Err(std::io::Error::other(text.trim_end().to_string()).into())
            }
            other => other,
        }
    };
    match gooey_web::run(gui, on_pick, play) {
        Ok(code) => Ok(u8::try_from(code).unwrap_or(1)),
        Err(e) => {
            eprintln!("gooey: {e:#}");
            Ok(1)
        }
    }
}

#[cfg(not(feature = "gui"))]
fn web(_file: &Path) -> Result<u8, Usage> {
    Err(no_gui("--engine web"))
}

#[cfg(not(feature = "gui"))]
fn picker(_file: Option<&Path>) -> Result<u8, Usage> {
    Err(no_gui("--picker"))
}

#[cfg(not(feature = "gui"))]
fn no_gui(what: &str) -> Usage {
    Usage(format!(
        "{what} needs the GUI, and this gooey has none (built without the gui feature); \
         run the document in this terminal with --engine console\n{USAGE}"
    ))
}

fn check_options(dir: PathBuf, guest: String) -> PlayerOptions {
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
