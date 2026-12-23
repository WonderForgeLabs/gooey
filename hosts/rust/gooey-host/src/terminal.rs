//! The terminal work WASI cannot do: raw mode, its size, the reset on the
//! way out, and the handoff to a child process.

use std::io::Write;
use std::sync::Arc;
#[cfg(unix)]
use std::sync::atomic::{AtomicBool, Ordering};

use crossterm::terminal;
use wasmtime::Result;
use wasmtime::error::Context;
use wasmtime_wasi::cli::AsyncStdinStream;

use crate::process::Handoff;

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
        Ok(RawTerminal)
    }
}

impl Drop for RawTerminal {
    fn drop(&mut self) {
        restore();
    }
}

/// The reset and cooked mode: all that dropping a [`RawTerminal`] does.
fn restore() {
    restore_to(&mut std::io::stdout());
}

/// The reset, written to `out`, and cooked mode.
fn restore_to(out: &mut impl Write) {
    let _ = out.write_all(RESET);
    let _ = out.flush();
    let _ = terminal::disable_raw_mode();
}

/// On SIGTERM, SIGHUP or SIGINT, does what dropping a [`RawTerminal`]
/// does and exits with 128 plus the signal's number, the code a shell
/// gives a process that a signal ended. Without it a signal ends the
/// process with no drop run, and the terminal stays raw, on the alternate
/// screen and in mouse mode. In raw mode ctrl+c is a key, so SIGINT comes
/// from `kill`. While a child holds the terminal (`--allow-process`)
/// SIGINT does nothing here: the terminal sends a ctrl+c to every process
/// in the foreground, and that one was meant for the child, as in Go's
/// `App.Suspend`. The wait is on a thread of its own, so a guest
/// that never returns still ends. The guest keeps running until the
/// exit, so the reset goes out only after [`take_terminal`] has taken the
/// terminal from it: nothing it writes, on stdout or stderr, can follow
/// the reset. The signal path prints nothing of its own.
#[cfg(unix)]
pub fn restore_on_signal() -> Result<()> {
    use signal_hook::consts::{SIGHUP, SIGINT, SIGTERM};
    // Read when the signal arrives, not when the thread wakes: by then the
    // child can have ended and given the terminal back. Registered before
    // `Signals`, so it has run when the thread is told.
    // SAFETY: the action only touches atomics.
    unsafe {
        signal_hook::low_level::register(SIGINT, || {
            if !CHILD_HAS_TERMINAL.load(Ordering::SeqCst) {
                INTERRUPTED.store(true, Ordering::SeqCst);
            }
        })
    }
    .context("signals")?;
    let mut signals =
        signal_hook::iterator::Signals::new([SIGTERM, SIGHUP, SIGINT]).context("signals")?;
    std::thread::Builder::new()
        .name("gooey-signals".into())
        .spawn(move || {
            let ends = |&signo: &i32| signo != SIGINT || INTERRUPTED.load(Ordering::SeqCst);
            if let Some(signo) = signals.forever().find(ends) {
                match take_terminal() {
                    Some(mut tty) => restore_to(&mut tty),
                    None => restore(),
                }
                std::process::exit(128 + signo);
            }
        })
        .context("starting the signal thread")?;
    Ok(())
}

/// A child has the terminal: between [`TerminalHandoff`]'s `before` and
/// `after`.
#[cfg(unix)]
static CHILD_HAS_TERMINAL: AtomicBool = AtomicBool::new(false);

/// A SIGINT arrived while no child had the terminal.
#[cfg(unix)]
static INTERRUPTED: AtomicBool = AtomicBool::new(false);

/// How long [`take_terminal`] waits for a write already under way through
/// Rust's stdout or stderr to end.
#[cfg(unix)]
const WRITE_WAIT: std::time::Duration = std::time::Duration::from_secs(1);

/// Takes the terminal from every other writer and returns fd 1's file:
/// fd 1, and fd 2 when it is a terminal, then name `/dev/null`, so a
/// guest's later writes, and the flush of what Rust's stdout still
/// buffers at exit, go nowhere. A stderr that is not a terminal (a log
/// file) keeps its writes. It then holds Rust's stdout lock, and the
/// stderr lock for a terminal stderr, which a guest's writes take
/// (wasmtime-wasi's inherited streams write through `std::io::stdout` and
/// `std::io::stderr`), so a write already under way ends before the
/// caller writes; it waits for that at most [`WRITE_WAIT`]. `None` when
/// fd 1 cannot be duplicated.
#[cfg(unix)]
fn take_terminal() -> Option<std::fs::File> {
    use std::os::fd::{AsRawFd, FromRawFd};

    // SAFETY: duplicates this process's fd 1; the new descriptor is ours.
    let saved = unsafe { libc::dup(libc::STDOUT_FILENO) };
    if saved < 0 {
        return None;
    }
    // SAFETY: dup returned this descriptor, and nothing else owns it.
    let tty = unsafe { std::fs::File::from_raw_fd(saved) };
    // SAFETY: isatty only reads this process's fd 2.
    let stderr_tty = unsafe { libc::isatty(libc::STDERR_FILENO) } == 1;
    if let Ok(null) = std::fs::OpenOptions::new().write(true).open("/dev/null") {
        // SAFETY: both are open descriptors of this process.
        unsafe { libc::dup2(null.as_raw_fd(), libc::STDOUT_FILENO) };
        if stderr_tty {
            // SAFETY: both are open descriptors of this process.
            unsafe { libc::dup2(null.as_raw_fd(), libc::STDERR_FILENO) };
        }
    }
    let (held, wait) = std::sync::mpsc::channel();
    // Never ends: the locks are held until the process exits.
    let _ = std::thread::Builder::new()
        .name("gooey-stdout".into())
        .spawn(move || {
            let _out = std::io::stdout().lock();
            let _err = stderr_tty.then(|| std::io::stderr().lock());
            let _ = held.send(());
            loop {
                std::thread::park();
            }
        });
    let _ = wait.recv_timeout(WRITE_WAIT);
    Some(tty)
}

/// The terminal's (columns, rows). WASI has no way to ask it, so a guest
/// reads `COLUMNS` and `LINES` (`term/term_wasip1.go`).
pub fn size() -> Result<(u16, u16)> {
    terminal::size().context("terminal size")
}

/// What a process grant needs: the handoff for
/// [`Options::processes`](crate::Options) and the stdin it pauses, for
/// [`Options::stdin`](crate::Options).
pub struct ProcessGrant {
    pub processes: Arc<dyn Handoff>,
    pub stdin: AsyncStdinStream,
}

/// Why [`process_grant`] refuses on this platform.
#[derive(Debug)]
pub struct HandoffUnsupported;

impl std::fmt::Display for HandoffUnsupported {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(
            "running programs is not supported on Windows: the terminal cannot be \
             handed to a child there (no pausable stdin reader)",
        )
    }
}

impl std::error::Error for HandoffUnsupported {}

/// Starts the pausable stdin reader and the handoff that pauses it. On
/// Windows there is no such reader, so a grant is refused there.
#[cfg(unix)]
pub fn process_grant() -> Result<ProcessGrant, HandoffUnsupported> {
    let (input, stdin) = crate::tty::start();
    Ok(ProcessGrant {
        processes: Arc::new(TerminalHandoff { input }),
        stdin,
    })
}

/// Starts the pausable stdin reader and the handoff that pauses it. On
/// Windows there is no such reader, so a grant is refused there.
#[cfg(not(unix))]
pub fn process_grant() -> Result<ProcessGrant, HandoffUnsupported> {
    Err(HandoffUnsupported)
}

/// Gives the terminal to a child: stop reading it and leave raw mode; then
/// take it back.
#[cfg(unix)]
struct TerminalHandoff {
    input: crate::tty::Input,
}

#[cfg(unix)]
impl Handoff for TerminalHandoff {
    fn before(&self) {
        CHILD_HAS_TERMINAL.store(true, Ordering::SeqCst);
        self.input.pause();
        let _ = terminal::disable_raw_mode();
    }

    fn after(&self) {
        let _ = terminal::enable_raw_mode();
        self.input.resume();
        CHILD_HAS_TERMINAL.store(false, Ordering::SeqCst);
    }
}
