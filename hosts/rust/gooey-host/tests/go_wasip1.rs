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
    pass("host", None);
}

#[test]
fn the_term_packages_wasip1_tests_pass() {
    // Each of these writes a file, and this host gives a module no
    // directory it can write.
    pass(
        "term",
        Some(
            "^(TestDetectSendsNoQueries|TestEnablePasteSetsMode2004|\
             TestFromFilesWritesToTheOutputFile|\
             TestRestoreDisablesPasteAndMouseUnconditionally)$",
        ),
    );
}

/// Builds the root package `name`'s tests for wasip1 and runs them, less
/// those `skip` matches (`-test.skip`). It names what cannot run here, not
/// what can, so a test added to the package runs without an edit here.
fn pass(name: &str, skip: Option<&str>) {
    let out = std::env::temp_dir().join(format!("gooey-{name}-gotest-{}", std::process::id()));
    std::fs::create_dir_all(&out).unwrap();
    let root = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../..");
    let wasm = go::wasip1(
        &root,
        &["test", "-c"],
        &format!("./{name}"),
        &out.join(format!("{name}.test.wasm")),
    );
    std::fs::remove_dir_all(&out).unwrap();
    let Some(wasm) = wasm else { return };
    let mut args = vec![format!("{name}.test"), "-test.v".into()];
    args.extend(skip.map(|s| format!("-test.skip={s}")));
    let opts = Options {
        args,
        ..Options::default()
    };
    assert_eq!(
        run(&wasm, opts).unwrap(),
        0,
        "GOOS=wasip1 go test ./{name} failed; its output is above"
    );
}
