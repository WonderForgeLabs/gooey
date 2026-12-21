//! The Rust host for Gooey apps built for WASI (`GOOS=wasip1`).
//!
//! [`run`] runs a module and returns its exit code; it touches no
//! terminal. The binary (`main.rs`) adds the terminal work WASI cannot
//! do: raw mode, the size, and the reset at exit.

use std::path::PathBuf;

use wasmtime::error::Context;
use wasmtime::{Engine, Linker, Module, Result, Store};
use wasmtime_wasi::p1::{self, WasiP1Ctx};
use wasmtime_wasi::{FsPerms, I32Exit, WasiCtxBuilder};

/// What the host gives a module. The module sees these variables and no
/// others, and the directory read-only.
#[derive(Default)]
pub struct Options {
    pub args: Vec<String>,
    pub env: Vec<(String, String)>,
    /// Mapped to the module's `/`.
    pub dir: Option<PathBuf>,
}

/// Runs `wasm` (a WASI preview 1 module, binary or text) with stdio
/// inherited from this process and returns its exit code: the code it
/// passed to `proc_exit`, or 0 when `_start` returned.
pub fn run(wasm: &[u8], opts: &Options) -> Result<i32> {
    let engine = Engine::default();
    let module = Module::new(&engine, wasm).context("compiling the module")?;

    let mut linker: Linker<WasiP1Ctx> = Linker::new(&engine);
    p1::add_to_linker_sync(&mut linker, |cx| cx)?;

    let mut wasi = WasiCtxBuilder::new();
    wasi.inherit_stdio().args(&opts.args);
    for (k, v) in &opts.env {
        wasi.env(k, v);
    }
    if let Some(dir) = &opts.dir {
        wasi.preopened_dir(dir, "/", FsPerms::ReadOnly)
            .with_context(|| format!("opening {}", dir.display()))?;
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
