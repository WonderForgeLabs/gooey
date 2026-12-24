//! Runs the player component (`hosts/player`): Gooey's core built by
//! componentize-go, exporting `wasi:cli/run` and importing
//! `gooey:host/net`, `gooey:host/packs`, `gooey:host/process`,
//! `gooey:host/terminal` and `gooey:host/view` (the world `player` in
//! `hosts/wit`).

use std::path::PathBuf;
use std::sync::Arc;

use wasmtime::component::{Component, HasSelf, Linker, ResourceTable};
use wasmtime::error::Context;
use wasmtime::{Engine, Result, Store};
use wasmtime_wasi::cli::{AsyncStdinStream, StdoutStream};
use wasmtime_wasi::{I32Exit, WasiCtx, WasiCtxBuilder, WasiCtxView, WasiView};

use crate::net::{NetHost, NetPolicy};
use crate::packs::{PackHost, PackPolicy};
use crate::player_config;
use crate::process::{Handoff, ProcessHost};
use crate::view::{View, ViewHost};
use gooey::host::terminal::Dimensions;

wasmtime::component::bindgen!({ path: "../../wit", world: "player" });

/// The thread the component runs on. In a sync store wasm runs on the
/// calling thread's stack, and exhausting that stack aborts the process
/// rather than trapping, so no `Drop` runs and the terminal stays raw.
/// This is room for `player_config::MAX_WASM_STACK` and the host calls below it.
const THREAD_STACK: usize = 16 << 20;

/// What the host gives the player. It sees these arguments and variables
/// and no others, and `dir` read-only as `/`.
pub struct PlayerOptions {
    /// The player's argv: `[player, "/<file>"]` runs a document,
    /// `[player, "--check", "/<file>"]` only loads it.
    pub args: Vec<String>,
    pub env: Vec<(String, String)>,
    /// Mapped to the player's `/`.
    pub dir: PathBuf,
    /// `Some` grants `gooey:host/process` ([`ProcessHost::processes`]).
    pub processes: Option<Arc<dyn Handoff>>,
    /// How to ask for the console's (columns, rows) now, which is what
    /// makes the app follow a resize ([`crate::terminal::size`] for a run in this
    /// process's terminal). `None`: `gooey:host/terminal` has no size, and
    /// the app keeps `COLUMNS` and `LINES` from `env`.
    pub console_size: Option<ConsoleSize>,
    /// What `gooey:host/packs` grants the document's WASM packages.
    pub packs: PackPolicy,
    /// What `gooey:host/net` lets the page's web requests reach.
    pub net: NetPolicy,
    /// `Some` attaches a view of the app to `gooey:host/view`
    /// ([`ViewHost::view`]). `None`, a console run: `attached` is false.
    pub view: Option<Arc<dyn View>>,
    /// The player's stdin. `None` inherits this process's.
    pub stdin: Option<AsyncStdinStream>,
    /// The player's stdout. `None` inherits this process's.
    pub stdout: Option<Box<dyn StdoutStream + Sync>>,
    /// The player's stderr. `None` inherits this process's.
    pub stderr: Option<Box<dyn StdoutStream + Sync>>,
}

/// Answers the console's (columns, rows), or `None` when it cannot.
pub type ConsoleSize = Box<dyn FnMut() -> Option<(u16, u16)> + Send>;

/// The state `gooey:host/terminal` needs.
struct TerminalHost(Option<ConsoleSize>);

impl gooey::host::terminal::Host for TerminalHost {
    fn size(&mut self) -> Option<Dimensions> {
        let (cols, rows) = self.0.as_mut()?()?;
        Some(Dimensions { cols, rows })
    }
}

/// The store's data: WASI's state and the `gooey:host` imports'.
struct PlayerState {
    ctx: WasiCtx,
    table: ResourceTable,
    packs: PackHost,
    net: NetHost,
    process: ProcessHost,
    terminal: TerminalHost,
    view: ViewHost,
}

impl WasiView for PlayerState {
    fn ctx(&mut self) -> WasiCtxView<'_> {
        WasiCtxView {
            ctx: &mut self.ctx,
            table: &mut self.table,
        }
    }
}

/// Compiles `component` (the player's bytes) and runs it on a thread of its
/// own. Returns its exit code. `opts` gives it the process grant, if any,
/// and its stdin, stdout and stderr.
///
/// The code is the one the player passed to `exit`, 0 when `run` returned
/// `ok`, and 1 when it returned `err`. A trap is an `Err`.
pub fn run_player(component: &[u8], opts: PlayerOptions) -> Result<i32> {
    on_player_thread(opts, |engine| {
        Component::new(engine, component).context("loading the player component")
    })
}

/// [`run_player`] for a player that is already compiled
/// ([`player_config::precompile`]), so a start does not wait for the
/// compiler. One compiled by another version of wasmtime, with another
/// configuration or for another system is an `Err`.
///
/// # Safety
///
/// `precompiled` is native code, and the checks above do not make it safe
/// to run: it must be what `precompile` returned, from a place nobody else
/// can write to. `gooey` embeds it.
pub unsafe fn run_precompiled_player(precompiled: &[u8], opts: PlayerOptions) -> Result<i32> {
    on_player_thread(opts, |engine| {
        // SAFETY: the caller's promise.
        unsafe { Component::deserialize(engine, precompiled) }
            .context("loading the precompiled player")
    })
}

fn on_player_thread(
    opts: PlayerOptions,
    load: impl FnOnce(&Engine) -> Result<Component> + Send,
) -> Result<i32> {
    std::thread::scope(|s| {
        let player = std::thread::Builder::new()
            .name("gooey-player".into())
            .stack_size(THREAD_STACK)
            .spawn_scoped(s, move || run_here(opts, load))
            .context("starting the player's thread")?;
        player
            .join()
            .unwrap_or_else(|panic| std::panic::resume_unwind(panic))
    })
}

fn run_here(opts: PlayerOptions, load: impl FnOnce(&Engine) -> Result<Component>) -> Result<i32> {
    let engine = Engine::new(&player_config::config())?;
    let component = load(&engine)?;

    let mut linker: Linker<PlayerState> = Linker::new(&engine);
    wasmtime_wasi::p2::add_to_linker_sync(&mut linker)?;
    gooey::host::packs::add_to_linker::<_, HasSelf<_>>(&mut linker, |s: &mut PlayerState| {
        &mut s.packs
    })?;
    gooey::host::net::add_to_linker::<_, HasSelf<_>>(&mut linker, |s: &mut PlayerState| {
        &mut s.net
    })?;
    gooey::host::process::add_to_linker::<_, HasSelf<_>>(&mut linker, |s: &mut PlayerState| {
        &mut s.process
    })?;
    gooey::host::terminal::add_to_linker::<_, HasSelf<_>>(&mut linker, |s: &mut PlayerState| {
        &mut s.terminal
    })?;
    gooey::host::view::add_to_linker::<_, HasSelf<_>>(&mut linker, |s: &mut PlayerState| {
        &mut s.view
    })?;

    let mut wasi = WasiCtxBuilder::new();
    wasi.args(&opts.args);
    match opts.stderr {
        Some(s) => wasi.stderr(s),
        None => wasi.inherit_stderr(),
    };
    match opts.stdin {
        Some(s) => wasi.stdin(s),
        None => wasi.inherit_stdin(),
    };
    match opts.stdout {
        Some(s) => wasi.stdout(s),
        None => wasi.inherit_stdout(),
    };
    for (k, v) in &opts.env {
        wasi.env(k, v);
    }
    crate::preopen(&mut wasi, &opts.dir)?;
    let state = PlayerState {
        ctx: wasi.build(),
        table: ResourceTable::new(),
        packs: PackHost::new(opts.dir.clone(), opts.packs)?,
        net: NetHost::new(opts.net),
        process: ProcessHost {
            root: opts.dir,
            processes: opts.processes,
        },
        terminal: TerminalHost(opts.console_size),
        view: ViewHost { view: opts.view },
    };
    let mut store = Store::new(&engine, state);

    let player = Player::instantiate(&mut store, &component, &linker)?;
    match player.wasi_cli_run().call_run(&mut store) {
        Ok(Ok(())) => Ok(0),
        Ok(Err(())) => Ok(1),
        Err(e) => match e.downcast_ref::<I32Exit>() {
            Some(exit) => Ok(exit.0),
            None => Err(e),
        },
    }
}
