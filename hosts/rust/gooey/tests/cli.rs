//! The built binary, run as a user would, with no terminal.

use std::process::{Command, Output, Stdio};

fn gooey(args: &[&str]) -> Output {
    Command::new(env!("CARGO_BIN_EXE_gooey"))
        .args(args)
        .current_dir(env!("CARGO_MANIFEST_DIR"))
        .stdin(Stdio::null())
        .output()
        .unwrap()
}

const HELLO: &str = "../../player/samples/hello.gooey";

#[test]
fn check_loads_a_document_without_a_terminal() {
    let out = gooey(&["--check", HELLO]);
    assert_eq!(
        out.status.code(),
        Some(0),
        "{}",
        String::from_utf8_lossy(&out.stderr)
    );
}

#[test]
fn check_reports_a_load_error_as_1() {
    let dir = std::env::temp_dir().join(format!("gooey-cli-{}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    let bad = dir.join("bad doc.gooey");
    std::fs::write(&bad, "<Gooey").unwrap();
    let out = gooey(&["--check", bad.to_str().unwrap()]);
    std::fs::remove_dir_all(&dir).unwrap();
    assert_eq!(out.status.code(), Some(1));
    assert!(!out.stderr.is_empty());
}

#[test]
fn run_without_a_terminal_names_check() {
    let out = gooey(&[HELLO]);
    assert_eq!(out.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&out.stderr).contains("--check"));
}

#[test]
fn a_missing_file_is_a_usage_error_naming_the_path() {
    let out = gooey(&["missing.gooey"]);
    assert_eq!(out.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&out.stderr).contains("missing.gooey"));
}

#[test]
fn a_directory_is_a_usage_error() {
    let out = gooey(&["src"]);
    assert_eq!(out.status.code(), Some(2));
    let err = String::from_utf8_lossy(&out.stderr);
    assert!(err.contains("directory") && err.contains("src"), "{err}");
}

#[test]
fn version_prints_the_version() {
    let out = gooey(&["--version"]);
    assert_eq!(out.status.code(), Some(0));
    assert!(String::from_utf8_lossy(&out.stdout).starts_with("gooey "));
}
