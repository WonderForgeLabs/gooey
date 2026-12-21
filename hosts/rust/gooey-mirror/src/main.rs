//! gooey-mirror URL: a console client of a running Gooey app.
//!
//! One standalone executable. It runs the mirror client, a Go Gooey program
//! built as a WebAssembly component and embedded here, in wasmtime, and
//! gives it the terminal and one capability, `gooey:mirror/remote`: the
//! app's semantic tree from URL, and a way to send keys and clicks back.
//! The component draws the tree itself; this host only carries bytes.
//!
//! URL is what the app's console shows: http://HOST:PORT/?t=TOKEN.
//! THROWAWAY demo (owner, 2026-12-21).

use std::io::Write;
use std::process::ExitCode;
use std::time::Duration;

use crossterm::terminal;
use wasmtime::component::{Component, HasSelf, Linker, ResourceTable};
use wasmtime::error::Context;
use wasmtime::{Engine, Result, Store, bail};
use wasmtime_wasi::p2::bindings::sync::Command;
use wasmtime_wasi::{I32Exit, WasiCtx, WasiCtxBuilder, WasiCtxView, WasiView};

wasmtime::component::bindgen!({ path: "../../mirror/wit", world: "console-client" });

/// The client component, built by `build-client.sh`.
const CLIENT: &[u8] = include_bytes!(env!("GOOEY_MIRROR_WASM"));

const RESET: &[u8] = b"\x1b[?1000l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1049l\x1b[?25h\x1b[0m";

struct RawTerminal;
impl RawTerminal {
    fn enter() -> Result<Self> {
        terminal::enable_raw_mode().context("raw mode")?;
        #[cfg(windows)]
        windows_vt::enable();
        Ok(RawTerminal)
    }
}
impl Drop for RawTerminal {
    fn drop(&mut self) {
        let mut out = std::io::stdout();
        let _ = out.write_all(RESET);
        let _ = out.flush();
        let _ = terminal::disable_raw_mode();
    }
}

struct Host {
    ctx: WasiCtx,
    table: ResourceTable,
    agent: ureq::Agent,
    base: String,
    token: String,
}

impl WasiView for Host {
    fn ctx(&mut self) -> WasiCtxView<'_> {
        WasiCtxView { ctx: &mut self.ctx, table: &mut self.table }
    }
}

impl Host {
    fn post(&self, path: &str, body: String) -> Result<(), String> {
        let mut res = self
            .agent
            .post(format!("{}{}", self.base, path))
            .header("X-Token", &self.token)
            .header("Content-Type", "application/json")
            .send(body)
            .map_err(|e| e.to_string())?;
        if res.status().as_u16() >= 300 {
            return Err(res.body_mut().read_to_string().unwrap_or_default());
        }
        Ok(())
    }
}

impl gooey::mirror::remote::Host for Host {
    fn tree(&mut self) -> Result<String, String> {
        let mut res = self
            .agent
            .get(format!("{}/tree", self.base))
            .header("X-Token", &self.token)
            .call()
            .map_err(|e| e.to_string())?;
        res.body_mut().read_to_string().map_err(|e| e.to_string())
    }
    fn keys(&mut self, gestures: Vec<String>) -> Result<(), String> {
        self.post("/keys", serde_json::json!({ "gestures": gestures }).to_string())
    }
    fn click(&mut self, x: i32, y: i32) -> Result<(), String> {
        self.post("/click", serde_json::json!({ "X": x, "Y": y }).to_string())
    }
}

/// Splits http://HOST:PORT/?t=TOKEN into the base and the token.
fn parse(url: &str) -> Result<(String, String)> {
    let (base, query) = url.split_once('?').unwrap_or((url, ""));
    let token = query
        .split('&')
        .find_map(|kv| kv.strip_prefix("t="))
        .context("the URL has no ?t=TOKEN; copy it from the app's console")?;
    Ok((base.trim_end_matches('/').to_string(), token.to_string()))
}

fn main() -> ExitCode {
    match run() {
        Ok(code) => ExitCode::from(code as u8),
        Err(e) => {
            eprintln!("gooey-mirror: {e:#}");
            ExitCode::FAILURE
        }
    }
}

fn run() -> Result<i32> {
    let Some(url) = std::env::args().nth(1) else {
        bail!("usage: gooey-mirror http://HOST:PORT/?t=TOKEN");
    };
    let (base, token) = parse(&url)?;
    let agent: ureq::Agent = ureq::Agent::config_builder()
        .timeout_global(Some(Duration::from_secs(5)))
        .http_status_as_error(false)
        .build()
        .into();

    let (cols, rows) = terminal::size().context("terminal size")?;
    let mut wasi = WasiCtxBuilder::new();
    wasi.inherit_stdio()
        .env("COLUMNS", cols.to_string())
        .env("LINES", rows.to_string())
        .env("TERM", std::env::var("TERM").unwrap_or_else(|_| "xterm-256color".into()));

    let mut config = wasmtime::Config::new();
    config.async_stack_size(16 << 20);
    config.max_wasm_stack(8 << 20);
    let engine = Engine::new(&config)?;
    let component = Component::new(&engine, CLIENT).context("loading the client component")?;
    let mut linker: Linker<Host> = Linker::new(&engine);
    wasmtime_wasi::p2::add_to_linker_sync(&mut linker)?;
    ConsoleClient::add_to_linker::<_, HasSelf<_>>(&mut linker, |h| h)?;
    let mut store = Store::new(
        &engine,
        Host { ctx: wasi.build(), table: ResourceTable::new(), agent, base, token },
    );
    let command = Command::instantiate(&mut store, &component, &linker)?;

    let _raw = RawTerminal::enter()?;
    match command.wasi_cli_run().call_run(&mut store) {
        Ok(Ok(())) => Ok(0),
        Ok(Err(())) => Ok(1),
        Err(e) => match e.downcast_ref::<I32Exit>() {
            Some(exit) => Ok(exit.0),
            None => Err(e),
        },
    }
}

#[cfg(windows)]
mod windows_vt {
    // Windows consoles send escape sequences for keys and mouse only with
    // virtual-terminal input on; Gooey decodes those sequences.
    const STD_INPUT_HANDLE: u32 = -10i32 as u32;
    const STD_OUTPUT_HANDLE: u32 = -11i32 as u32;
    const ENABLE_VIRTUAL_TERMINAL_INPUT: u32 = 0x0200;
    const ENABLE_VIRTUAL_TERMINAL_PROCESSING: u32 = 0x0004;
    unsafe extern "system" {
        fn GetStdHandle(n: u32) -> *mut core::ffi::c_void;
        fn GetConsoleMode(h: *mut core::ffi::c_void, mode: *mut u32) -> i32;
        fn SetConsoleMode(h: *mut core::ffi::c_void, mode: u32) -> i32;
    }
    pub fn enable() {
        // SAFETY: plain console calls on this process's standard handles.
        unsafe {
            for (std, flag) in [(STD_INPUT_HANDLE, ENABLE_VIRTUAL_TERMINAL_INPUT), (STD_OUTPUT_HANDLE, ENABLE_VIRTUAL_TERMINAL_PROCESSING)] {
                let h = GetStdHandle(std);
                let mut mode = 0u32;
                if GetConsoleMode(h, &mut mode) != 0 {
                    SetConsoleMode(h, mode | flag);
                }
            }
        }
    }
}
