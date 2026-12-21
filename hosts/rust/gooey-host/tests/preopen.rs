//! The preopen is the player's only file-system boundary: the native
//! player's `fs:Read` follows a symlink out of its root
//! (`TestFsReadRefusesAPathOutsideTheRoot` in hosts/player/load). This
//! runs `hosts/player/internal/fsprobe` through `run`, whose preopen is
//! the helper `run_player` uses too ([`gooey_host::preopen`]).

#![cfg(unix)]

use std::path::{Path, PathBuf};
use std::process::Command;

use gooey_host::{Options, run};

/// Builds fsprobe for wasip1, or returns `None` (with a note) when `go`
/// is not on PATH. Under CI (`CI` set) a missing `go` fails instead, so
/// the boundary is never left unchecked there.
fn fsprobe(out: &Path) -> Option<Vec<u8>> {
    let player = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../player");
    let wasm = out.join("fsprobe.wasm");
    let built = Command::new("go")
        .args(["build", "-o"])
        .arg(&wasm)
        .arg("./internal/fsprobe")
        .current_dir(&player)
        .env("GOOS", "wasip1")
        .env("GOARCH", "wasm")
        .status();
    match built {
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
            assert!(
                std::env::var_os("CI").is_none(),
                "go is not on PATH, and CI must build fsprobe"
            );
            eprintln!("skipped: go is not on PATH, so fsprobe cannot be built");
            None
        }
        Err(e) => panic!("running go build: {e}"),
        Ok(s) => {
            assert!(s.success(), "go build ./internal/fsprobe: {s}");
            Some(std::fs::read(&wasm).unwrap())
        }
    }
}

fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("gooey-host-{name}-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn the_preopen_refuses_a_symlink_out_and_every_write() {
    let base = temp_dir("preopen");
    let Some(wasm) = fsprobe(&base) else { return };
    let secret = base.join("secret.txt");
    std::fs::write(&secret, "secret").unwrap();

    // The absolute target and the relative one both point at secret.txt.
    for (name, target) in [
        ("absolute", secret.clone()),
        ("relative", PathBuf::from("../secret.txt")),
    ] {
        let doc = base.join(name);
        std::fs::create_dir(&doc).unwrap();
        std::fs::write(doc.join("inside.txt"), "inside").unwrap();
        std::os::unix::fs::symlink(&target, doc.join("link.txt")).unwrap();
        assert_eq!(
            std::fs::read_to_string(doc.join("link.txt")).unwrap(),
            "secret",
            "the link reaches the secret from the host"
        );

        let opts = Options {
            args: vec!["fsprobe".into()],
            dir: Some(doc.clone()),
            ..Options::default()
        };
        let code = run(&wasm, opts).unwrap();
        assert_eq!(
            code, 0,
            "{name} link: 1 = the link was read, 2 = a file was created, 4 = inside.txt was not read"
        );
        assert!(!doc.join("new.txt").exists(), "{name}: new.txt");
    }
    std::fs::remove_dir_all(&base).unwrap();
}
