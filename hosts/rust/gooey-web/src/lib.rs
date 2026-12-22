//! The Web engine's window and the engine picker, in one webview (`wry`
//! on `tao`), on the process's one event loop. The page is `hosts/web`'s;
//! the window draws the running app's `gooey.view.v0` tree and sends its
//! input back (`docs/specs/2026-12-21-gooey-web-engine.md`, Surfaces 2
//! to 4).

use std::path::{Path, PathBuf};
use std::sync::Arc;

use gooey_host::View;
use wasmtime::Result;

#[cfg(any(
    target_os = "linux",
    target_os = "dragonfly",
    target_os = "freebsd",
    target_os = "netbsd",
    target_os = "openbsd",
))]
mod display;
mod ipc;
mod script;
mod view;
mod window;

/// What the event loop shows.
pub struct Gui {
    /// The page HTML (GOOEY_WEB_PAGE).
    pub page: &'static str,
    /// The document. None waits for the OS to hand one over (macOS: tao's
    /// Event::Opened).
    pub file: Option<PathBuf>,
    /// Some: show the picker with these engines first. None: open the
    /// window at once.
    pub picker: Option<Vec<Engine>>,
    /// Some: skip the picker and act as if this was picked, once the file is
    /// known (the remembered engine; on macOS the file arrives as an event).
    /// `picker` is ignored then.
    pub preset: Option<Pick>,
}

/// Runs the process's one event loop. After a pick, `on_pick` runs on the
/// main thread: Ok(true) opens the window in this loop, Ok(false) ends it
/// (the caller launched a console). The window runs `play` on its own
/// thread with a View wired to the page. Returns the exit code: the
/// player's, 0 after a console launch, 1 on a cancel.
///
/// Closing the window sends the player `{"close":{}}` and waits two
/// seconds for it at most; then `run` returns 0 and leaves the player's
/// thread to the process's exit. A `play` error stays on the page until
/// the window closes, and gives 1; it also goes to stderr. A closed
/// picker is a cancel.
///
/// An error is for the caller to report and exit 2 with: no desktop (it
/// names `--engine console`), no document within five seconds of a
/// `file: None` start, a window or webview that does not start, or
/// `on_pick`'s own error.
pub fn run(
    gui: Gui,
    on_pick: impl FnMut(&Path, &Pick) -> Result<bool> + 'static,
    play: impl Fn(&Path, Arc<dyn View>) -> Result<i32> + Send + Sync + 'static,
) -> Result<i32> {
    #[cfg(any(
        target_os = "linux",
        target_os = "dragonfly",
        target_os = "freebsd",
        target_os = "netbsd",
        target_os = "openbsd",
    ))]
    display::check(|name| std::env::var_os(name))?;
    window::run(gui, on_pick, play)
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
