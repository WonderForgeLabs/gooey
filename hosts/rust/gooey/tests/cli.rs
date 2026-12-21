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

/// SIGTERM, as `kill` and `timeout` send it, puts the terminal back: the
/// reset reaches the terminal, it leaves raw mode, and gooey exits with
/// 128 + 15.
#[cfg(unix)]
#[test]
fn sigterm_puts_the_terminal_back() {
    use std::io::Read;
    use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
    use std::sync::{Arc, Mutex};
    use std::time::{Duration, Instant};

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
    // end is closed, and this test keeps one to read its mode.
    std::thread::spawn(move || {
        let mut buf = [0u8; 4096];
        while let Ok(n) = reader.read(&mut buf) {
            if n == 0 {
                break;
            }
            sink.lock().unwrap().extend_from_slice(&buf[..n]);
        }
    });
    let shown = |from: usize, s: &[u8]| {
        let screen = screen.lock().unwrap();
        screen.len() >= from && screen[from..].windows(s.len()).any(|w| w == s)
    };
    let wait_for = |from: usize, s: &[u8]| {
        let end = Instant::now() + Duration::from_secs(120);
        while !shown(from, s) && Instant::now() < end {
            std::thread::sleep(Duration::from_millis(20));
        }
        shown(from, s)
    };

    let tty = || Stdio::from(slave.try_clone().unwrap());
    let mut child = Command::new(env!("CARGO_BIN_EXE_gooey"))
        .arg(HELLO)
        .current_dir(env!("CARGO_MANIFEST_DIR"))
        .env("TERM", "xterm-256color")
        .stdin(tty())
        .stdout(tty())
        .stderr(tty())
        .spawn()
        .unwrap();
    let started = wait_for(0, b"WORLD");
    let mark = screen.lock().unwrap().len();
    // SAFETY: a plain kill of the child this test started.
    unsafe { libc::kill(child.id() as libc::pid_t, libc::SIGTERM) };
    let end = Instant::now() + Duration::from_secs(60);
    let status = loop {
        if let Some(s) = child.try_wait().unwrap() {
            break s;
        }
        if Instant::now() > end {
            let _ = child.kill();
            panic!("gooey did not exit on SIGTERM");
        }
        std::thread::sleep(Duration::from_millis(20));
    };
    let dump = || String::from_utf8_lossy(&screen.lock().unwrap()).into_owned();
    assert!(started, "the document never drew:\n{}", dump());
    assert_eq!(status.code(), Some(128 + 15), "{status}");
    for reset in [&b"\x1b[?1049l"[..], b"\x1b[?1000l", b"\x1b[?25h"] {
        assert!(
            wait_for(mark, reset),
            "{:?} never reached the terminal after SIGTERM:\n{}",
            String::from_utf8_lossy(reset),
            dump()
        );
    }
    // SAFETY: a zeroed termios is a valid out-value for tcgetattr.
    let mut mode: libc::termios = unsafe { std::mem::zeroed() };
    // SAFETY: slave is an open terminal and mode a valid out-pointer.
    assert_eq!(unsafe { libc::tcgetattr(slave.as_raw_fd(), &mut mode) }, 0);
    assert_ne!(mode.c_lflag & libc::ICANON, 0, "the terminal is still raw");
    assert_ne!(
        mode.c_lflag & libc::ECHO,
        0,
        "the terminal still does not echo"
    );
}
