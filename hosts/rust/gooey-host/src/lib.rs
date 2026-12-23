//! The Rust host for Gooey apps built for WASI (`GOOS=wasip1`).
//!
//! [`run`] runs a module and returns its exit code. It touches no
//! terminal itself: [`terminal`] does the terminal work WASI cannot do,
//! for the binary (`main.rs`), which gives [`Options`] a [`Handoff`] when
//! the module may run host processes.

pub mod process;
pub mod terminal;
#[cfg(unix)]
pub mod tty;

use std::path::PathBuf;
use std::sync::Arc;

use wasmtime::error::Context;
use wasmtime::{Engine, Linker, Module, Result, Store};
use wasmtime_wasi::cli::AsyncStdinStream;
use wasmtime_wasi::p1::{self, WasiP1Ctx};
use wasmtime_wasi::{FsPerms, I32Exit, WasiCtxBuilder};

pub use process::Handoff;

/// What the host gives a module. The module sees these variables and no
/// others, and the directory read-only.
#[derive(Default)]
pub struct Options {
    pub args: Vec<String>,
    pub env: Vec<(String, String)>,
    /// Mapped to the module's `/`.
    pub dir: Option<PathBuf>,
    /// The module's stdin. `None` inherits this process's.
    pub stdin: Option<AsyncStdinStream>,
    /// `Some` grants `gooey_host.process_run` (a whole-capability grant,
    /// ADR-001's v0): the module may run any program on the host, with
    /// any arguments. Nothing contains the child. It runs as this
    /// process's user, with this process's whole environment (not only
    /// `env`), and can reach whatever that user can. The host checks only
    /// the child's starting directory: an absolute path under `dir` with
    /// no `..`. Symlinks are not resolved, so even that directory can be
    /// outside `dir`. The handoff gives the terminal to each child and
    /// takes it back. `None` refuses every call.
    pub processes: Option<Arc<dyn Handoff>>,
}

/// The store's data: WASI's state and what the host's own imports need.
pub struct HostState {
    wasi: WasiP1Ctx,
    pub(crate) root: Option<PathBuf>,
    pub(crate) processes: Option<Arc<dyn Handoff>>,
}

/// Runs `wasm` (a WASI preview 1 module, binary or text) with stdout and
/// stderr inherited from this process and returns its exit code: the code
/// it passed to `proc_exit`, or 0 when `_start` returned.
pub fn run(wasm: &[u8], opts: Options) -> Result<i32> {
    let engine = Engine::default();
    let module = Module::new(&engine, wasm).context("compiling the module")?;

    let mut linker: Linker<HostState> = Linker::new(&engine);
    p1::add_to_linker_sync(&mut linker, |h| &mut h.wasi)?;
    process::add_to_linker(&mut linker)?;

    let mut wasi = WasiCtxBuilder::new();
    wasi.inherit_stdout().inherit_stderr().args(&opts.args);
    match opts.stdin {
        Some(s) => wasi.stdin(s),
        None => wasi.inherit_stdin(),
    };
    for (k, v) in &opts.env {
        wasi.env(k, v);
    }
    if let Some(dir) = &opts.dir {
        wasi.preopened_dir(dir, "/", FsPerms::ReadOnly)
            .with_context(|| format!("opening {}", dir.display()))?;
    }
    let state = HostState {
        wasi: wasi.build_p1(),
        root: opts.dir,
        processes: opts.processes,
    };
    let mut store = Store::new(&engine, state);

    let instance = linker.instantiate(&mut store, &module)?;
    let start = instance.get_typed_func::<(), ()>(&mut store, "_start")?;
    match start.call(&mut store, ()) {
        Ok(()) => Ok(0),
        Err(e) => match e.downcast_ref::<I32Exit>() {
            Some(exit) => Ok(exit.0),
            None => Err(e),
        },
    }
}
