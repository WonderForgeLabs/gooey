//! The Web engine's window and the engine picker, in one webview (`wry`
//! on `tao`), on the process's one event loop. The page is `hosts/web`'s;
//! the window draws the running app's `gooey.view.v0` tree and sends its
//! input back (`docs/specs/2026-12-21-gooey-web-engine.md`, Surfaces 2
//! to 4).

use std::path::{Path, PathBuf};
use std::sync::Arc;

use gooey_host::View;
use wasmtime::{Result, bail};

#[cfg(any(
    target_os = "linux",
    target_os = "dragonfly",
    target_os = "freebsd",
    target_os = "netbsd",
    target_os = "openbsd",
))]
mod display;
mod ipc;
mod machine;
#[cfg(target_os = "macos")]
mod menu;
mod page;
mod script;
mod usage;
mod view;
mod window;
pub use usage::Usage;

/// What the event loop shows.
pub struct Gui {
    /// The page (GOOEY_WEB_PAGE).
    pub page: Page,
    /// The document, an absolute path (`gooey` makes it so). None waits for
    /// the OS to hand one over (macOS only: tao's Event::Opened).
    pub file: Option<PathBuf>,
    /// Some: show the picker with these engines (never empty) first.
    pub picker: Option<Vec<Engine>>,
    /// Some: no picker; act as if this was picked once the file is known
    /// (the remembered engine). Beats `picker`. With neither, the app
    /// window opens at once.
    pub preset: Option<Pick>,
}

/// The page, and what of it may run.
#[derive(Clone, Copy, Debug)]
pub struct Page {
    /// Its HTML.
    pub html: &'static str,
    /// The `script-src` sources of the policy it is served with: the hash of
    /// each of its scripts (`'sha256-…'`), so that no other runs.
    pub script_src: &'static str,
}

/// Runs the process's one event loop (spec Surface 4, `gooey-web`).
///
/// Before anything shows: `file: None` off macOS, or an empty `picker`, is
/// an `Err` at once; no display is an `Err` carrying [`Usage`]. There is one
/// window; it opens when the first stage that shows something starts, and
/// later stages reuse it.
///
/// On macOS, every document of every `Event::Opened` that is not this
/// run's own document starts `current_exe() --picker <file>` as a new
/// process, in every stage, the no-document error included. With
/// `file: None`, the first document of the first `Opened` is the run's
/// own; no document within five seconds is shown with
/// `window.gooey.error`, and closing the window returns an `Err` carrying
/// [`Usage`].
///
/// With a picker, a pick of an offered engine calls `on_pick(file, &pick)`
/// on the main thread; a cancel, or closing the picker, returns `Ok(1)`.
/// With a preset, `on_pick(file, &preset)` runs as soon as the file is
/// known, and no window shows unless it returns `Ok(true)` or `Err` (or the
/// wait for the document runs out). `Ok(true)` turns the window into the
/// app window; `Ok(false)` ends the loop and `run` returns `Ok(0)` (the
/// caller started a console). An `Err` is shown with `window.gooey.error`,
/// and closing the window returns that `Err`.
///
/// Before the app window runs the document, `ask(file)`, on a thread of its
/// own, says what the document wants of this computer; the page shows
/// "Loading…" meanwhile. `Ok(None)` runs it. `Ok(Some(ask))`
/// shows the question with `window.gooey.ask`, before anything of the
/// document runs: an "Allow" calls `ask.allow` and runs it; a "Don't
/// allow", or closing the window, returns `Ok(1)`. An `Err` is shown with
/// `window.gooey.error`, and closing the window returns `Ok(1)`.
///
/// The app window runs `play(file, view)` on its own thread. `play`
/// returns `Ok(code)` only for a run that ended normally. Every `Err` from
/// `play` is shown with `window.gooey.error`, whenever it comes, and
/// closing the window then returns `Ok(1)`; an `Ok(code)` while the window
/// is open closes it and returns `Ok(code)`. Closing the app window sends
/// `{"close":{}}` and waits up to two seconds for `play`: `Ok(code)`
/// returns `Ok(code)`, an `Err` returns `Ok(1)`. Past that `run` returns
/// `Ok(0)` and leaves the player's thread running.
///
/// After any `run` that may have opened a window, the caller flushes its
/// output and ends the process without exit handlers (`libc::_exit` on
/// Linux and macOS, `TerminateProcess` on Windows): libc `exit()` runs
/// native exit handlers that can wait on threads the stopped loop left
/// behind (spec Surface 4, "Ending the process after `run`").
///
/// `run` writes no `play` error to stderr; the caller prints only an `Err`
/// that `run` returns.
pub fn run(
    gui: Gui,
    on_pick: impl FnMut(&Path, &Pick) -> Result<bool> + 'static,
    ask: impl Fn(&Path) -> Result<Option<Ask>> + Send + 'static,
    play: impl Fn(&Path, Arc<dyn View>) -> Result<i32> + Send + Sync + 'static,
) -> Result<i32> {
    if gui.file.is_none() && !cfg!(target_os = "macos") {
        bail!("no document: only macOS hands one over after the start");
    }
    if gui.picker.as_ref().is_some_and(Vec::is_empty) {
        bail!("the picker has no engine to offer");
    }
    window::run(gui, on_pick, ask, play)
}

/// What a document asks for, before it runs. The caller words it: nothing
/// in it is the document's own markup.
pub struct Ask {
    /// The document's name.
    pub file: String,
    /// What it wants to do, one thing each, after "It wants to".
    pub lines: Vec<String>,
    /// Called once, on the main thread, when the person allows it.
    pub allow: Box<dyn FnOnce() + Send>,
}

/// An engine the picker offers.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Engine {
    /// The document in a terminal.
    Console,
    /// The document in this crate's window.
    Web,
}

/// The picker's answer.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Pick {
    pub engine: Engine,
    /// Remember the engine, so the picker does not ask again.
    pub always: bool,
}
