//! The built `gooey-host` on a pseudo-terminal of its own, ended by a
//! signal while its guest is still writing.
#![cfg(unix)]

use std::io::Read;
use std::os::fd::{FromRawFd, OwnedFd};
use std::process::{Child, Command, ExitStatus, Stdio};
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
    reset_is_last_after_a_signal(1, libc::SIGTERM);
}

/// As [`after_a_signal_the_reset_follows_the_guests_stdout`], for a guest
/// that writes to stderr, which is the same terminal.
#[test]
fn after_a_signal_the_reset_follows_the_guests_stderr() {
    reset_is_last_after_a_signal(2, libc::SIGTERM);
}

/// As [`after_a_signal_the_reset_follows_the_guests_stdout`], for a SIGINT
/// and a SIGQUIT with no child running, which end the host like the others.
#[test]
fn an_interrupt_ends_the_host() {
    reset_is_last_after_a_signal(1, libc::SIGINT);
    reset_is_last_after_a_signal(1, libc::SIGQUIT);
}

/// What [`gives_the_terminal_to_a_child`] runs, when it is a process of
/// its own.
const SCRIPT: &str = "GOOEY_TEST_CHILD_SCRIPT";

/// Not a test of its own: the process that
/// [`a_signal_meant_for_a_child_leaves_the_host_running`] starts. It does
/// what `gooey --allow-process` does around a child, and exits with the
/// child's exit code plus 100.
#[test]
#[ignore = "a helper process of another test"]
fn gives_the_terminal_to_a_child() {
    let script = std::env::var(SCRIPT).expect("started by another test");
    gooey_host::terminal::restore_on_signal().unwrap();
    let grant = gooey_host::terminal::process_grant().unwrap();
    grant.processes.before();
    let status = Command::new("sh").arg("-c").arg(script).status().unwrap();
    grant.processes.after();
    std::process::exit(100 + status.code().unwrap());
}

/// ctrl+c and ctrl+\ while a child has the terminal are the child's: the
/// terminal sends them to the host too, and the host stays up, waits for
/// the child and goes on (#658). The child here ignores them, as a pager
/// or a REPL does ctrl+c.
#[test]
fn a_signal_meant_for_a_child_leaves_the_host_running() {
    for signo in [libc::SIGINT, libc::SIGQUIT] {
        let pty = Pty::open();
        let mut host = Command::new(std::env::current_exe().unwrap());
        host.args(["--exact", "gives_the_terminal_to_a_child"])
            .args(["--ignored", "--nocapture"])
            .env(
                SCRIPT,
                "trap '' INT QUIT; echo child-up; sleep 1; echo child-done; exit 7",
            );
        let mut host = pty.spawn(&mut host);
        pty.wait_for(b"child-up");
        // SAFETY: a plain kill of the child this test started.
        unsafe { libc::kill(host.id() as libc::pid_t, signo) };
        let status = ended(&mut host);
        assert_eq!(status.code(), Some(107), "signal {signo}: {status}");
        pty.wait_for(b"child-done");
    }
}

/// A directory of the test's own.
fn scratch(name: &str) -> std::path::PathBuf {
    let dir = std::env::temp_dir().join(format!("gooey-host-signal-{name}-{}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

/// How long any one step of a test may take.
const PATIENCE: Duration = Duration::from_secs(60);

/// `child`'s exit status; a child that does not end in time is killed.
fn ended(child: &mut Child) -> ExitStatus {
    let end = Instant::now() + PATIENCE;
    loop {
        if let Some(status) = child.try_wait().unwrap() {
            return status;
        }
        if Instant::now() > end {
            let _ = child.kill();
            panic!("gooey-host did not exit");
        }
        std::thread::sleep(Duration::from_millis(10));
    }
}

/// A pseudo-terminal and all that has been written to it.
struct Pty {
    slave: OwnedFd,
    screen: Arc<Mutex<Vec<u8>>>,
}

impl Pty {
    fn open() -> Self {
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
        let (master, slave) =
            unsafe { (OwnedFd::from_raw_fd(master), OwnedFd::from_raw_fd(slave)) };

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

        Pty { slave, screen }
    }

    /// Starts `cmd` on this terminal.
    fn spawn(&self, cmd: &mut Command) -> Child {
        let tty = || Stdio::from(self.slave.try_clone().unwrap());
        cmd.env("TERM", "xterm-256color")
            .stdin(tty())
            .stdout(tty())
            .stderr(tty())
            .spawn()
            .unwrap()
    }

    /// Waits until `text` has been written to the terminal.
    fn wait_for(&self, text: &[u8]) {
        let end = Instant::now() + PATIENCE;
        while !self
            .screen
            .lock()
            .unwrap()
            .windows(text.len())
            .any(|w| w == text)
        {
            assert!(
                Instant::now() < end,
                "{:?} never reached the terminal",
                String::from_utf8_lossy(text)
            );
            std::thread::sleep(Duration::from_millis(10));
        }
    }
}

fn reset_is_last_after_a_signal(fd: u32, signo: i32) {
    let dir = scratch(&format!("{fd}-{signo}"));
    let wat = dir.join("flood.wat");
    std::fs::write(&wat, flood(fd)).unwrap();
    let pty = Pty::open();
    let mut child = pty.spawn(Command::new(env!("CARGO_BIN_EXE_gooey-host")).args([&wat, &dir]));
    pty.wait_for(&[FLOOD_BYTES, FLOOD_BYTES].concat());
    // SAFETY: a plain kill of the child this test started.
    unsafe { libc::kill(child.id() as libc::pid_t, signo) };
    let status = ended(&mut child);
    std::fs::remove_dir_all(&dir).unwrap();
    assert_eq!(status.code(), Some(128 + signo), "{status}");

    // The child is gone, so what it wrote is all in the pty; wait until
    // the reader has drained it.
    let mut last = usize::MAX;
    loop {
        std::thread::sleep(Duration::from_millis(200));
        let n = pty.screen.lock().unwrap().len();
        if n == last {
            break;
        }
        last = n;
    }
    let screen = pty.screen.lock().unwrap();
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
