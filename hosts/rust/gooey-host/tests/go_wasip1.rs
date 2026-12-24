//! Go tests that build only for wasip1 (`host/runner_test.go`, over
//! `host/run_wasip1.go`, and `term/term_wasip1_test.go`) run nowhere
//! natively. This builds those packages' tests for wasip1 and runs them
//! through [`run`], this crate's Preview 1 host. Their `-test.v` output
//! goes to this process's stdout.

mod go;

use std::path::Path;

use gooey_host::{Options, run};

#[test]
fn the_host_packages_wasip1_tests_pass() {
    pass("host", ".");
}

#[test]
fn the_term_packages_wasip1_tests_pass() {
    // Not Detect's test: it writes a file, and this host gives a module no
    // directory it can write.
    pass("term", "SizeSource|RestoreLeavesStdin");
}

/// Builds the root package `name`'s tests for wasip1 and runs those
/// `matching` names (`-test.run`).
fn pass(name: &str, matching: &str) {
    let out = std::env::temp_dir().join(format!("gooey-{name}-gotest-{}", std::process::id()));
    std::fs::create_dir_all(&out).unwrap();
    let root = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../..");
    let wasm = go::wasip1(
        &root,
        &["test", "-c"],
        &format!("./{name}"),
        &out.join(format!("{name}.test.wasm")),
    );
    let Some(wasm) = wasm else { return };
    let opts = Options {
        args: vec![
            format!("{name}.test"),
            "-test.v".into(),
            format!("-test.run={matching}"),
        ],
        ..Options::default()
    };
    let code = run(&wasm, opts);
    std::fs::remove_dir_all(&out).unwrap();
    assert_eq!(
        code.unwrap(),
        0,
        "GOOS=wasip1 go test ./{name} failed; its output is above"
    );
}
