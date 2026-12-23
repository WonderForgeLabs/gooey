//! `gooey:host/process` (`hosts/wit/world.wit`): the player runs a program
//! on the host, attached to the host's terminal, and waits for it. Go's
//! side is the `host` package's runner (`host.SetRunner`).

use std::path::{Component, Path, PathBuf};
use std::process::Command;
use std::sync::Arc;

use crate::player::gooey::host::process::{Host, RunError};

/// Gives the terminal to a child process and takes it back.
pub trait Handoff: Send + Sync {
    /// Before the child starts: stop reading the terminal, leave raw mode.
    fn before(&self);
    /// After the child ends, whatever state it left the terminal in.
    fn after(&self);
}

/// The state `process.run` needs.
pub struct ProcessHost {
    /// The host directory that is the guest's `/`.
    pub root: PathBuf,
    /// `Some` grants process launching (a whole-capability grant,
    /// ADR-001's v0): the guest may run any program on the host, with any
    /// arguments. Nothing contains the child. It runs as this process's
    /// user, with this process's whole environment (not only the guest's),
    /// and can reach whatever that user can. The host checks only the
    /// child's starting directory: an absolute path under `root` with no
    /// `..`. Symlinks are not resolved, so even that directory can be
    /// outside `root`. The handoff gives the terminal to each child and
    /// takes it back. `None` refuses every call.
    pub processes: Option<Arc<dyn Handoff>>,
}

impl Host for ProcessHost {
    fn run(&mut self, dir: String, argv: Vec<String>) -> Result<i32, RunError> {
        let Some(handoff) = self.processes.clone() else {
            return Err(RunError::Refused);
        };
        let Some(host) = host_dir(&self.root, &dir) else {
            return Err(RunError::BadRequest(format!(
                "{dir:?} is not an absolute path inside the module's root"
            )));
        };
        let Some((program, args)) = argv.split_first().filter(|(p, _)| !p.is_empty()) else {
            return Err(RunError::BadRequest("argv names no program".into()));
        };

        handoff.before();
        let status = Command::new(program).args(args).current_dir(&host).status();
        handoff.after();

        match status {
            Ok(status) => Ok(exit_code(status)),
            Err(e) => Err(RunError::NotStarted(format!("{program}: {e}"))),
        }
    }
}

/// Maps an absolute path in the module's file system (where `/` is
/// `root`) to the host's. A path that is relative, climbs out of `/`, or
/// names a part that is not a plain name on this host (on Windows, a
/// drive such as `C:`, which `PathBuf::push` would put in place of
/// `root`) maps to nothing.
pub fn host_dir(root: &Path, guest: &str) -> Option<PathBuf> {
    let mut comps = Path::new(guest).components();
    if comps.next() != Some(Component::RootDir) {
        return None;
    }
    let mut out = root.to_path_buf();
    for c in comps {
        match c {
            Component::Normal(n) => {
                let mut parts = Path::new(n).components();
                if !matches!(
                    (parts.next(), parts.next()),
                    (Some(Component::Normal(_)), None)
                ) {
                    return None;
                }
                out.push(n)
            }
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
