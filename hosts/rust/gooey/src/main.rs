//! `gooey FILE.gooey` runs a markup-only Gooey document in this terminal
//! through the embedded player component (`hosts/player`);
//! `--engine web` runs it in a desktop window, `--picker` asks which, and
//! `register` makes gooey the handler for `.gooey` files
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surfaces 4 to 6).

mod access;
mod args;
mod engine;
mod launch;
// build.rs's; here for its tests.
#[cfg(test)]
mod page_scripts;
mod register;
mod serve;

use std::io::{IsTerminal, Write};
use std::path::{Path, PathBuf};
use std::process::ExitCode;

use args::{Cmd, Engine, Packs, Render, USAGE, Usage};
use gooey_host::compiled::CompiledPacks;
use gooey_host::escape;
use gooey_host::packs::PackTrace;
use gooey_host::remote;
use gooey_host::terminal::{self, RawTerminal};
use gooey_host::{Grant, PackPolicy, PlayerOptions, run_precompiled_player};

/// The player component, built by `hosts/player/build.sh` and compiled for
/// this system by build.rs.
static PLAYER: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/player.cwasm"));

/// The Web engine's page, built by `hosts/web/build.sh`, and the hashes of
/// its scripts, from build.rs.
#[cfg(feature = "gui")]
static PAGE: gooey_web::Page = gooey_web::Page {
    html: include_str!(env!("GOOEY_WEB_PAGE")),
    script_src: env!("GOOEY_WEB_SCRIPT_SRC"),
};

const USAGE_EXIT: u8 = 2;

/// Names a file that gets one line per call the document makes into a
/// WASM pack ([`gooey_host::packs::PackEvent`]). The lines hold what is
/// typed into the page, so it is off unless set.
const TRACE_PACKS: &str = "GOOEY_TRACE_PACKS";

/// How much of the player's stderr a run in the terminal keeps to print
/// at its end.
const PLAYER_STDERR: usize = 1 << 20;

fn main() -> ExitCode {
    // An unknown executable path reads as outside an app bundle; the path
    // matters only to a bare launch on macOS.
    let exe = std::env::current_exe().unwrap_or_default();
    let cmd = utf8_args(std::env::args_os().skip(1))
        .and_then(|argv| args::command(&argv, &exe, cfg!(target_os = "macos")));
    match cmd.and_then(go) {
        Ok(code) => ExitCode::from(code),
        Err(usage) => {
            say(&format!("gooey: {usage}"));
            ExitCode::from(USAGE_EXIT)
        }
    }
}

/// The arguments as text. One that is not valid UTF-8 is a usage error
/// rather than a panic: the player names documents by UTF-8 paths. The
/// error shows it escaped, its invalid bytes as `\xNN`.
fn utf8_args(argv: impl IntoIterator<Item = std::ffi::OsString>) -> Result<Vec<String>, Usage> {
    argv.into_iter()
        .map(|a| {
            a.into_string().map_err(|a| {
                Usage(format!(
                    "{} is not valid UTF-8; gooey takes only UTF-8 paths and arguments",
                    escape::controls(a.as_encoded_bytes())
                ))
            })
        })
        .collect()
}

/// Shows one of gooey's own messages: on stderr, or in a message box once
/// a Windows `--picker` has released Explorer's console.
fn say(msg: &str) {
    #[cfg(windows)]
    if launch::console_freed() {
        launch::message_box(msg);
        return;
    }
    eprintln!("{msg}");
}

/// Runs the command and returns the exit code; a `Usage` is exit 2.
fn go(cmd: Cmd) -> Result<u8, Usage> {
    match cmd {
        Cmd::Version => {
            println!("gooey {}", env!("CARGO_PKG_VERSION"));
            Ok(0)
        }
        Cmd::Pull { reference } => Ok(pull(&reference)),
        Cmd::Serve {
            file,
            listen,
            keeps,
            packs,
        } => serve::serve(&file, listen, &keeps, packs),
        Cmd::Check { file, packs } => {
            let (dir, guest) = args::document(&file)?;
            if let Err(e) = access::asked(&file) {
                say(&format!("gooey: {}", escape::controls(e)));
                return Ok(1);
            }
            Ok(play(check_options(dir, guest, page_policy(packs)?)))
        }
        Cmd::Run {
            file,
            engine: Engine::Web,
            render,
            packs,
            ..
        } => web(&file, render, packs),
        Cmd::Picker { file } => picker(file.as_deref()),
        Cmd::Register => registration(true),
        Cmd::Unregister => registration(false),
        Cmd::ForgetEngine => forget("the engine", engine::file, engine::forget),
        Cmd::ForgetAccess => forget("what pages may do", access::directory, access::forget),
        Cmd::Run {
            file,
            allow_process,
            engine: Engine::Console,
            packs,
            ..
        } => console(&file, allow_process, packs),
    }
}

/// The document in this terminal.
fn console(file: &Path, allow_process: bool, packs: Packs) -> Result<u8, Usage> {
    let (dir, guest) = args::document(file)?;
    if !(std::io::stdin().is_terminal() && std::io::stdout().is_terminal()) {
        return Err(Usage(format!(
            "{0} needs a terminal on stdin and stdout; use `gooey --check {0}` to load it without one\n{USAGE}",
            escape::path(file),
        )));
    }
    // Everything that can refuse comes before the terminal changes.
    if allow_process {
        terminal::can_grant_processes().map_err(|e| Usage(e.to_string()))?;
    }
    let mut packs = page_policy(packs)?;
    if packs.grants.is_empty() {
        match allowed_here(access::asked(file)) {
            Ok(grants) => packs.grants = grants,
            Err(code) => return Ok(code),
        }
    }
    let (cols, rows) = terminal::size().map_err(|e| Usage(format!("{e:#}")))?;
    let (stderr, player) = terminal::held_stderr(PLAYER_STDERR);
    let mut env = vec![
        ("COLUMNS".into(), cols.to_string()),
        ("LINES".into(), rows.to_string()),
        (
            "TERM".into(),
            std::env::var("TERM").unwrap_or_else(|_| "xterm-256color".into()),
        ),
    ];
    env.extend(terminal::color_env(|k| std::env::var(k).ok()));
    let mut opts = PlayerOptions {
        args: vec!["gooey".into(), guest],
        env,
        dir,
        processes: None,
        console_size: Some(Box::new(|| terminal::size().ok())),
        packs,
        view: None,
        stdin: None,
        stdout: None,
        stderr: Some(stderr),
    };
    #[cfg(debug_assertions)]
    panic_for_tests(&mut opts);
    #[cfg(unix)]
    if let Err(e) = terminal::restore_on_signal() {
        eprintln!("gooey: {e:#}");
        return Ok(1);
    }
    // The player's errors go out only when this drops: raw mode includes
    // the alternate screen, which would hide them, and a newline does not
    // return the cursor there. A panic of the host drops it too.
    let raw = match RawTerminal::enter() {
        Ok(raw) => raw.then_show(player),
        Err(e) => {
            eprintln!("gooey: {e:#}");
            return Ok(1);
        }
    };
    // In raw mode, so the terminal's answer is not echoed or held for Enter.
    terminal::probe(&mut opts.env);
    if allow_process {
        let grant = terminal::process_grant().map_err(|e| Usage(e.to_string()))?;
        opts.processes = Some(grant.processes);
        opts.stdin = Some(grant.stdin);
    }
    let result = run_player(opts);
    drop(raw);
    Ok(report(result))
}

/// Debug builds only, for `tests/cli.rs`: a host panic while a document
/// is on the screen, which nothing outside gooey can cause. With
/// `GOOEY_TEST_PANIC_AT_COLS=N` the player's question for the terminal's
/// size panics once the terminal is N columns wide, and the player's Go
/// runtime logs its start to stderr, so there is guest text to show.
#[cfg(debug_assertions)]
fn panic_for_tests(opts: &mut PlayerOptions) {
    let Some(at) = std::env::var("GOOEY_TEST_PANIC_AT_COLS")
        .ok()
        .and_then(|n| n.parse::<u16>().ok())
    else {
        return;
    };
    opts.env.push(("GODEBUG".into(), "inittrace=1".into()));
    opts.console_size = Some(Box::new(move || {
        let size = terminal::size().ok()?;
        assert_ne!(size.0, at, "a test's panic \x1b[2J");
        Some(size)
    }));
}

/// What a page's packs may do, asked in this terminal unless the page `asked`
/// for nothing or was allowed it before. The error is the exit code of a page
/// that was not allowed.
fn allowed_here(asked: Result<Option<access::Access>, String>) -> Result<Vec<Grant>, u8> {
    let access = asked.map_err(|e| {
        eprintln!("gooey: {}", escape::controls(e));
        1
    })?;
    let Some(access) = access else {
        return Ok(Vec::new());
    };
    let config = engine::config_dir();
    if config.as_deref().is_some_and(|c| access.remembered(c)) {
        return Ok(access.grants);
    }
    match access.ask() {
        Ok(true) => {
            remember(&access, config.as_deref());
            Ok(access.grants)
        }
        Ok(false) => {
            eprintln!(
                "gooey: {} was not allowed that, so it was not {}",
                access.name(),
                access.what()
            );
            Err(1)
        }
        Err(e) => {
            eprintln!("gooey: asking about {}: {e}", access.name());
            Err(1)
        }
    }
}

/// Keeps the answer. One that cannot be kept is asked for again.
fn remember(access: &access::Access, config: Option<&Path>) {
    if let Some(config) = config
        && let Err(e) = access.remember(config)
    {
        say(&format!(
            "gooey: remembering the answer in {}: {e}",
            escape::path(&access::directory(config))
        ));
    }
}

/// `settings --forget` and `--forget-access`: clears `what`, which is kept
/// at `place` in the config directory.
fn forget(
    what: &str,
    place: impl Fn(&Path) -> std::path::PathBuf,
    clear: impl Fn(&Path) -> std::io::Result<()>,
) -> Result<u8, Usage> {
    let Some(config) = engine::config_dir() else {
        eprintln!("gooey: this user has no config directory, so {what} is not remembered");
        return Ok(0);
    };
    match clear(&config) {
        Ok(()) => Ok(0),
        Err(e) => {
            // The directory comes from the environment (HOME, XDG_CONFIG_HOME).
            eprintln!("gooey: removing {}: {e}", escape::path(&place(&config)));
            Ok(1)
        }
    }
}

/// `register` (`on`) or `unregister`. Each of `register`'s messages is
/// one line of its own text and the paths it names (this executable's,
/// directories from the environment). register.rs writes each path with
/// `escape::path`, so a byte that is not UTF-8 shows as `\xNN`; escaping
/// the whole line covers the rest of it and changes no path again.
#[cfg(feature = "gui")]
fn registration(on: bool) -> Result<u8, Usage> {
    let mut warn = |w: String| eprintln!("gooey: {}", escape::controls(w));
    let done = if on {
        register::register(&mut warn)
    } else {
        register::unregister(&mut warn)
    };
    match done {
        Ok(()) => Ok(0),
        Err(e) => {
            eprintln!("gooey: {}", escape::controls(e));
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

/// The player's environment in a window, exactly: none of this process's
/// variables pass, so a run from a shell and a double-click draw alike.
#[cfg_attr(not(feature = "gui"), allow(dead_code))]
fn view_env() -> Vec<(String, String)> {
    [
        ("COLUMNS", "120"),
        ("LINES", "40"),
        ("TERM", "xterm-256color"),
        ("COLORTERM", "truecolor"),
    ]
    .into_iter()
    .map(|(k, v)| (k.into(), v.into()))
    .collect()
}

/// The message of a window player's non-zero exit: the tail of its
/// stderr, decoded lossily, or the code when it wrote nothing.
#[cfg_attr(not(feature = "gui"), allow(dead_code))]
fn play_error(code: i32, tail: &[u8]) -> String {
    let text = String::from_utf8_lossy(tail);
    let text = text.trim();
    if text.is_empty() {
        format!("the document exited with code {code}")
    } else {
        text.to_string()
    }
}

/// `file` as an absolute path, without touching the file system: a
/// document that cannot be opened is the window's error to show.
#[cfg(feature = "gui")]
fn absolute(file: &Path) -> Result<std::path::PathBuf, Usage> {
    std::path::absolute(file).map_err(|e| Usage(format!("cannot open {}: {e}", escape::path(file))))
}

/// `--engine web`: the document in a window.
#[cfg(feature = "gui")]
fn web(file: &Path, render: Option<Render>, packs: Packs) -> Result<u8, Usage> {
    let gui_args = gooey_web::Gui {
        page: PAGE,
        file: Some(absolute(file)?),
        picker: None,
        preset: None,
    };
    gui(gui_args, render, page_policy(packs)?)
}

/// `--picker`: always through the event loop, so its errors show in the
/// window. The remembered engine is the preset (not saved again); else
/// the picker asks.
#[cfg(feature = "gui")]
fn picker(file: Option<&Path>) -> Result<u8, Usage> {
    // First: from here on Explorer's console is gone, and gooey's own
    // messages show in message boxes, a usage error below among them.
    #[cfg(windows)]
    launch::free_explorer_console();
    let file = file.map(absolute).transpose()?;
    let remembered = engine::config_dir().as_deref().and_then(engine::load);
    // Explorer's command line carries no --offline and no --strict:
    // GOOEY_OFFLINE and GOOEY_STRICT do.
    gui(
        picker_gui(file, remembered),
        None,
        page_policy(Packs::default())?,
    )
}

/// The event loop's arguments for `--picker`.
#[cfg(feature = "gui")]
fn picker_gui(file: Option<std::path::PathBuf>, remembered: Option<Engine>) -> gooey_web::Gui {
    use gooey_web::{Engine as Offered, Pick};
    gooey_web::Gui {
        page: PAGE,
        file,
        picker: Some(vec![Offered::Console, Offered::Web]),
        preset: remembered.map(|engine| Pick {
            engine: match engine {
                Engine::Console => Offered::Console,
                Engine::Web => Offered::Web,
            },
            always: false,
        }),
    }
}

/// What was allowed on the screen, and for which document.
#[cfg(feature = "gui")]
type Allowed = (std::path::PathBuf, Vec<Grant>);

/// Runs the event loop: the picker, the window, or both. A pick of
/// Console starts a terminal (Surface 6); the window's player runs the
/// document in view mode. Then it ends the process through
/// [`end_after_run`], with the usage error (exit 2) shown first.
#[cfg(feature = "gui")]
fn gui(gui: gooey_web::Gui, render: Option<Render>, packs: PackPolicy) -> ! {
    use gooey_web::{Engine as Picked, Pick};
    use std::sync::{Arc, Mutex, PoisonError};

    let config = engine::config_dir();
    let granted_to = gui.file.clone();
    let allowed: Arc<Mutex<Option<Allowed>>> = Arc::default();
    let ask = {
        let (config, allowed) = (config.clone(), allowed.clone());
        // --allow answers for the document it was written for.
        let answered = granted_to.clone().filter(|_| !packs.grants.is_empty());
        move |file: &Path| -> wasmtime::Result<Option<gooey_web::Ask>> {
            if answered.as_deref() == Some(file) {
                return Ok(None);
            }
            let Some(access) = access::asked(file).map_err(wasmtime::Error::msg)? else {
                return Ok(None);
            };
            let give = {
                let (allowed, file) = (allowed.clone(), file.to_path_buf());
                move |grants| {
                    *allowed.lock().unwrap_or_else(PoisonError::into_inner) = Some((file, grants));
                }
            };
            if config.as_deref().is_some_and(|c| access.remembered(c)) {
                give(access.grants);
                return Ok(None);
            }
            let config = config.clone();
            Ok(Some(gooey_web::Ask {
                file: access.name(),
                lines: access.lines.clone(),
                allow: Box::new(move || {
                    remember(&access, config.as_deref());
                    give(access.grants);
                }),
            }))
        }
    };
    let on_pick = move |file: &Path, pick: &Pick| -> wasmtime::Result<bool> {
        if pick.always
            && let Some(config) = &config
        {
            let engine = match pick.engine {
                Picked::Console => Engine::Console,
                Picked::Web => Engine::Web,
            };
            if let Err(e) = engine::save(config, engine) {
                say(&format!(
                    "gooey: remembering the engine in {}: {e}",
                    escape::path(&engine::file(config))
                ));
            }
        }
        match pick.engine {
            Picked::Web => Ok(true),
            Picked::Console => {
                let exe = std::env::current_exe()?;
                launch::console(&exe, file).map_err(|e| {
                    wasmtime::Error::msg(format!(
                        "starting a terminal for {}: {e}",
                        escape::path(file)
                    ))
                })?;
                Ok(false)
            }
        }
    };
    let play = move |file: &Path, view: Arc<dyn gooey_host::View>| -> wasmtime::Result<i32> {
        let (dir, guest) = args::document(file).map_err(|u| wasmtime::Error::msg(u.0))?;
        let (stderr, tail) = terminal::stderr_with_tail(16 * 1024);
        let mut args = vec!["gooey".into(), "--view".into()];
        args.extend(render.map(|r| format!("--render={}", r.name())));
        args.push(guest);
        // One policy for every document of this window, so they share one
        // trace file, but not the grants.
        let mut packs = policy_for(&packs, granted_to.as_deref(), file);
        if let Some((page, grants)) = &*allowed.lock().unwrap_or_else(PoisonError::into_inner)
            && page == file
        {
            packs.grants = grants.clone();
        }
        let opts = PlayerOptions {
            args,
            env: view_env(),
            dir,
            processes: None,
            console_size: None,
            packs,
            view: Some(view),
            stdin: Some(terminal::no_input()),
            stdout: Some(terminal::no_output()),
            stderr: Some(stderr),
        };
        match run_player(opts)? {
            0 => Ok(0),
            code => Err(wasmtime::Error::msg(play_error(code, &tail.contents()))),
        }
    };
    let code = match gui_exit(gooey_web::run(gui, on_pick, ask, play)) {
        Ok(code) => code,
        Err(usage) => {
            say(&format!("gooey: {usage}"));
            USAGE_EXIT
        }
    };
    end_after_run(code)
}

/// Ends the process after `gooey_web::run`, without exit handlers:
/// libc's `exit()` runs native libraries' handlers, and one (Mesa's
/// u_queue) joins threads a stopped event loop leaves behind, which can
/// hang; the player's thread may also still be running (spec Surface 4,
/// "Ending the process after `run`"). Our own output is flushed first.
#[cfg(feature = "gui")]
fn end_after_run(code: u8) -> ! {
    let _ = std::io::stdout().flush();
    let _ = std::io::stderr().flush();
    #[cfg(unix)]
    {
        // SAFETY: _exit takes any status, runs no atexit handler and no
        // destructor, and does not return.
        unsafe { libc::_exit(libc::c_int::from(code)) }
    }
    #[cfg(windows)]
    {
        use windows_sys::Win32::System::Threading::{GetCurrentProcess, TerminateProcess};
        // SAFETY: the pseudo-handle of this process; TerminateProcess on
        // it does not return.
        unsafe { TerminateProcess(GetCurrentProcess(), u32::from(code)) };
        // Reached only if TerminateProcess failed.
        std::process::exit(i32::from(code))
    }
    #[cfg(not(any(unix, windows)))]
    std::process::exit(i32::from(code))
}

/// The exit for what `gooey_web::run` returned: a `gooey_web::Usage` is
/// exit 2 (through [`Usage`]); any other error is shown and is 1. Neither
/// is gooey's own text, so both are escaped ([`escape::lines`]).
#[cfg(feature = "gui")]
fn gui_exit(result: wasmtime::Result<i32>) -> Result<u8, Usage> {
    match result {
        Ok(code) => Ok(gooey_host::exit_code(code)),
        Err(e) => match e.downcast_ref::<gooey_web::Usage>() {
            Some(usage) => Err(Usage(escape::lines(usage.to_string()))),
            None => {
                say(&error_line(&e));
                Ok(1)
            }
        },
    }
}

#[cfg(not(feature = "gui"))]
fn web(_file: &Path, _render: Option<Render>, _packs: Packs) -> Result<u8, Usage> {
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

fn check_options(dir: std::path::PathBuf, guest: String, packs: PackPolicy) -> PlayerOptions {
    PlayerOptions {
        args: vec!["gooey".into(), "--check".into(), guest],
        env: Vec::new(),
        dir,
        processes: None,
        console_size: None,
        packs,
        view: None,
        stdin: None,
        // A check draws nothing; whatever the player writes there is
        // dropped, not sent raw to this terminal.
        stdout: Some(terminal::no_output()),
        // The player's load error reaches this terminal escaped.
        stderr: Some(terminal::escaped_stderr()),
    }
}

/// The pack policy of a run or a check: a pack of a Gooey server is looked
/// for in the directories of `GOOEY_PACK_STORES`, then in the cache, and
/// then fetched, which `offline` or `GOOEY_OFFLINE` leaves out. This is
/// where `GOOEY_OFFLINE`, `GOOEY_PACK_STORES` and
/// `GOOEY_INSECURE_REGISTRIES` are read.
fn pack_policy(offline: bool, get: impl Fn(&str) -> Option<String>) -> PackPolicy {
    let on = |name: &str| get(name).is_some_and(|v| !v.is_empty() && v != "0");
    PackPolicy {
        remote: true,
        strict: on("GOOEY_STRICT"),
        offline: offline || on("GOOEY_OFFLINE"),
        insecure_registries: remote::insecure_from_env(get("GOOEY_INSECURE_REGISTRIES").as_deref()),
        stores: stores_from_env(get("GOOEY_PACK_STORES").as_deref()),
        ..PackPolicy::default()
    }
}

/// The directories of a `GOOEY_PACK_STORES` value, separated as `PATH` is.
/// A relative one is left out, as an unset one is: it would name another
/// directory for each place that gooey is started from.
fn stores_from_env(value: Option<&str>) -> Vec<PathBuf> {
    std::env::split_paths(value.unwrap_or(""))
        .filter(|dir| dir.is_absolute())
        .collect()
}

/// The packs' compiled code in `dir`. Without it every run compiles its
/// packs again, which is slow and not wrong, so a directory that cannot be
/// used is a note on stderr.
fn compiled_packs(dir: Option<PathBuf>) -> Option<CompiledPacks> {
    let dir = dir?;
    CompiledPacks::open(&dir)
        .inspect_err(|e| {
            eprintln!(
                "gooey: packs are compiled again in each run: {} cannot keep them: {}",
                escape::path(&dir),
                escape::controls(format!("{e:#}"))
            );
        })
        .ok()
}

/// `policy` for `file`. `--allow` was written for the document on the
/// command line, `granted_to`. A window can be handed others while it is
/// open (macOS opens a document in the running app), and one of those can
/// give a package the same `Id`, so it gets no grant.
#[cfg_attr(not(feature = "gui"), allow(dead_code))]
fn policy_for(policy: &PackPolicy, granted_to: Option<&Path>, file: &Path) -> PackPolicy {
    let mut policy = policy.clone();
    if granted_to != Some(file) {
        policy.grants.clear();
    }
    policy
}

/// The policy a document runs under: this process's environment, with the
/// trace [`TRACE_PACKS`] asks for.
fn page_policy(packs: Packs) -> Result<PackPolicy, Usage> {
    let set = pack_policy(packs.offline, |k| std::env::var(k).ok());
    let policy = PackPolicy {
        strict: packs.strict || set.strict,
        grants: packs.grants,
        compiled: compiled_packs(remote::default_compiled_dir()),
        ..set
    };
    match std::env::var_os(TRACE_PACKS) {
        Some(file) => traced(policy, Path::new(&file)),
        None => Ok(policy),
    }
}

/// `policy`, traced to `file`, which is created or emptied.
fn traced(mut policy: PackPolicy, file: &Path) -> Result<PackPolicy, Usage> {
    let out = std::fs::File::create(file)
        .map_err(|e| Usage(format!("{TRACE_PACKS}: {}: {e}", escape::path(file))))?;
    policy.trace = Some(PackTrace::new(move |event| {
        // A full disk loses lines, not the page.
        let _ = writeln!(&out, "{event}");
    }));
    Ok(policy)
}

/// `gooey pull`: prints what to paste into a document and returns 0, or
/// prints the error and returns 1. A pull reads the server whatever
/// `GOOEY_OFFLINE` says.
fn pull(reference: &str) -> u8 {
    let policy = PackPolicy {
        offline: false,
        ..pack_policy(false, |k| std::env::var(k).ok())
    };
    let pulled = remote::Remote::new()
        .map_err(|e| format!("{reference}: cannot start a fetch: {e}"))
        .and_then(|r| r.pull(&policy, reference));
    match pulled {
        Ok(p) => {
            println!("{}", escape::lines(p.to_string()));
            0
        }
        Err(e) => {
            // The server's words and the reference can be in it.
            eprintln!("gooey: {}", escape::controls(e));
            1
        }
    }
}

/// Runs the embedded player.
fn run_player(opts: PlayerOptions) -> gooey_host::Result<i32> {
    // SAFETY: build.rs compiled PLAYER, and it is part of this executable.
    unsafe { run_precompiled_player(PLAYER, opts) }
}

fn play(opts: PlayerOptions) -> u8 {
    report(run_player(opts))
}

/// The player's exit code ([`gooey_host::exit_code`]); an error is
/// printed and is 1.
fn report<E: std::fmt::Display>(result: Result<i32, E>) -> u8 {
    match result {
        Ok(code) => gooey_host::exit_code(code),
        Err(e) => {
            eprintln!("{}", error_line(&e));
            1
        }
    }
}

/// `gooey: ` and the error's chain. The chain is not gooey's own text (a
/// trap's, the guest's, a path's), so its controls are escaped; it can
/// run over lines (a wasm backtrace), so the line feed stays
/// ([`escape::lines`]).
fn error_line(e: &impl std::fmt::Display) -> String {
    format!("gooey: {}", escape::lines(format!("{e:#}")))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn utf8_args_pass_and_others_are_usage() {
        let ok = utf8_args(["--check".into(), "größe doc.gooey".into()]);
        assert_eq!(
            ok,
            Ok(vec!["--check".to_string(), "größe doc.gooey".into()])
        );
        #[cfg(unix)]
        {
            use std::os::unix::ffi::OsStringExt;
            let bad = std::ffi::OsString::from_vec(b"doc\xff\x1b.gooey".to_vec());
            let e = utf8_args([bad]).unwrap_err();
            assert!(e.0.contains("not valid UTF-8"), "{e}");
            // The invalid byte and the control are escaped, not printed.
            assert!(e.0.contains(r"doc\xff\x1b.gooey"), "{e}");
        }
    }

    /// `--check` gives the player an escaping stderr
    /// (`terminal::escaped_stderr`) and a sink for stdout; `None` would
    /// inherit this process's, the player's bytes unescaped.
    #[test]
    fn check_does_not_inherit_the_players_output() {
        let opts = check_options(
            std::path::PathBuf::from("."),
            "/a.gooey".into(),
            PackPolicy::default(),
        );
        assert!(opts.stderr.is_some());
        assert!(opts.stdout.is_some());
        assert!(opts.stdin.is_none());
    }

    #[test]
    fn an_error_line_escapes_controls_but_the_line_feed() {
        let e = "trap in /a\x1b[2J.gooey\r\nwasm backtrace:\u{9b}";
        assert_eq!(
            error_line(&e),
            "gooey: trap in /a\\x1b[2J.gooey\\x0d\nwasm backtrace:\\u009b"
        );
    }

    #[test]
    fn view_env_is_fixed() {
        let env = view_env();
        let pairs: Vec<(&str, &str)> = env.iter().map(|(k, v)| (&k[..], &v[..])).collect();
        assert_eq!(
            pairs,
            [
                ("COLUMNS", "120"),
                ("LINES", "40"),
                ("TERM", "xterm-256color"),
                ("COLORTERM", "truecolor"),
            ]
        );
    }

    #[test]
    fn play_error_carries_the_stderr_tail() {
        assert_eq!(
            play_error(1, b"gooey: open /a.gooey: no such file\n"),
            "gooey: open /a.gooey: no such file"
        );
        // Bytes that are not UTF-8 are decoded lossily, not dropped.
        assert_eq!(play_error(1, b"bad \xff byte"), "bad \u{fffd} byte");
        assert_eq!(play_error(3, b""), "the document exited with code 3");
        assert_eq!(play_error(3, b" \n"), "the document exited with code 3");
    }

    /// The policy the embedded page is served with lets it run its script,
    /// and is the page's own copy.
    #[cfg(feature = "gui")]
    #[test]
    fn the_page_is_served_with_its_script_s_hash() {
        assert_eq!(page_scripts::sources(PAGE.html), Ok(PAGE.script_src.into()));
        assert!(PAGE.script_src.starts_with("'sha256-"));
    }

    #[cfg(feature = "gui")]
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

    #[cfg(feature = "gui")]
    #[test]
    fn a_remembered_engine_is_the_preset_with_the_full_picker() {
        use gooey_web::{Engine as Offered, Pick};
        let all = Some(vec![Offered::Console, Offered::Web]);
        // macOS: no file yet, Console remembered.
        let gui = picker_gui(None, Some(Engine::Console));
        assert_eq!(gui.file, None);
        assert_eq!(gui.picker, all);
        assert_eq!(
            gui.preset,
            Some(Pick {
                engine: Offered::Console,
                always: false
            })
        );
        let doc = std::path::PathBuf::from("/home/zoë/my doc.gooey");
        let gui = picker_gui(Some(doc.clone()), Some(Engine::Web));
        assert_eq!(gui.file, Some(doc.clone()));
        assert_eq!(gui.picker, all);
        assert_eq!(
            gui.preset,
            Some(Pick {
                engine: Offered::Web,
                always: false
            })
        );
        // Nothing remembered: the picker asks.
        let gui = picker_gui(Some(doc), None);
        assert_eq!(gui.picker, all);
        assert_eq!(gui.preset, None);
    }

    #[cfg(feature = "gui")]
    #[test]
    fn a_window_file_is_made_absolute_without_the_file_system() {
        let abs = absolute(Path::new("no such dir/größe doc.gooey")).unwrap();
        assert!(abs.is_absolute());
        assert!(abs.ends_with("no such dir/größe doc.gooey"));
    }

    // One name lookup over a table, for pack_policy's `get`.
    fn env<'a>(pairs: &'a [(&'a str, &'a str)]) -> impl Fn(&str) -> Option<String> + 'a {
        move |k| {
            pairs
                .iter()
                .find(|(n, _)| *n == k)
                .map(|(_, v)| v.to_string())
        }
    }

    #[test]
    fn a_trace_file_that_cannot_be_made_is_usage() {
        assert!(PackPolicy::default().trace.is_none());
        let dir = std::env::temp_dir().join(format!("gooey-trace-{}", std::process::id()));
        std::fs::create_dir(&dir).unwrap();
        let made = traced(PackPolicy::default(), &dir.join("calls"));
        let refused = traced(PackPolicy::default(), &dir.join("no\x1bdir").join("calls"));
        let there = dir.join("calls").is_file();
        std::fs::remove_dir_all(&dir).unwrap();
        assert!(made.unwrap().trace.is_some() && there);
        // The path is the environment's, so its controls are escaped.
        let Usage(m) = refused.unwrap_err();
        assert!(m.starts_with("GOOEY_TRACE_PACKS: "), "{m}");
        assert!(!m.contains('\x1b'), "{m}");
    }

    #[test]
    fn a_grant_is_for_the_document_on_the_command_line() {
        let policy = PackPolicy {
            grants: vec![Grant::parse("p=env:HOME").unwrap()],
            ..PackPolicy::default()
        };
        let (a, b) = (Path::new("/a.gooey"), Path::new("/b.gooey"));
        assert_eq!(policy_for(&policy, Some(a), a).grants, policy.grants);
        assert!(policy_for(&policy, Some(a), b).grants.is_empty());
        assert!(policy_for(&policy, None, b).grants.is_empty());
    }

    #[test]
    fn pack_policy_reads_the_environment() {
        assert!(pack_policy(false, env(&[])).remote);
        assert!(!pack_policy(false, env(&[])).offline);
        assert!(pack_policy(false, env(&[("GOOEY_OFFLINE", "1")])).offline);
        assert!(!pack_policy(false, env(&[("GOOEY_OFFLINE", "0")])).offline);
        assert!(!pack_policy(false, env(&[("GOOEY_OFFLINE", "")])).offline);
        assert!(pack_policy(true, env(&[])).offline);
        assert!(!pack_policy(false, env(&[])).strict);
        assert!(pack_policy(false, env(&[("GOOEY_STRICT", "1")])).strict);
        assert!(!pack_policy(false, env(&[("GOOEY_STRICT", "0")])).strict);
        let p = pack_policy(false, env(&[("GOOEY_INSECURE_REGISTRIES", "a.lan")]));
        assert_eq!(p.insecure_registries, vec!["a.lan".to_string()]);
        assert!(p.remote);
        assert!(p.stores.is_empty());
    }

    #[test]
    fn pack_stores_are_absolute_directories_in_order() {
        assert!(stores_from_env(None).is_empty());
        assert!(stores_from_env(Some("")).is_empty());
        let dir = std::env::temp_dir();
        let (a, b) = (dir.join("a"), dir.join("b"));
        let value = std::env::join_paths([&a, Path::new("relative"), &b]).unwrap();
        assert_eq!(stores_from_env(value.to_str()), vec![a, b]);
    }
}
