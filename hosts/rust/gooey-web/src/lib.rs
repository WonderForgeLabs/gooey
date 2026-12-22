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
}

/// Runs the process's one event loop. After a pick, `on_pick` runs on the
/// main thread: Ok(true) opens the window in this loop, Ok(false) ends it
/// (the caller launched a console). The window runs `play` on its own
/// thread with a View wired to the page. Returns the exit code: the
/// player's, 0 after a console launch, 1 on a cancel.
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
