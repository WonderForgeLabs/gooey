use gooey_host::process;
use gooey_host::{Options, run};

/// The binary's error names its argument escaped: a terminal reading it
/// moves no cursor and sets no title.
#[test]
fn the_binary_escapes_an_argument_in_its_error() {
    let out = std::process::Command::new(env!("CARGO_BIN_EXE_gooey-host"))
        .arg("missing\x1b]0;pwn\x07\r.wasm")
        .stdin(std::process::Stdio::null())
        .output()
        .unwrap();
    assert!(!out.status.success());
    let err = String::from_utf8_lossy(&out.stderr);
    assert!(
        err.contains(r"reading missing\x1b]0;pwn\x07\x0d.wasm"),
        "{err:?}"
    );
    assert!(!err.contains(['\x1b', '\x07', '\r']), "{err:?}");
}

/// A directory that cannot be preopened is named escaped.
#[test]
fn a_preopen_error_names_the_directory_escaped() {
    let wat = r#"(module (memory (export "memory") 1) (func (export "_start")))"#;
    let opts = Options {
        dir: Some("/no such dir\x1b[2J".into()),
        ..Options::default()
    };
    let err = format!("{:#}", run(wat.as_bytes(), opts).unwrap_err());
    assert!(err.contains(r"opening /no such dir\x1b[2J"), "{err:?}");
}

#[test]
fn proc_exit_code_is_the_result() {
    let wat = r#"(module
      (import "wasi_snapshot_preview1" "proc_exit" (func $exit (param i32)))
      (memory (export "memory") 1)
      (func (export "_start") (call $exit (i32.const 7))))"#;
    assert_eq!(run(wat.as_bytes(), Options::default()).unwrap(), 7);
}

#[test]
fn returning_from_start_is_zero() {
    let wat = r#"(module (memory (export "memory") 1) (func (export "_start")))"#;
    assert_eq!(run(wat.as_bytes(), Options::default()).unwrap(), 0);
}

#[test]
fn the_module_sees_only_the_variables_it_is_given() {
    // Exits with environ_sizes_get's count.
    let wat = r#"(module
      (import "wasi_snapshot_preview1" "environ_sizes_get" (func $sizes (param i32 i32) (result i32)))
      (import "wasi_snapshot_preview1" "proc_exit" (func $exit (param i32)))
      (memory (export "memory") 1)
      (func (export "_start")
        (drop (call $sizes (i32.const 0) (i32.const 4)))
        (call $exit (i32.load (i32.const 0)))))"#;
    let opts = Options {
        env: vec![
            ("COLUMNS".into(), "80".into()),
            ("LINES".into(), "24".into()),
        ],
        ..Options::default()
    };
    assert_eq!(run(wat.as_bytes(), opts).unwrap(), 2);
}

#[test]
fn host_dir_maps_into_the_root_and_never_out_of_it() {
    let root = std::path::Path::new("/srv/app");
    assert_eq!(
        process::host_dir(root, "/cmd/state").as_deref(),
        Some(std::path::Path::new("/srv/app/cmd/state"))
    );
    assert_eq!(process::host_dir(root, "/").as_deref(), Some(root));
    assert_eq!(process::host_dir(root, "/a/../../etc"), None);
    assert_eq!(process::host_dir(root, "relative"), None);
}

#[test]
fn host_dir_never_leaves_the_root_for_a_drive_or_share_name() {
    let root = std::env::temp_dir().join("app");
    for guest in [
        "/C:",
        "/C:/x",
        "/a/C:",
        "/C:x",
        "//server/share",
        "/\\\\server\\share",
    ] {
        if let Some(p) = process::host_dir(&root, guest) {
            assert!(p.starts_with(&root), "{guest:?} -> {}", p.display());
        }
    }
    #[cfg(windows)]
    for guest in ["/C:", "/C:/x", "/a/C:", "/C:x"] {
        assert_eq!(process::host_dir(&root, guest), None, "{guest:?}");
    }
}
