//! `gooey_host.process_run`: a module runs a program on the host, attached
//! to the host's terminal, and waits for it. Go's side is the `host`
//! package (`host/run_wasip1.go`), which keeps the answer codes below in
//! step.

use std::path::{Component, Path, PathBuf};
use std::process::Command;

use wasmtime::error::Context;
use wasmtime::{Caller, Linker, Result};

use crate::HostState;

pub const OK: u32 = 0;
pub const REFUSED: u32 = 1;
pub const NOT_STARTED: u32 = 2;
pub const BAD_REQUEST: u32 = 3;

/// Gives the terminal to a child process and takes it back.
pub trait Handoff: Send + Sync {
    /// Before the child starts: stop reading the terminal, leave raw mode.
    fn before(&self);
    /// After the child ends, whatever state it left the terminal in.
    fn after(&self);
}

pub(crate) fn add_to_linker(linker: &mut Linker<HostState>) -> Result<()> {
    linker.func_wrap("gooey_host", "process_run", process_run)?;
    Ok(())
}

/// `process_run(req, req_len, exit_ptr) -> answer`. The request is the
/// directory, the program and its arguments, each ended by a NUL byte.
/// A request or an exit code that does not lie inside the module's memory
/// is a bad request, answered before anything is allocated for it or any
/// child starts.
fn process_run(
    mut caller: Caller<'_, HostState>,
    req: u32,
    req_len: u32,
    exit_ptr: u32,
) -> Result<u32> {
    let Some(handoff) = caller.data().processes.clone() else {
        return Ok(REFUSED);
    };
    let memory = caller
        .get_export("memory")
        .and_then(|e| e.into_memory())
        .context("the module exports no memory")?;
    let data = memory.data(&caller);
    let (Some(request), Some(_)) = (
        within(data, req, req_len),
        within(data, exit_ptr, size_of::<i32>() as u32),
    ) else {
        return Ok(BAD_REQUEST);
    };
    let Some((dir, argv)) = parse_request(request) else {
        return Ok(BAD_REQUEST);
    };
    let Some(dir) = caller
        .data()
        .root
        .as_deref()
        .and_then(|root| host_dir(root, &dir))
    else {
        return Ok(BAD_REQUEST);
    };

    handoff.before();
    let status = Command::new(&argv[0])
        .args(&argv[1..])
        .current_dir(&dir)
        .status();
    handoff.after();

    let Ok(status) = status else {
        return Ok(NOT_STARTED);
    };
    let code = exit_code(status);
    memory.write(&mut caller, exit_ptr as usize, &code.to_le_bytes())?;
    Ok(OK)
}

/// The `len` bytes of `memory` at `ptr`, or `None` when they run past its
/// end.
fn within(memory: &[u8], ptr: u32, len: u32) -> Option<&[u8]> {
    let start = ptr as usize;
    memory.get(start..start.checked_add(len as usize)?)
}

/// Splits a request into its directory and a non-empty argv.
pub fn parse_request(buf: &[u8]) -> Option<(String, Vec<String>)> {
    let body = buf.strip_suffix(&[0])?;
    let mut parts = body
        .split(|b| *b == 0)
        .map(|p| String::from_utf8(p.to_vec()).ok());
    let dir = parts.next()??;
    let argv: Vec<String> = parts.collect::<Option<_>>()?;
    if argv.is_empty() || argv[0].is_empty() {
        return None;
    }
    Some((dir, argv))
}

/// Maps an absolute path in the module's file system (where `/` is
/// `root`) to the host's. A path that is relative or climbs out of `/`
/// maps to nothing.
pub fn host_dir(root: &Path, guest: &str) -> Option<PathBuf> {
    let mut comps = Path::new(guest).components();
    if comps.next() != Some(Component::RootDir) {
        return None;
    }
    let mut out = root.to_path_buf();
    for c in comps {
        match c {
            Component::Normal(n) => out.push(n),
            Component::CurDir => {}
            _ => return None,
        }
    }
    Some(out)
}

#[cfg(unix)]
fn exit_code(status: std::process::ExitStatus) -> i32 {
    use std::os::unix::process::ExitStatusExt;
    status
        .code()
        .unwrap_or_else(|| 128 + status.signal().unwrap_or(0))
}

#[cfg(not(unix))]
fn exit_code(status: std::process::ExitStatus) -> i32 {
    status.code().unwrap_or(-1)
}
