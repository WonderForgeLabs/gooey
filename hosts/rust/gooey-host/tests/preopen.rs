//! The preopen is the player's only file-system boundary: the native
//! player's `fs:Read` follows a symlink out of its root
//! (`TestFsReadRefusesAPathOutsideTheRoot` in hosts/player/load). This
//! runs `hosts/player/internal/fsprobe` through `run`, whose preopen is
//! the helper `run_player` uses too ([`gooey_host::preopen`]).

#![cfg(unix)]

mod go;

use std::path::{Path, PathBuf};

use gooey_host::{Options, run};

/// Builds fsprobe for wasip1 ([`go::wasip1`]).
fn fsprobe(out: &Path) -> Option<Vec<u8>> {
    let player = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../player");
    go::wasip1(
        &player,
        &["build"],
        "./internal/fsprobe",
        &out.join("fsprobe.wasm"),
    )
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
