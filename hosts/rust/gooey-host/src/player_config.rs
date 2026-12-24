// How the player component is compiled. `gooey`'s build.rs includes this
// file too (`#[path]`), so the player it compiles ahead of time and the
// engine that loads it cannot differ: wasmtime refuses a component that was
// compiled under another configuration.

use wasmtime::{Config, Engine, Result};

/// The most stack wasm code may use. Gooey overflows wasmtime's default
/// (measured; `docs/plans/2026-12-21-gooey-runner-m1.md`, Global
/// Constraints).
pub const MAX_WASM_STACK: usize = 8 << 20;
/// Wasmtime refuses a `MAX_WASM_STACK` above this.
const ASYNC_STACK: usize = 16 << 20;

/// The player's engine, on the machine that runs it.
pub fn config() -> Config {
    let mut config = Config::new();
    config.async_stack_size(ASYNC_STACK);
    config.max_wasm_stack(MAX_WASM_STACK);
    config
}

/// Compiles the player for `target` (a triple), for
/// `player::run_precompiled_player` to load there.
///
/// `target` is set even when it is the machine that builds: wasmtime then
/// compiles for any processor of that architecture. With no target it uses
/// every feature the building machine's processor has, and a machine
/// without one of them would refuse the player.
pub fn precompile(component: &[u8], target: &str) -> Result<Vec<u8>> {
    let mut config = config();
    config.target(target)?;
    Engine::new(&config)?.precompile_component(component)
}
