use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};

use gooey_host::process::{self, BAD_REQUEST, REFUSED};
use gooey_host::{Handoff, Options, run};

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

/// A module that asks the host to run the request in its data segment
/// and exits with the answer, or with the child's exit code plus 100 when
/// the answer is OK.
fn process_module(request: &str) -> String {
    process_call(request, 16, request.len() as u32, 0)
}

/// [`process_module`] with the call's own arguments: the request is still
/// at 16, but the call passes `req`, `req_len` and `exit_ptr`, so a test
/// can point them outside the module's one page.
fn process_call(request: &str, req: u32, req_len: u32, exit_ptr: u32) -> String {
    let data: String = request.bytes().map(|b| format!("\\{b:02x}")).collect();
    format!(
        r#"(module
      (import "gooey_host" "process_run" (func $run (param i32 i32 i32) (result i32)))
      (import "wasi_snapshot_preview1" "proc_exit" (func $exit (param i32)))
      (memory (export "memory") 1)
      (data (i32.const 16) "{data}")
      (func (export "_start") (local $r i32)
        (local.set $r (call $run (i32.const {req}) (i32.const {req_len}) (i32.const {exit_ptr})))
        (if (local.get $r)
          (then (call $exit (local.get $r)))
          (else (call $exit (i32.add (i32.load (i32.const 0)) (i32.const 100)))))))"#
    )
}

/// The size of the module's memory: one 64 KiB page.
const PAGE: u32 = 65536;

struct Counting(AtomicUsize, AtomicUsize);

impl Handoff for Counting {
    fn before(&self) {
        self.0.fetch_add(1, Ordering::SeqCst);
    }
    fn after(&self) {
        self.1.fetch_add(1, Ordering::SeqCst);
    }
}

fn granted(handoff: Arc<Counting>) -> Options {
    Options {
        dir: Some(std::env::temp_dir()),
        processes: Some(handoff),
        ..Options::default()
    }
}

#[test]
fn process_run_is_refused_without_a_grant() {
    let wat = process_module("/\0true\0");
    let opts = Options {
        dir: Some(std::env::temp_dir()),
        ..Options::default()
    };
    assert_eq!(run(wat.as_bytes(), opts).unwrap(), REFUSED as i32);
}

#[test]
fn process_run_returns_the_childs_exit_code_and_hands_the_terminal_back() {
    let h = Arc::new(Counting(AtomicUsize::new(0), AtomicUsize::new(0)));
    let ok = process_module("/\0true\0");
    assert_eq!(run(ok.as_bytes(), granted(h.clone())).unwrap(), 100);
    let fails = process_module("/\0false\0");
    assert_eq!(run(fails.as_bytes(), granted(h.clone())).unwrap(), 101);
    assert_eq!(h.0.load(Ordering::SeqCst), 2);
    assert_eq!(h.1.load(Ordering::SeqCst), 2);
}

#[test]
fn process_run_refuses_a_directory_outside_the_module_root() {
    let h = Arc::new(Counting(AtomicUsize::new(0), AtomicUsize::new(0)));
    let wat = process_module("/../\0true\0");
    assert_eq!(
        run(wat.as_bytes(), granted(h.clone())).unwrap(),
        BAD_REQUEST as i32
    );
    assert_eq!(h.0.load(Ordering::SeqCst), 0, "no child, no handoff");
}

#[test]
fn process_run_refuses_a_request_outside_the_module_memory() {
    let h = Arc::new(Counting(AtomicUsize::new(0), AtomicUsize::new(0)));
    let req = "/\0true\0";
    for (what, wat) in [
        (
            "a length past the end",
            process_call(req, 16, u32::MAX - 16, 0),
        ),
        ("a length that wraps", process_call(req, 16, u32::MAX, 0)),
        ("a request past the end", process_call(req, PAGE, 7, 0)),
        (
            "an exit code past the end",
            process_call(req, 16, 7, PAGE - 2),
        ),
        (
            "an exit code that wraps",
            process_call(req, 16, 7, u32::MAX),
        ),
    ] {
        let answer = run(wat.as_bytes(), granted(h.clone()));
        assert_eq!(answer.ok(), Some(BAD_REQUEST as i32), "{what}");
    }
    assert_eq!(h.0.load(Ordering::SeqCst), 0, "no child, no handoff");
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
fn parse_request_needs_a_program() {
    assert_eq!(
        process::parse_request(b"/d\0go\0run\0.\0"),
        Some(("/d".into(), vec!["go".into(), "run".into(), ".".into()]))
    );
    assert_eq!(process::parse_request(b"/d\0"), None);
    assert_eq!(process::parse_request(b"/d\0go"), None, "unterminated");
}
