use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};

use gooey_host::player::gooey::host::process::{Host, RunError};
use gooey_host::process::ProcessHost;
use gooey_host::{Handoff, PlayerOptions, run_player};

/// The player component that `hosts/player/build.sh` builds, or `None`
/// (with a note) when `GOOEY_PLAYER_WASM` does not name one.
fn player() -> Option<Vec<u8>> {
    let Ok(path) = std::env::var("GOOEY_PLAYER_WASM") else {
        eprintln!("skipped: GOOEY_PLAYER_WASM is unset; build hosts/player/build.sh and set it");
        return None;
    };
    Some(std::fs::read(&path).unwrap_or_else(|e| panic!("reading {path}: {e}")))
}

fn samples() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("../../player/samples")
}

/// A new empty directory under the system's temp directory.
fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("gooey-host-{name}-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

fn check(dir: PathBuf, file: &str) -> PlayerOptions {
    PlayerOptions {
        args: vec!["player".into(), "--check".into(), format!("/{file}")],
        env: Vec::new(),
        dir,
        processes: None,
        stdin: None,
    }
}

#[test]
fn check_of_the_sample_exits_zero() {
    let Some(wasm) = player() else { return };
    assert_eq!(
        run_player(&wasm, check(samples(), "hello.gooey")).unwrap(),
        0
    );
}

#[test]
fn check_of_a_broken_document_exits_one() {
    let Some(wasm) = player() else { return };
    let dir = temp_dir("broken");
    std::fs::write(dir.join("bad.gooey"), "<Gooey><Nope/></Gooey>").unwrap();
    let code = run_player(&wasm, check(dir.clone(), "bad.gooey")).unwrap();
    std::fs::remove_dir_all(&dir).unwrap();
    assert_eq!(code, 1);
}

struct Counting(AtomicUsize, AtomicUsize);

impl Handoff for Counting {
    fn before(&self) {
        self.0.fetch_add(1, Ordering::SeqCst);
    }
    fn after(&self) {
        self.1.fetch_add(1, Ordering::SeqCst);
    }
}

fn argv(args: &[&str]) -> Vec<String> {
    args.iter().map(|a| a.to_string()).collect()
}

#[test]
fn process_run_is_refused_without_a_grant() {
    let mut host = ProcessHost {
        root: std::env::temp_dir(),
        processes: None,
    };
    let got = host.run("/".into(), argv(&["true"]));
    assert!(matches!(got, Err(RunError::Refused)), "{got:?}");
}

#[cfg(unix)] // runs `true` and `false`
#[test]
fn process_run_returns_the_childs_exit_code_and_hands_the_terminal_back() {
    let h = Arc::new(Counting(AtomicUsize::new(0), AtomicUsize::new(0)));
    let mut host = ProcessHost {
        root: std::env::temp_dir(),
        processes: Some(h.clone()),
    };
    assert!(matches!(host.run("/".into(), argv(&["true"])), Ok(0)));
    assert!(matches!(host.run("/".into(), argv(&["false"])), Ok(1)));
    assert_eq!(h.0.load(Ordering::SeqCst), 2);
    assert_eq!(h.1.load(Ordering::SeqCst), 2);
}

#[test]
fn process_run_refuses_a_bad_request_without_a_handoff() {
    let h = Arc::new(Counting(AtomicUsize::new(0), AtomicUsize::new(0)));
    let mut host = ProcessHost {
        root: std::env::temp_dir(),
        processes: Some(h.clone()),
    };
    for (dir, args) in [
        ("/../", argv(&["true"])),
        ("relative", argv(&["true"])),
        ("/", vec![]),
        ("/", argv(&[""])),
    ] {
        let got = host.run(dir.into(), args.clone());
        assert!(
            matches!(got, Err(RunError::BadRequest(_))),
            "{dir:?} {args:?}: {got:?}"
        );
    }
    assert_eq!(h.0.load(Ordering::SeqCst), 0, "no child, no handoff");
}

#[test]
fn process_run_names_a_program_that_cannot_start() {
    let h = Arc::new(Counting(AtomicUsize::new(0), AtomicUsize::new(0)));
    let mut host = ProcessHost {
        root: std::env::temp_dir(),
        processes: Some(h.clone()),
    };
    let got = host.run("/".into(), argv(&["gooey-host-no-such-program"]));
    assert!(matches!(got, Err(RunError::NotStarted(_))), "{got:?}");
    assert_eq!(h.1.load(Ordering::SeqCst), 1, "the terminal comes back");
}
