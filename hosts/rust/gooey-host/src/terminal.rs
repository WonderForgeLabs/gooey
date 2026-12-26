//! The terminal work WASI cannot do: raw mode, its size, the reset on the
//! way out, and the handoff to a child process.

use std::io::Write;
#[cfg(unix)]
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};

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
/// drops, on every way out of its scope, a panic included. On Windows it
/// also turns on virtual-terminal input and output, and the drop puts
/// both console modes back as they were before `enter`.
///
/// What this process prints while the app has the alternate screen is
/// erased with it. So after the reset the drop writes to stderr what
/// waited for it: the player's stderr
/// ([`then_show`](RawTerminal::then_show)), then the report of each panic
/// of this process, which the panic hook holds instead of printing. The
/// hook does not put the terminal back itself, because a panic does not
/// always end the run: tokio catches one in a task of its own, and the
/// app draws on. Where no drop runs, no report is shown: when the panic
/// aborts the process, and when a signal ends it
/// ([`restore_on_signal`]).
pub struct RawTerminal {
    player: Option<Tail>,
    #[cfg(windows)]
    modes: windows_vt::Modes,
}

impl RawTerminal {
    pub fn enter() -> Result<Self> {
        #[cfg(windows)]
        let modes = windows_vt::Modes::save();
        terminal::enable_raw_mode().context("raw mode")?;
        #[cfg(windows)]
        modes.enable_vt();
        hold_panics();
        Ok(RawTerminal {
            player: None,
            #[cfg(windows)]
            modes,
        })
    }

    /// Has the drop write what `player` kept ([`Tail::report`]) to this
    /// process's stderr, on a panic's way out too.
    pub fn then_show(mut self, player: Tail) -> Self {
        self.player = Some(player);
        self
    }
}

impl Drop for RawTerminal {
    fn drop(&mut self) {
        restore();
        // crossterm's disable_raw_mode sets back only the raw-mode bits.
        #[cfg(windows)]
        self.modes.restore();
        // A stderr that cannot be written loses the text; a panic here
        // would abort one that is already on its way out.
        let mut err = std::io::stderr();
        if let Some(player) = &self.player {
            let _ = err.write_all(player.report().as_bytes());
        }
        let panics = held_panics().take().unwrap_or_default();
        let _ = err.write_all(panics.as_bytes());
    }
}

/// The reports of the panics since a [`RawTerminal`] began, or `None`
/// while there is none: a panic then goes to the hook that was there
/// before.
static HELD_PANICS: Mutex<Option<String>> = Mutex::new(None);

fn held_panics() -> std::sync::MutexGuard<'static, Option<String>> {
    HELD_PANICS.lock().unwrap_or_else(|e| e.into_inner())
}

/// Holds the report of every panic from here to the [`RawTerminal`]'s
/// drop. The hook stays installed after that, since a panicking thread
/// may not change it. A stderr that is no terminal (`2>log`) has nothing
/// to wait for, and is written at once: a report held there would be lost
/// with a signal.
fn hold_panics() {
    use std::io::IsTerminal;
    if !std::io::stderr().is_terminal() {
        return;
    }
    static HOOK: std::sync::Once = std::sync::Once::new();
    HOOK.call_once(|| {
        let before = std::panic::take_hook();
        std::panic::set_hook(Box::new(move |info| {
            if held_panics().is_none() {
                return before(info);
            }
            // Built outside the lock, because a backtrace takes a while and
            // the drop that puts the terminal back waits for the lock.
            let report = panic_report(info);
            if let Some(text) = held_panics().as_mut() {
                return text.push_str(&report);
            }
            // The terminal was put back meanwhile.
            before(info);
        }));
    });
    *held_panics() = Some(String::new());
}

/// What the standard library's own hook prints of a panic. A panic's
/// message can quote a document or a guest, so its controls are escaped.
/// The backtrace is always the full one: the short form that
/// `RUST_BACKTRACE=1` gives there is the hook's own trimming, which
/// `std::backtrace` does not offer.
fn panic_report(info: &std::panic::PanicHookInfo<'_>) -> String {
    use std::backtrace::{Backtrace, BacktraceStatus};
    let thread = std::thread::current();
    let name = thread.name().unwrap_or("<unnamed>");
    let trace = Backtrace::capture();
    let trace = match trace.status() {
        BacktraceStatus::Captured => format!("stack backtrace:\n{trace}"),
        _ => "note: run with `RUST_BACKTRACE=1` to see a backtrace".into(),
    };
    crate::escape::lines(format!("\nthread '{name}' {info}\n{trace}\n"))
}

/// The reset and cooked mode: all that dropping a [`RawTerminal`] does to
/// the terminal on unix.
fn restore() {
    restore_to(&mut std::io::stdout());
}

/// The reset, written to `out`, and cooked mode.
fn restore_to(out: &mut impl Write) {
    let _ = out.write_all(RESET);
    let _ = out.flush();
    let _ = terminal::disable_raw_mode();
}

/// On SIGTERM, SIGHUP, SIGINT or SIGQUIT, does what dropping a [`RawTerminal`]
/// does and exits with 128 plus the signal's number, the code a shell
/// gives a process that a signal ended. Without it a signal ends the
/// process with no drop run, and the terminal stays raw, on the alternate
/// screen and in mouse mode. In raw mode ctrl+c and `ctrl+\` are keys, so
/// SIGINT and SIGQUIT come from `kill`. The programs that packs have running
/// are killed, as the drop of their host does. While a child holds the terminal
/// (`--allow-process`) those two do nothing here, as in `system(3)`: the
/// terminal sends them to every process in the foreground, and they were
/// meant for the child (#658). The wait is on a thread of its own, so a guest
/// that never returns still ends. The guest keeps running until the
/// exit, so the reset goes out only after [`take_terminal`] has taken the
/// terminal from it: nothing it writes, on stdout or stderr, can follow
/// the reset. The signal path prints nothing of its own.
#[cfg(unix)]
pub fn restore_on_signal() -> Result<()> {
    use signal_hook::consts::{SIGHUP, SIGINT, SIGQUIT, SIGTERM};
    // Read when the signal arrives, not when the thread wakes: by then the
    // child can have ended and given the terminal back. Registered before
    // `Signals`, so it has run when the thread is told.
    for signo in [SIGINT, SIGQUIT] {
        // SAFETY: the action only touches atomics.
        unsafe {
            signal_hook::low_level::register(signo, || {
                if !CHILD_HAS_TERMINAL.load(Ordering::SeqCst) {
                    INTERRUPTED.store(true, Ordering::SeqCst);
                }
            })
        }
        .context("signals")?;
    }
    let mut signals = signal_hook::iterator::Signals::new([SIGTERM, SIGHUP, SIGINT, SIGQUIT])
        .context("signals")?;
    std::thread::Builder::new()
        .name("gooey-signals".into())
        .spawn(move || {
            let ends = |&signo: &i32| {
                !matches!(signo, SIGINT | SIGQUIT) || INTERRUPTED.load(Ordering::SeqCst)
            };
            if let Some(signo) = signals.forever().find(ends) {
                // Before the terminal, whose writes wait while its output is
                // stopped (ctrl+s).
                crate::commands::close_all();
                match take_terminal() {
                    Some(mut tty) => restore_to(&mut tty),
                    None => restore(),
                }
                crate::commands::close_all();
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

/// A SIGINT or SIGQUIT arrived while no child had the terminal.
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

/// A stdin that never yields a byte and never ends, for a player whose
/// input arrives through a [`View`](crate::View) instead of a terminal.
/// An inherited stdin is wrong there: from a desktop launch it is at end
/// of file, which ends the App, and from a shell it takes the shell's keys.
pub fn no_input() -> AsyncStdinStream {
    AsyncStdinStream::new(NoInput)
}

/// A stdout that takes every write and keeps none, for a player that
/// draws to a [`View`](crate::View) instead of a terminal: its App still
/// draws cells, and a fixed buffer such as a memory pipe fills with
/// redraws and then fails the guest's writes.
pub fn no_output() -> Box<dyn wasmtime_wasi::cli::StdoutStream + Sync> {
    Box::new(wasmtime_wasi::p2::pipe::SinkOutputStream)
}

/// A stderr for a player whose errors the user reads somewhere else (the
/// Web engine's window): every write goes to this process's stderr, its
/// controls escaped as it arrives, the line feed kept
/// ([`escape::Lines`](crate::escape::Lines)), and the last `limit`
/// bytes, as the player wrote them, are kept in the [`Tail`].
pub fn stderr_with_tail(limit: usize) -> (Box<dyn wasmtime_wasi::cli::StdoutStream + Sync>, Tail) {
    tee_with_tail(
        limit,
        escaping(|text| {
            // A stderr that cannot be written (a freed console) loses the
            // text; the tail still keeps the bytes.
            let _ = std::io::stderr().write_all(text);
        }),
    )
}

/// A stderr for a player that writes to this process's stderr
/// (`gooey --check`): [`stderr_with_tail`]'s forwarding, with no tail.
pub fn escaped_stderr() -> Box<dyn wasmtime_wasi::cli::StdoutStream + Sync> {
    stderr_with_tail(0).0
}

/// A stderr for a player that draws in this process's terminal, where
/// nothing it writes can be shown until the terminal is restored
/// ([`RawTerminal::then_show`]): every write is taken, and the last
/// `limit` bytes are kept in the [`Tail`]. What comes last (a load error,
/// a Go panic and its stack) is what the user needs.
pub fn held_stderr(limit: usize) -> (Box<dyn wasmtime_wasi::cli::StdoutStream + Sync>, Tail) {
    tee_with_tail(limit, |_| {})
}

/// `forward` behind [`escape::Lines`](crate::escape::Lines): a guest's
/// stderr is line-oriented, so the line feed stays the line break and
/// every other control is escaped. A UTF-8 sequence split between two
/// writes is held back until the rest arrives; what is still held when
/// the stream drops goes out then, escaped.
fn escaping(forward: impl Fn(&[u8]) + Send + Sync + 'static) -> impl Fn(&[u8]) + Send + Sync {
    let escaped = Escaped {
        lines: std::sync::Mutex::new(crate::escape::Lines::default()),
        forward,
    };
    move |bytes| escaped.write(bytes)
}

/// [`escaping`]'s state: the stream's escaper and where its text goes.
struct Escaped<F: Fn(&[u8])> {
    lines: std::sync::Mutex<crate::escape::Lines>,
    forward: F,
}

impl<F: Fn(&[u8])> Escaped<F> {
    /// Escapes and sends `bytes` with the lock held, so two writers'
    /// text goes out in the order the escaper took it.
    fn write(&self, bytes: &[u8]) {
        let mut lines = self.lines.lock().unwrap_or_else(|e| e.into_inner());
        let text = lines.push(bytes);
        if !text.is_empty() {
            (self.forward)(text.as_bytes());
        }
    }
}

impl<F: Fn(&[u8])> Drop for Escaped<F> {
    fn drop(&mut self) {
        let rest = self
            .lines
            .get_mut()
            .unwrap_or_else(|e| e.into_inner())
            .finish();
        if !rest.is_empty() {
            (self.forward)(rest.as_bytes());
        }
    }
}

/// [`stderr_with_tail`] with the forwarding write given.
fn tee_with_tail(
    limit: usize,
    forward: impl Fn(&[u8]) + Send + Sync + 'static,
) -> (Box<dyn wasmtime_wasi::cli::StdoutStream + Sync>, Tail) {
    let tail = Tail {
        limit,
        kept: Arc::default(),
    };
    let out = TeeTail {
        forward: Arc::new(forward),
        tail: tail.clone(),
    };
    (Box::new(out), tail)
}

/// The last bytes a [`stderr_with_tail`] or [`held_stderr`] stream was
/// given; a clone reads the same bytes.
#[derive(Clone)]
pub struct Tail {
    limit: usize,
    kept: Arc<Mutex<Kept>>,
}

#[derive(Default)]
struct Kept {
    bytes: std::collections::VecDeque<u8>,
    /// How many bytes came before `bytes` and are gone.
    dropped: u64,
}

/// How far into the kept bytes [`Tail::report`] looks for the end of the
/// line that the drop cut. A longer line is shown from the cut on, rather
/// than lost.
const CUT_LINE: usize = 4 << 10;

impl Tail {
    /// The kept bytes, at most the limit, oldest first. They are the
    /// player's raw output; a caller that shows them decodes them lossily.
    pub fn contents(&self) -> Vec<u8> {
        self.kept().bytes.iter().copied().collect()
    }

    /// The kept bytes as text for a terminal, every control but the line
    /// feed escaped ([`escape::lines`](crate::escape::lines)). When
    /// earlier bytes were dropped, a line that says how many comes first,
    /// and the text starts at a whole line, or at a whole character when
    /// the cut line is longer than [`CUT_LINE`]. The escapes are written
    /// after the cut, so it splits none.
    pub fn report(&self) -> String {
        let (bytes, dropped) = {
            let mut kept = self.kept();
            let dropped = kept.dropped;
            (kept.bytes.make_contiguous().to_vec(), dropped)
        };
        if dropped == 0 {
            return crate::escape::lines(bytes);
        }
        let start = whole_from(&bytes);
        format!(
            "gooey: the first {} bytes of the player's stderr were dropped\n{}",
            dropped + start as u64,
            crate::escape::lines(&bytes[start..])
        )
    }

    fn kept(&self) -> std::sync::MutexGuard<'_, Kept> {
        self.kept.lock().unwrap_or_else(|e| e.into_inner())
    }

    fn push(&self, new: &[u8]) {
        let skip = new.len().saturating_sub(self.limit);
        let new = &new[skip..];
        let mut kept = self.kept();
        let over = (kept.bytes.len() + new.len()).saturating_sub(self.limit);
        kept.bytes.drain(..over);
        kept.bytes.extend(new);
        kept.dropped += (skip + over) as u64;
    }
}

/// Where the first whole line of `bytes` starts, when text was cut off
/// before them; with no line end in reach, or nothing after it, where the
/// first whole character does.
fn whole_from(bytes: &[u8]) -> usize {
    let reach = &bytes[..bytes.len().min(CUT_LINE)];
    match reach.iter().position(|&b| b == b'\n') {
        Some(lf) if lf + 1 < bytes.len() => lf + 1,
        // A character has at most three continuation bytes.
        _ => bytes
            .iter()
            .take(3)
            .take_while(|&&b| b & 0xc0 == 0x80)
            .count(),
    }
}

/// Where a [`TeeTail`] sends each write as it arrives.
type Forward = Arc<dyn Fn(&[u8]) + Send + Sync>;

#[derive(Clone)]
struct TeeTail {
    forward: Forward,
    tail: Tail,
}

impl wasmtime_wasi::cli::IsTerminal for TeeTail {
    fn is_terminal(&self) -> bool {
        false
    }
}

impl wasmtime_wasi::cli::StdoutStream for TeeTail {
    fn async_stream(&self) -> Box<dyn tokio::io::AsyncWrite + Send + Sync> {
        Box::new(self.clone())
    }
}

impl tokio::io::AsyncWrite for TeeTail {
    fn poll_write(
        self: std::pin::Pin<&mut Self>,
        _: &mut std::task::Context<'_>,
        buf: &[u8],
    ) -> std::task::Poll<std::io::Result<usize>> {
        (self.forward)(buf);
        self.tail.push(buf);
        std::task::Poll::Ready(Ok(buf.len()))
    }

    fn poll_flush(
        self: std::pin::Pin<&mut Self>,
        _: &mut std::task::Context<'_>,
    ) -> std::task::Poll<std::io::Result<()>> {
        std::task::Poll::Ready(Ok(()))
    }

    fn poll_shutdown(
        self: std::pin::Pin<&mut Self>,
        _: &mut std::task::Context<'_>,
    ) -> std::task::Poll<std::io::Result<()>> {
        std::task::Poll::Ready(Ok(()))
    }
}

struct NoInput;

impl tokio::io::AsyncRead for NoInput {
    fn poll_read(
        self: std::pin::Pin<&mut Self>,
        _: &mut std::task::Context<'_>,
        _: &mut tokio::io::ReadBuf<'_>,
    ) -> std::task::Poll<std::io::Result<()>> {
        // Never woken: nothing will ever arrive.
        std::task::Poll::Pending
    }
}

/// The variables besides `TERM` that `term/color.go` `colorDepthFrom`
/// reads to choose a colour depth, split by what the guest needs of each.
/// A guest sees only the environment its host passes, so without them a
/// 24-bit terminal draws in 256 colours. The test
/// `color_env_names_every_variable_color_go_reads` keeps the two lists
/// together covering that file.
///
/// Variables whose value is the capability: `color.go` compares the value
/// (`COLORTERM` to truecolor or 24bit, `TERM_PROGRAM` to a terminal name,
/// `LC_TERMINAL` to iTerm2, `VTE_VERSION` to a number). The value names a
/// terminal or a version, never a path or an identifier.
pub const VALUE_ENV: &[&str] = &["COLORTERM", "TERM_PROGRAM", "LC_TERMINAL", "VTE_VERSION"];

/// Variables whose presence is the capability: `color.go` only checks that
/// each is not empty. Their values are paths, sockets or identifiers (the
/// user's runtime directory, an install path under `$HOME`, a session
/// GUID), so the guest gets `"1"`, never the host's value.
pub const PRESENCE_ENV: &[&str] = &[
    "WT_SESSION",
    "KITTY_WINDOW_ID",
    "ALACRITTY_SOCKET",
    "ALACRITTY_WINDOW_ID",
    "KONSOLE_VERSION",
    "WEZTERM_EXECUTABLE",
    "GHOSTTY_RESOURCES_DIR",
];

/// What the guest's environment gets for the colour variables that `get`
/// finds: [`VALUE_ENV`] with their values, then [`PRESENCE_ENV`] as `"1"`.
/// A variable that is set but empty is not forwarded: `color.go` treats it
/// as absent.
pub fn color_env(get: impl Fn(&str) -> Option<String>) -> Vec<(String, String)> {
    let values = VALUE_ENV
        .iter()
        .filter_map(|k| get(k).map(|v| (k.to_string(), v)));
    let presence = PRESENCE_ENV
        .iter()
        .filter(|k| get(k).is_some_and(|v| !v.is_empty()))
        .map(|k| (k.to_string(), "1".to_string()));
    values.chain(presence).collect()
}

/// How long [`probe`] waits for the terminal to answer. One that answers
/// does so at once; one that never does costs this once.
const PROBE_WAIT: std::time::Duration = std::time::Duration::from_millis(500);

/// The questions: the cell's size in pixels (XTWINOPS 16), the capability
/// names for 24-bit color (XTGETTCAP), the terminal's name (XTVERSION),
/// and the device attributes (DA1), which every terminal answers, so its
/// reply ends the wait. They are the questions of `term/term.go` `Detect`. The kitty
/// graphics question comes first and only on unix: no Windows terminal
/// draws that protocol, and an old console prints what it does not know.
#[cfg(unix)]
const PROBE: &[u8] =
    b"\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\\x1b[16t\x1bP+q524742;5463\x1b\\\x1b[>q\x1b[c";
#[cfg(windows)]
const PROBE: &[u8] = b"\x1b[16t\x1bP+q524742;5463\x1b\\\x1b[>q\x1b[c";

/// Asks the terminal what it draws, and puts the answer into the player's
/// `env` as the variables `term/term_wasip1.go` reads: the player cannot ask itself,
/// because WASI gives it no read with a deadline. `GOOEY_GRAPHICS` is
/// `kitty` or `sixel`, `GOOEY_CELL` the cell in pixels as `WxH`, and
/// `COLORTERM` is `truecolor` when the terminal says so. Call it in raw
/// mode, before the player reads its stdin. Keys pressed meanwhile are
/// lost.
pub fn probe(env: &mut Vec<(String, String)>) {
    let mut out = std::io::stdout();
    if out.write_all(PROBE).and_then(|()| out.flush()).is_err() {
        return;
    }
    let until = std::time::Instant::now() + PROBE_WAIT;
    let mut reply = Vec::new();
    while !answered(&reply) && read_until(until, &mut reply) {}
    #[allow(unused_mut)]
    let mut answer = probe_env(&String::from_utf8_lossy(&reply));
    // A Windows console that takes virtual-terminal output draws 24-bit
    // color, and says so nowhere.
    #[cfg(windows)]
    if windows_vt::draws_vt() {
        answer.push(("COLORTERM".into(), "truecolor".into()));
    }
    replace(env, answer);
}

/// Sets each variable of `new` in `env`, once: Go reads the first of two
/// entries of one name, which would be the user's and not the answer.
fn replace(env: &mut Vec<(String, String)>, new: Vec<(String, String)>) {
    for (k, v) in new {
        env.retain(|(old, _)| *old != k);
        env.push((k, v));
    }
}

/// Whether `reply` holds a whole DA1 answer: `ESC [ ?`, numbers, `c`.
fn answered(reply: &[u8]) -> bool {
    device_attributes(&String::from_utf8_lossy(reply)).is_some()
}

/// The numbers of the DA1 answer in `reply`.
fn device_attributes(reply: &str) -> Option<Vec<&str>> {
    reply.split("\x1b[?").skip(1).find_map(|rest| {
        let (body, _) = rest.split_once('c')?;
        body.bytes()
            .all(|b| b.is_ascii_digit() || b == b';')
            .then(|| body.split(';').collect())
    })
}

/// The variables for the terminal's `reply` to [`PROBE`].
fn probe_env(reply: &str) -> Vec<(String, String)> {
    let mut env = Vec::new();
    if reply.contains("\x1b_G") && reply.contains("i=31") {
        env.push(("GOOEY_GRAPHICS".into(), "kitty".into()));
    } else if !reply.contains("\x1bP>|tmux")
        && device_attributes(reply).is_some_and(|a| a.contains(&"4"))
    {
        // tmux answers 4 whatever the terminal it is in can draw
        // (term/term.go, sixelFrom).
        env.push(("GOOEY_GRAPHICS".into(), "sixel".into()));
    }
    // CSI 6 ; height ; width t
    let cell = reply.split("\x1b[6;").nth(1).and_then(|rest| {
        let (h, w) = rest.split_once('t')?.0.split_once(';')?;
        Some((w.parse::<u16>().ok()?, h.parse::<u16>().ok()?))
    });
    if let Some((w, h)) = cell.filter(|&(w, h)| w > 0 && h > 0) {
        env.push(("GOOEY_CELL".into(), format!("{w}x{h}")));
    }
    let upper = reply.to_ascii_uppercase();
    if upper.contains("\x1bP1+R524742") || upper.contains("\x1bP1+R5463") {
        env.push(("COLORTERM".into(), "truecolor".into()));
    }
    env
}

/// Reads what is waiting on stdin into `reply`, waiting for it until
/// `until`. False when nothing came.
#[cfg(unix)]
fn read_until(until: std::time::Instant, reply: &mut Vec<u8>) -> bool {
    let left = until.saturating_duration_since(std::time::Instant::now());
    let mut poll = libc::pollfd {
        fd: libc::STDIN_FILENO,
        events: libc::POLLIN,
        revents: 0,
    };
    // SAFETY: one pollfd, on this process's stdin.
    if left.is_zero() || unsafe { libc::poll(&mut poll, 1, left.as_millis() as i32 + 1) } <= 0 {
        return false;
    }
    let mut buf = [0u8; 256];
    // SAFETY: reads into buf, at most its length; poll says it will not wait.
    let n = unsafe { libc::read(libc::STDIN_FILENO, buf.as_mut_ptr().cast(), buf.len()) };
    if n <= 0 {
        return false;
    }
    reply.extend_from_slice(&buf[..n as usize]);
    true
}

/// As on unix, from the console's input records: a read of the console
/// waits for a key even when only a mouse or focus record is there.
#[cfg(windows)]
fn read_until(until: std::time::Instant, reply: &mut Vec<u8>) -> bool {
    loop {
        if let Some(unit) = windows_vt::next_key() {
            if let Some(c) = char::from_u32(unit.into()) {
                reply.extend_from_slice(c.encode_utf8(&mut [0; 4]).as_bytes());
            }
            return true;
        }
        if std::time::Instant::now() >= until {
            return false;
        }
        std::thread::sleep(std::time::Duration::from_millis(2));
    }
}

/// What a process grant needs: the handoff for
/// [`PlayerOptions::processes`](crate::PlayerOptions) and the stdin it
/// pauses, for [`PlayerOptions::stdin`](crate::PlayerOptions).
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

/// Whether [`process_grant`] works here, without starting anything.
pub fn can_grant_processes() -> Result<(), HandoffUnsupported> {
    if cfg!(unix) {
        Ok(())
    } else {
        Err(HandoffUnsupported)
    }
}

/// Starts the pausable stdin reader and the handoff that pauses it. On
/// Windows there is no such reader, so a grant is refused there. After
/// [`probe`], whose answer the reader would take.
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
        fn GetNumberOfConsoleInputEvents(h: *mut core::ffi::c_void, n: *mut u32) -> i32;
        fn ReadConsoleInputW(
            h: *mut core::ffi::c_void,
            records: *mut Record,
            len: u32,
            read: *mut u32,
        ) -> i32;
    }

    /// `INPUT_RECORD` with its union read as a `KEY_EVENT_RECORD`, which
    /// is what `kind` 1 says it is, and which is as large as any member.
    #[repr(C)]
    #[derive(Default)]
    struct Record {
        kind: u16,
        down: i32,
        repeat: u16,
        key: u16,
        scan: u16,
        unit: u16,
        control: u32,
    }
    const _: () = assert!(size_of::<Record>() == 20);
    const KEY_EVENT: u16 = 1;

    /// The next character waiting in the console's input, or `None`.
    /// Records that are no character are dropped.
    pub fn next_key() -> Option<u16> {
        loop {
            let mut n = 0u32;
            let mut r = Record::default();
            // SAFETY: this process's standard input; n and r outlive the
            // calls, and one record is read only when one is waiting.
            let read = unsafe {
                let h = GetStdHandle(STD_INPUT_HANDLE);
                GetNumberOfConsoleInputEvents(h, &mut n) != 0
                    && n > 0
                    && ReadConsoleInputW(h, &mut r, 1, &mut n) != 0
                    && n == 1
            };
            if !read {
                return None;
            }
            if r.kind == KEY_EVENT && r.down != 0 && r.unit != 0 {
                return Some(r.unit);
            }
        }
    }

    /// Whether stdout is a console that takes escape sequences.
    pub fn draws_vt() -> bool {
        get(STD_OUTPUT_HANDLE).is_some_and(|m| m & ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0)
    }

    /// Each standard handle's console mode, or `None` when it is not a
    /// console.
    pub struct Modes([(u32, Option<u32>); 2]);

    fn get(std: u32) -> Option<u32> {
        let mut mode = 0u32;
        // SAFETY: a plain console call on this process's standard handle.
        (unsafe { GetConsoleMode(GetStdHandle(std), &mut mode) } != 0).then_some(mode)
    }

    fn set(std: u32, mode: u32) {
        // SAFETY: a plain console call on this process's standard handle.
        unsafe {
            SetConsoleMode(GetStdHandle(std), mode);
        }
    }

    impl Modes {
        pub fn save() -> Self {
            Modes([STD_INPUT_HANDLE, STD_OUTPUT_HANDLE].map(|std| (std, get(std))))
        }

        /// Turns virtual-terminal input and processing on, over whatever
        /// mode the console has now.
        pub fn enable_vt(&self) {
            for (std, flag) in [
                (STD_INPUT_HANDLE, ENABLE_VIRTUAL_TERMINAL_INPUT),
                (STD_OUTPUT_HANDLE, ENABLE_VIRTUAL_TERMINAL_PROCESSING),
            ] {
                if let Some(mode) = get(std) {
                    set(std, mode | flag);
                }
            }
        }

        /// Sets each console's mode back to the saved one.
        pub fn restore(&self) {
            for (std, mode) in self.0 {
                if let Some(mode) = mode {
                    set(std, mode);
                }
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_terminals_answer_becomes_the_players_variables() {
        let env = |reply: &str| -> Vec<String> {
            probe_env(reply)
                .into_iter()
                .map(|(k, v)| format!("{k}={v}"))
                .collect()
        };
        // Windows Terminal 1.22, then an old console, then kitty.
        assert_eq!(
            env("\x1b[6;20;10t\x1b[?61;4;6;7;14;21;22;23;24;28;32;42c"),
            ["GOOEY_GRAPHICS=sixel", "GOOEY_CELL=10x20"]
        );
        assert!(env("\x1b[?1;0c").is_empty());
        assert_eq!(
            env("\x1b_Gi=31;OK\x1b\\\x1b[6;36;17t\x1bP1+r524742=38\x1b\\\x1b[?62;c"),
            [
                "GOOEY_GRAPHICS=kitty",
                "GOOEY_CELL=17x36",
                "COLORTERM=truecolor"
            ]
        );
        // 14 and 24 are not 4, and a refusal is not a yes.
        assert!(env("\x1bP0+r524742\x1b\\\x1b[?61;14;24c").is_empty());
        assert!(env("\x1bP>|tmux 3.4\x1b\\\x1b[?1;2;4c").is_empty());
        assert!(env("").is_empty());
        // The terminal's answer takes the place of the user's own value.
        let mut all = color_env(|k| (k == "COLORTERM").then(|| "yes".into()));
        let answer = probe_env("\x1bP1+r524742=38\x1b\\");
        replace(&mut all, answer.clone());
        replace(&mut all, answer.clone());
        assert_eq!(all, answer);
        assert!(!answered(b"\x1b[?61;4"));
        assert!(answered(b"q\x1b[?61;4c"));
    }

    #[test]
    fn no_output_is_a_sink_not_a_terminal() {
        let out = no_output();
        assert!(!out.is_terminal());
        // A sink always has room; a memory pipe reports its remaining capacity.
        assert!(out.p2_stream().check_write().unwrap() > 0);
    }

    /// Writes `bytes` through `out`'s async stream, as the guest's
    /// writes arrive.
    fn write_through(out: &dyn wasmtime_wasi::cli::StdoutStream, bytes: &[u8]) {
        let mut w = std::pin::Pin::from(out.async_stream());
        let mut cx = std::task::Context::from_waker(std::task::Waker::noop());
        match w.as_mut().poll_write(&mut cx, bytes) {
            std::task::Poll::Ready(Ok(n)) => assert_eq!(n, bytes.len()),
            other => panic!("the write did not complete: {other:?}"),
        }
    }

    #[test]
    fn stderr_with_tail_forwards_every_byte() {
        let seen = Arc::new(std::sync::Mutex::new(Vec::new()));
        let sink = seen.clone();
        let (out, tail) = tee_with_tail(4, move |b| sink.lock().unwrap().extend_from_slice(b));
        assert!(!out.is_terminal());
        write_through(&*out, b"load ");
        write_through(&*out, b"failed\n");
        assert_eq!(seen.lock().unwrap().as_slice(), b"load failed\n");
        assert_eq!(tail.contents(), b"led\n");
    }

    #[test]
    fn stderr_with_tail_escapes_what_it_forwards_and_keeps_the_bytes() {
        let seen = Arc::new(std::sync::Mutex::new(Vec::new()));
        let sink = seen.clone();
        let (out, tail) = tee_with_tail(
            64,
            escaping(move |b| sink.lock().unwrap().extend_from_slice(b)),
        );
        // ESC, CR, BEL, U+009B split between two writes, an invalid byte.
        write_through(&*out, b"gooey: \x1b]0;pwn\x07 a\rb\xc2");
        write_through(&*out, b"\x9b2J \xff\nnext \xe6");
        assert_eq!(
            String::from_utf8(seen.lock().unwrap().clone()).unwrap(),
            "gooey: \\x1b]0;pwn\\x07 a\\x0db\\u009b2J \\xff\nnext "
        );
        assert_eq!(
            tail.contents(),
            b"gooey: \x1b]0;pwn\x07 a\rb\xc2\x9b2J \xff\nnext \xe6"
        );
        // The stream's end lets go of the sequence it cut off.
        drop(out);
        assert!(seen.lock().unwrap().ends_with(b"next \\xe6"));
    }

    #[test]
    fn stderr_with_tail_keeps_only_the_last_bytes() {
        let (out, tail) = tee_with_tail(10, |_| {});
        assert!(tail.contents().is_empty());
        write_through(&*out, b"abc");
        assert_eq!(tail.contents(), b"abc");
        // Writes larger than the limit, many of them: only the last ten
        // bytes of all of it are kept, and a clone reads the same.
        for i in 0..100u8 {
            write_through(&*out, &[b'a' + i % 26; 25]);
        }
        write_through(&*out, b"0123456");
        assert_eq!(tail.clone().contents(), b"vvv0123456");
        // One write larger than the limit keeps its own end.
        write_through(&*out, b"................the end");
        assert_eq!(tail.contents(), b"...the end");
    }

    /// A guest that writes more than is kept is never refused, and what
    /// it wrote last is what is shown, after a line that says how much is
    /// missing.
    #[test]
    fn held_stderr_reports_the_end_and_what_was_dropped() {
        let (out, tail) = held_stderr(40);
        write_through(&*out, b"loading\x1b[2J\n");
        assert_eq!(tail.report(), "loading\\x1b[2J\n", "nothing was dropped");
        for i in 0..100 {
            write_through(&*out, format!("line {i}\n").as_bytes());
        }
        write_through(&*out, b"panic: \x1b[31mboom\n");
        // 12 + 10 * 7 + 90 * 8 + 17 bytes, of which 40 are kept: the end
        // of line 97, lines 98 and 99, and the panic.
        assert_eq!(
            tail.report(),
            "gooey: the first 786 bytes of the player's stderr were dropped\n\
             line 98\nline 99\npanic: \\x1b[31mboom\n"
        );
    }

    /// The cut never shows part of a character: 日 is three bytes, and
    /// wherever the limit falls in it, its rest goes too, and is counted.
    #[test]
    fn a_report_starts_at_a_whole_character() {
        for (limit, kept) in [(5, 1), (6, 2), (7, 2), (8, 2), (9, 3)] {
            let (out, tail) = held_stderr(limit);
            write_through(&*out, "日".repeat(10).as_bytes());
            let dropped = 30 - 3 * kept;
            let text = "日".repeat(kept);
            assert_eq!(
                tail.report(),
                format!(
                    "gooey: the first {dropped} bytes of the player's stderr were dropped\n{text}"
                ),
                "{limit}"
            );
        }
        // A line end with nothing after it is no place to start.
        let (out, tail) = held_stderr(4);
        write_through(&*out, b"0123456\n");
        assert!(tail.report().ends_with("dropped\n456\n"));
        // Nor is one far into the text.
        let (out, tail) = held_stderr(2 * CUT_LINE);
        write_through(&*out, "x".repeat(2 * CUT_LINE).as_bytes());
        write_through(&*out, b"yz\nend");
        assert!(tail.report().ends_with("xxyz\nend"));
    }

    #[test]
    fn no_input_never_yields_and_never_ends() {
        use tokio::io::AsyncRead;
        let mut buf = [0u8; 8];
        let mut read = tokio::io::ReadBuf::new(&mut buf);
        let mut cx = std::task::Context::from_waker(std::task::Waker::noop());
        let polled = std::pin::Pin::new(&mut NoInput).poll_read(&mut cx, &mut read);
        assert!(polled.is_pending());
        assert!(read.filled().is_empty());
    }

    #[test]
    fn color_env_names_every_variable_color_go_reads() {
        let src = include_str!(concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../../../term/color.go"
        ));
        // Every quoted upper-case name in color.go is a variable it reads,
        // but "TERM", which hosts pass on their own, and "RGB", a
        // capability name.
        let mut missing = Vec::new();
        for part in src.split('"').skip(1).step_by(2) {
            let is_name =
                part.len() > 1 && part.chars().all(|c| c.is_ascii_uppercase() || c == '_');
            if is_name
                && part != "TERM"
                && part != "RGB"
                && !VALUE_ENV.contains(&part)
                && !PRESENCE_ENV.contains(&part)
            {
                missing.push(part);
            }
        }
        assert!(
            missing.is_empty(),
            "VALUE_ENV and PRESENCE_ENV lack {missing:?}"
        );
    }

    #[test]
    fn color_env_never_forwards_an_identity_value() {
        let sentinel = "/run/user/1000/SENTINEL";
        let env = color_env(|_| Some(sentinel.to_string()));
        for k in PRESENCE_ENV {
            let (_, v) = env.iter().find(|(n, _)| n == k).expect("forwarded");
            assert!(!v.contains("SENTINEL"), "{k} forwards the host's value");
            assert!(
                env.contains(&(k.to_string(), "1".to_string())),
                "{k} is not forwarded as a presence marker"
            );
        }
    }

    #[test]
    fn color_env_forwards_capability_values() {
        let env = color_env(|k| match k {
            "COLORTERM" => Some("truecolor".into()),
            "TERM_PROGRAM" => Some("iTerm.app".into()),
            "LC_TERMINAL" => Some("iTerm2".into()),
            "VTE_VERSION" => Some("7600".into()),
            _ => None,
        });
        assert_eq!(env.len(), 4);
        assert!(env.contains(&("VTE_VERSION".to_string(), "7600".to_string())));
        assert!(env.contains(&("TERM_PROGRAM".to_string(), "iTerm.app".to_string())));
    }

    #[test]
    fn color_env_passes_only_what_is_set() {
        let env = color_env(|k| match k {
            "COLORTERM" => Some("truecolor".into()),
            "WT_SESSION" => Some("{guid}".into()),
            _ => None,
        });
        assert_eq!(
            env,
            vec![
                ("COLORTERM".to_string(), "truecolor".to_string()),
                ("WT_SESSION".to_string(), "1".to_string()),
            ]
        );
    }
}
