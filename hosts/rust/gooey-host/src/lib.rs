//! The Rust host for Gooey apps built for WASI.
//!
//! [`run_player`] runs the player component (`hosts/player`), which
//! exports `wasi:cli/run` and imports the `gooey:host` world
//! (`hosts/wit`). [`run`] runs a WASI preview 1 module (`GOOS=wasip1`),
//! the demos' path. Neither touches the terminal: [`terminal`] does the
//! terminal work WASI cannot do, for the binaries.

pub mod packs;
pub mod player;
pub mod process;
pub mod remote;
pub mod terminal;
#[cfg(unix)]
pub mod tty;

use std::path::{Path, PathBuf};

use wasmtime::error::Context;
use wasmtime::{Engine, Linker, Module, Result, Store};
use wasmtime_wasi::cli::AsyncStdinStream;
use wasmtime_wasi::p1::{self, WasiP1Ctx};
use wasmtime_wasi::{FsPerms, I32Exit, WasiCtxBuilder};

pub use packs::{PackLimits, PackPolicy};
pub use player::{PlayerOptions, run_player};
pub use process::Handoff;
pub use wasmtime_wasi::p2::pipe::MemoryOutputPipe;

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
}

/// Maps `dir` to the guest's `/`, read-only. This is the guest's only
/// file-system boundary: the player's own `fs:Read` follows symlinks, and
/// this preopen refuses one that leads out of `dir`
/// (`tests/preopen.rs`).
pub fn preopen(wasi: &mut WasiCtxBuilder, dir: &Path) -> Result<()> {
    wasi.preopened_dir(dir, "/", FsPerms::ReadOnly)
        .with_context(|| format!("opening {}", dir.display()))?;
    Ok(())
}

/// Runs `wasm` (a WASI preview 1 module, binary or text) with stdout and
/// stderr inherited from this process and returns its exit code: the code
/// it passed to `proc_exit`, or 0 when `_start` returned.
pub fn run(wasm: &[u8], opts: Options) -> Result<i32> {
    let engine = Engine::default();
    let module = Module::new(&engine, wasm).context("compiling the module")?;

    let mut linker: Linker<WasiP1Ctx> = Linker::new(&engine);
    p1::add_to_linker_sync(&mut linker, |wasi| wasi)?;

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
        preopen(&mut wasi, dir)?;
    }
    let mut store = Store::new(&engine, wasi.build_p1());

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
