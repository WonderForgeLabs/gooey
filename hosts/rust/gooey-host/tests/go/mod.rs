//! Builds Go code for wasip1, for the tests that run it through
//! [`gooey_host::run`].

use std::path::Path;
use std::process::Command;

/// Runs `go <args> -o <out> <pkg>` in `dir` with `GOOS=wasip1
/// GOARCH=wasm` and returns the module it wrote, or `None` (with a note)
/// when `go` is not on PATH. Under CI (`CI` set) a missing `go` fails
/// instead, so CI never skips the check.
pub fn wasip1(dir: &Path, args: &[&str], pkg: &str, out: &Path) -> Option<Vec<u8>> {
    let built = Command::new("go")
        .args(args)
        // No version stamp: for one, go runs `git status`, and that fails
        // where the checkout uses Git LFS but git-lfs is not installed (the
        // Linux desktop image) once git has to read a picture again.
        .arg("-buildvcs=false")
        .arg("-o")
        .arg(out)
        .arg(pkg)
        .current_dir(dir)
        .env("GOOS", "wasip1")
        .env("GOARCH", "wasm")
        .status();
    match built {
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
            assert!(
                std::env::var_os("CI").is_none(),
                "go is not on PATH, and CI must build {pkg}"
            );
            eprintln!("skipped: go is not on PATH, so {pkg} cannot be built");
            None
        }
        Err(e) => panic!("running go {args:?} {pkg}: {e}"),
        Ok(s) => {
            assert!(s.success(), "go {args:?} {pkg}: {s}");
            Some(std::fs::read(out).unwrap())
        }
    }
}
