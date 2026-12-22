//! The Web engine's window and the engine picker, in one webview (`wry`
//! on `tao`), on the process's one event loop. The page is `hosts/web`'s;
//! the window draws the running app's `gooey.view.v0` tree and sends its
//! input back (`docs/specs/2026-12-21-gooey-web-engine.md`, Surfaces 2
//! to 4).
//!
//! [`run`] returns an error "not built yet" until the window is.

use std::path::{Path, PathBuf};
use std::sync::Arc;

use gooey_host::View;
use wasmtime::{Result, bail};

mod usage;
pub use usage::Usage;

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
    /// Some: skip the picker and act as if this was picked, once the file
    /// is known (the remembered engine; on macOS the file arrives as an
    /// event).
    pub preset: Option<Pick>,
}

/// Runs the process's one event loop (spec Surface 4).
///
/// With a picker, a pick calls `on_pick(file, &pick)` on the main thread;
/// with a preset, `on_pick(file, &preset)` runs as soon as the file is
/// known. `Ok(true)` turns the same window into the app window; `Ok(false)`
/// ends the loop and `run` returns 0 (the caller started a console). A
/// cancel, or closing the picker, returns 1. An `Err` from `on_pick` is
/// shown in the window, and closing it returns that `Err`.
///
/// The app window runs `play(file, view)` on its own thread. A `play` error
/// before the first tree is shown in the window, and closing it returns 1;
/// otherwise `run` returns `play`'s exit code. Closing the app window sends
/// `{"close":{}}` and waits up to two seconds for `play`; past that `run`
/// returns 0 and leaves the player's thread running, so the caller must end
/// the process without joining or dropping anything that waits on it.
///
/// No display, or no document within five seconds when `file` is None, is
/// an `Err` carrying [`Usage`].
pub fn run(
    gui: Gui,
    on_pick: impl FnMut(&Path, &Pick) -> Result<bool> + 'static,
    play: impl Fn(&Path, Arc<dyn View>) -> Result<i32> + Send + Sync + 'static,
) -> Result<i32> {
    let _ = (gui, on_pick, play);
    bail!("the Web engine's window and picker are not built yet")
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
