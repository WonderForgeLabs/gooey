use gooey_host::process;
use gooey_host::{Options, run};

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
