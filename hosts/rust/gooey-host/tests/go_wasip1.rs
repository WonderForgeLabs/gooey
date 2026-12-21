//! Go tests that build only for wasip1 (`host/runner_test.go`, over
//! `host/run_wasip1.go`) run nowhere natively. This builds the `host`
//! package's tests for wasip1 and runs them through [`run`], this crate's
//! Preview 1 host. Their `-test.v` output goes to this process's stdout.

mod go;

use std::path::Path;

use gooey_host::{Options, run};

#[test]
fn the_host_packages_wasip1_tests_pass() {
    let out = std::env::temp_dir().join(format!("gooey-host-gotest-{}", std::process::id()));
    std::fs::create_dir_all(&out).unwrap();
    let root = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../..");
    let wasm = go::wasip1(
        &root,
        &["test", "-c"],
        "./host",
        &out.join("host.test.wasm"),
    );
    std::fs::remove_dir_all(&out).unwrap();
    let Some(wasm) = wasm else { return };
    let opts = Options {
        args: vec!["host.test".into(), "-test.v".into()],
        ..Options::default()
    };
    assert_eq!(
        run(&wasm, opts).unwrap(),
        0,
        "GOOS=wasip1 go test ./host failed; its output is above"
    );
}
