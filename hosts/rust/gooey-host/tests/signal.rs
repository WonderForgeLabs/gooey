//! The built `gooey-host` on a pseudo-terminal of its own, ended by a
//! signal while its guest is still writing.
#![cfg(unix)]

use std::io::Read;
use std::os::fd::{FromRawFd, OwnedFd};
use std::process::{Command, Stdio};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

/// What `terminal.rs` writes on the way out.
const RESET: &[u8] = b"\x1b[?1000l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1049l\x1b[?25h\x1b[0m";

/// What the guest writes, over and over: hide the cursor, turn on mouse
/// reporting and the alternate screen.
const FLOOD_BYTES: &[u8] = b"\x1b[?25l\x1b[?1003h\x1b[?1049h";

/// A guest that writes [`FLOOD_BYTES`] to file descriptor `fd` until
/// something ends it.
fn flood(fd: u32) -> String {
    format!(
        r#"(module
  (import "wasi_snapshot_preview1" "fd_write"
    (func $write (param i32 i32 i32 i32) (result i32)))
  (memory (export "memory") 1)
  (data (i32.const 0) "\08\00\00\00\16\00\00\00")
  (data (i32.const 8) "\1b[?25l\1b[?1003h\1b[?1049h")
  (func (export "_start")
    (loop $again
      (drop (call $write (i32.const {fd}) (i32.const 0) (i32.const 1) (i32.const 64)))
      (br $again))))"#
    )
}

/// SIGTERM ends `gooey-host` while its guest is writing to stdout, and
/// the reset is the last thing that reaches the terminal: nothing the
/// guest wrote after it can leave the cursor hidden, mouse reporting on
/// or the alternate screen up.
#[test]
fn after_a_signal_the_reset_follows_the_guests_stdout() {
    reset_is_last_after_a_signal(1);
}

/// As [`after_a_signal_the_reset_follows_the_guests_stdout`], for a guest
/// that writes to stderr, which is the same terminal.
#[test]
fn after_a_signal_the_reset_follows_the_guests_stderr() {
    reset_is_last_after_a_signal(2);
}

fn reset_is_last_after_a_signal(fd: u32) {
    let dir = std::env::temp_dir().join(format!("gooey-host-signal-{fd}-{}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    let wat = dir.join("flood.wat");
    std::fs::write(&wat, flood(fd)).unwrap();

    let (mut master, mut slave) = (-1, -1);
    let mut size = libc::winsize {
        ws_row: 24,
        ws_col: 80,
        ws_xpixel: 0,
        ws_ypixel: 0,
    };
    // SAFETY: valid out-pointers; no name buffer and no termios.
    let opened = unsafe {
        libc::openpty(
            &mut master,
            &mut slave,
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            &raw mut size, // *const on Linux, *mut on macOS
        )
    };
    assert_eq!(opened, 0, "openpty: {}", std::io::Error::last_os_error());
    // SAFETY: openpty returned these two descriptors, and nothing else owns them.
    let (master, slave) = unsafe { (OwnedFd::from_raw_fd(master), OwnedFd::from_raw_fd(slave)) };

    let screen = Arc::new(Mutex::new(Vec::new()));
    let mut reader = std::fs::File::from(master);
    let sink = screen.clone();
    // Never joined: the read ends only when every copy of the pty's other
    // end is closed, and the test keeps one.
    std::thread::spawn(move || {
        let mut buf = [0u8; 4096];
        while let Ok(n) = reader.read(&mut buf) {
            if n == 0 {
                break;
            }
            sink.lock().unwrap().extend_from_slice(&buf[..n]);
        }
    });

    let tty = || Stdio::from(slave.try_clone().unwrap());
    let mut child = Command::new(env!("CARGO_BIN_EXE_gooey-host"))
        .arg(&wat)
        .arg(&dir)
        .env("TERM", "xterm-256color")
        .stdin(tty())
        .stdout(tty())
        .stderr(tty())
        .spawn()
        .unwrap();

    let flooding = [FLOOD_BYTES, FLOOD_BYTES].concat();
    let end = Instant::now() + Duration::from_secs(60);
    while !screen
        .lock()
        .unwrap()
        .windows(flooding.len())
        .any(|w| w == flooding)
    {
        assert!(Instant::now() < end, "the guest never wrote");
        std::thread::sleep(Duration::from_millis(10));
    }
    // SAFETY: a plain kill of the child this test started.
    unsafe { libc::kill(child.id() as libc::pid_t, libc::SIGTERM) };
    let status = loop {
        if let Some(s) = child.try_wait().unwrap() {
            break s;
        }
        if Instant::now() > end {
            let _ = child.kill();
            panic!("gooey-host did not exit on SIGTERM");
        }
        std::thread::sleep(Duration::from_millis(10));
    };
    std::fs::remove_dir_all(&dir).unwrap();
    assert_eq!(status.code(), Some(128 + 15), "{status}");

    // The child is gone, so what it wrote is all in the pty; wait until
    // the reader has drained it.
    let mut last = usize::MAX;
    loop {
        std::thread::sleep(Duration::from_millis(200));
        let n = screen.lock().unwrap().len();
        if n == last {
            break;
        }
        last = n;
    }
    let screen = screen.lock().unwrap();
    let at = screen
        .windows(RESET.len())
        .rposition(|w| w == RESET)
        .expect("the reset never reached the terminal");
    let after = &screen[at + RESET.len()..];
    assert!(
        after.iter().all(u8::is_ascii_whitespace),
        "{} bytes reached the terminal after the reset: {:?}",
        after.len(),
        String::from_utf8_lossy(&after[..after.len().min(80)])
    );
}
