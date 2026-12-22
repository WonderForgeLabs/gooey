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

/// The built binary on a pseudo-terminal of its own, with what it has
/// written so far.
#[cfg(unix)]
struct OnPty {
    child: std::process::Child,
    screen: std::sync::Arc<std::sync::Mutex<Vec<u8>>>,
    slave: std::os::fd::OwnedFd,
}

#[cfg(unix)]
impl OnPty {
    /// Starts gooey on `doc` (relative to this crate) with `envs` added to
    /// the test's environment.
    fn spawn(doc: &str, envs: &[(&str, &str)]) -> Self {
        use std::io::Read;
        use std::os::fd::{FromRawFd, OwnedFd};
        use std::sync::{Arc, Mutex};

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
        // end is closed, and the test keeps one to read its mode.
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
        let child = Command::new(env!("CARGO_BIN_EXE_gooey"))
            .arg(doc)
            .current_dir(env!("CARGO_MANIFEST_DIR"))
            .env("TERM", "xterm-256color")
            .envs(envs.iter().copied())
            .stdin(tty())
            .stdout(tty())
            .stderr(tty())
            .spawn()
            .unwrap();
        OnPty {
            child,
            screen,
            slave,
        }
    }

    fn len(&self) -> usize {
        self.screen.lock().unwrap().len()
    }

    fn shown(&self, from: usize, s: &[u8]) -> bool {
        let screen = self.screen.lock().unwrap();
        screen.len() >= from && screen[from..].windows(s.len()).any(|w| w == s)
    }

    /// Waits up to two minutes (the debug player compiles slowly) for `s`
    /// to appear at or after byte `from`.
    fn wait_for(&self, from: usize, s: &[u8]) -> bool {
        use std::time::{Duration, Instant};
        let end = Instant::now() + Duration::from_secs(120);
        while !self.shown(from, s) && Instant::now() < end {
            std::thread::sleep(Duration::from_millis(20));
        }
        self.shown(from, s)
    }

    fn dump(&self) -> String {
        String::from_utf8_lossy(&self.screen.lock().unwrap()).into_owned()
    }
}

/// SIGTERM, as `kill` and `timeout` send it, puts the terminal back: the
/// reset reaches the terminal, it leaves raw mode, and gooey exits with
/// 128 + 15.
#[cfg(unix)]
#[test]
fn sigterm_puts_the_terminal_back() {
    use std::os::fd::AsRawFd;
    use std::time::{Duration, Instant};

    let mut run = OnPty::spawn(HELLO, &[]);
    let started = run.wait_for(0, b"WORLD");
    let mark = run.len();
    // SAFETY: a plain kill of the child this test started.
    unsafe { libc::kill(run.child.id() as libc::pid_t, libc::SIGTERM) };
    let end = Instant::now() + Duration::from_secs(60);
    let status = loop {
        if let Some(s) = run.child.try_wait().unwrap() {
            break s;
        }
        if Instant::now() > end {
            let _ = run.child.kill();
            panic!("gooey did not exit on SIGTERM");
        }
        std::thread::sleep(Duration::from_millis(20));
    };
    assert!(started, "the document never drew:\n{}", run.dump());
    assert_eq!(status.code(), Some(128 + 15), "{status}");
    for reset in [&b"\x1b[?1049l"[..], b"\x1b[?1000l", b"\x1b[?25h"] {
        assert!(
            run.wait_for(mark, reset),
            "{:?} never reached the terminal after SIGTERM:\n{}",
            String::from_utf8_lossy(reset),
            run.dump()
        );
    }
    // SAFETY: a zeroed termios is a valid out-value for tcgetattr.
    let mut mode: libc::termios = unsafe { std::mem::zeroed() };
    // SAFETY: slave is an open terminal and mode a valid out-pointer.
    assert_eq!(
        unsafe { libc::tcgetattr(run.slave.as_raw_fd(), &mut mode) },
        0
    );
    assert_ne!(mode.c_lflag & libc::ICANON, 0, "the terminal is still raw");
    assert_ne!(
        mode.c_lflag & libc::ECHO,
        0,
        "the terminal still does not echo"
    );
}

/// The terminal's own word on its colour depth reaches the player: with
/// COLORTERM=truecolor, a literal colour is drawn in 24-bit, as the same
/// document draws natively (`term/color.go` `colorDepthFrom`).
#[cfg(unix)]
#[test]
fn colorterm_truecolor_reaches_the_player() {
    let mut run = OnPty::spawn("tests/color.gooey", &[("COLORTERM", "truecolor")]);
    // #6c9cff as a 24-bit background, not its nearest 256-colour index.
    let drawn = run.wait_for(0, b"48;2;108;156;255");
    let _ = run.child.kill();
    let _ = run.child.wait();
    assert!(drawn, "no 24-bit background:\n{:?}", run.dump());
}

/// A scratch directory for one test, removed when it drops.
struct Scratch(std::path::PathBuf);

impl Scratch {
    fn new(name: &str) -> Scratch {
        let d = std::env::temp_dir().join(format!("gooey-cli-{}-{name}", std::process::id()));
        let _ = std::fs::remove_dir_all(&d);
        std::fs::create_dir_all(&d).unwrap();
        Scratch(d)
    }
}

impl Drop for Scratch {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

/// gooey with `HOME` and the per-user directories inside `home`, so
/// nothing reaches the real user's settings or registration.
fn gooey_at(home: &std::path::Path, args: &[&str], envs: &[(&str, &std::ffi::OsStr)]) -> Output {
    let mut cmd = Command::new(env!("CARGO_BIN_EXE_gooey"));
    cmd.args(args)
        .current_dir(env!("CARGO_MANIFEST_DIR"))
        .stdin(Stdio::null())
        .env("HOME", home)
        .env("XDG_CONFIG_HOME", home.join("config"))
        .env("XDG_DATA_HOME", home.join("data"))
        .env("APPDATA", home.join("config"));
    for (k, v) in envs {
        cmd.env(k, v);
    }
    cmd.output().unwrap()
}

#[test]
fn settings_forget_removes_the_remembered_engine() {
    let home = Scratch::new("forget");
    // Nothing remembered yet: still fine.
    let out = gooey_at(&home.0, &["settings", "--forget"], &[]);
    let err = String::from_utf8_lossy(&out.stderr);
    assert_eq!(out.status.code(), Some(0), "{err}");
    let engine = home.0.join("config").join("gooey").join("engine");
    std::fs::create_dir_all(engine.parent().unwrap()).unwrap();
    std::fs::write(&engine, "web\n").unwrap();
    let out = gooey_at(&home.0, &["settings", "--forget"], &[]);
    let err = String::from_utf8_lossy(&out.stderr);
    assert_eq!(out.status.code(), Some(0), "{err}");
    assert!(!engine.exists());
}

/// A console-only gooey refuses what needs a window, naming the console
/// engine, and registers nothing.
#[cfg(not(feature = "gui"))]
#[test]
fn without_the_gui_the_window_commands_are_usage_errors() {
    let home = Scratch::new("nogui");
    for args in [&["--engine", "web", HELLO][..], &["--picker", HELLO]] {
        let out = gooey_at(&home.0, args, &[]);
        assert_eq!(out.status.code(), Some(2), "{args:?}");
        let err = String::from_utf8_lossy(&out.stderr);
        assert!(err.contains("--engine console"), "{args:?}: {err}");
    }
    for args in [["register"], ["unregister"]] {
        let out = gooey_at(&home.0, &args, &[]);
        assert_eq!(out.status.code(), Some(2), "{args:?}");
        let err = String::from_utf8_lossy(&out.stderr);
        assert!(err.contains("no GUI"), "{args:?}: {err}");
    }
    assert!(!home.0.join("data").exists(), "registration files written");
}

/// A fake program `name` in `bin` that appends its name and each argument
/// in brackets, one line per run, to `out`.
#[cfg(all(feature = "gui", target_os = "linux"))]
fn recorder(bin: &std::path::Path, name: &str, out: &std::path::Path) {
    use std::os::unix::fs::PermissionsExt;
    std::fs::create_dir_all(bin).unwrap();
    let p = bin.join(name);
    std::fs::write(
        &p,
        format!(
            "#!/bin/sh\n{{ printf '%s' '{name}'; for a in \"$@\"; do printf ' [%s]' \"$a\"; done; echo; }} >> '{}'\n",
            out.display()
        ),
    )
    .unwrap();
    std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o755)).unwrap();
}

#[cfg(all(feature = "gui", target_os = "linux"))]
#[test]
fn engine_web_without_a_desktop_names_console() {
    let out = Command::new(env!("CARGO_BIN_EXE_gooey"))
        .args(["--engine", "web", HELLO])
        .current_dir(env!("CARGO_MANIFEST_DIR"))
        .env_remove("DISPLAY")
        .env_remove("WAYLAND_DISPLAY")
        .stdin(Stdio::null())
        .output()
        .unwrap();
    assert_eq!(out.status.code(), Some(2));
    let err = String::from_utf8_lossy(&out.stderr);
    assert!(err.contains("--engine console"), "{err}");
}

/// `register` twice, then `unregister` twice, through the binary, with
/// the desktop's tools faked on `PATH`.
#[cfg(all(feature = "gui", target_os = "linux"))]
#[test]
fn register_and_unregister_on_linux() {
    let home = Scratch::new("register");
    let bin = home.0.join("bin");
    let log = home.0.join("log");
    for tool in [
        "update-mime-database",
        "update-desktop-database",
        "xdg-mime",
    ] {
        recorder(&bin, tool, &log);
    }
    let path = std::ffi::OsString::from(format!("{}:/usr/bin:/bin", bin.display()));
    let run = |args: &[&str]| {
        let out = gooey_at(&home.0, args, &[("PATH", &path)]);
        let err = String::from_utf8_lossy(&out.stderr);
        assert_eq!(out.status.code(), Some(0), "{args:?}: {err}");
    };
    run(&["register"]);
    run(&["register"]);
    let desktop = home.0.join("data/applications/gooey.desktop");
    let entry = std::fs::read_to_string(&desktop).unwrap();
    let exe = std::path::Path::new(env!("CARGO_BIN_EXE_gooey"))
        .canonicalize()
        .unwrap();
    let exec = format!("\nExec={} --picker %f\n", exe.display());
    assert!(entry.contains(&exec), "{entry}");
    assert!(home.0.join("data/mime/packages/gooey.xml").is_file());
    let logged = std::fs::read_to_string(&log).unwrap();
    let default = "xdg-mime [default] [gooey.desktop] [application/x-gooey]";
    assert_eq!(logged.matches(default).count(), 2, "{logged}");
    run(&["unregister"]);
    run(&["unregister"]);
    assert!(!desktop.exists());
    assert!(!home.0.join("data/mime/packages/gooey.xml").exists());
}

/// `--picker` with Console remembered starts the terminal at once, with
/// this executable and the document's absolute path, spaces and all.
#[cfg(all(feature = "gui", target_os = "linux"))]
#[test]
fn picker_with_console_remembered_starts_a_terminal() {
    let home = Scratch::new("picker");
    let config = home.0.join("config").join("gooey");
    std::fs::create_dir_all(&config).unwrap();
    std::fs::write(config.join("engine"), "console\n").unwrap();
    let docs = home.0.join("my docs");
    std::fs::create_dir_all(&docs).unwrap();
    let doc = docs.join("größe doc.gooey");
    std::fs::write(&doc, "<Gooey/>").unwrap();
    let bin = home.0.join("bin");
    let log = home.0.join("log");
    recorder(&bin, "fake-term", &log);
    let out = Command::new(env!("CARGO_BIN_EXE_gooey"))
        .args(["--picker", "größe doc.gooey"])
        .current_dir(&docs)
        .env("XDG_CONFIG_HOME", home.0.join("config"))
        .env("TERMINAL", bin.join("fake-term"))
        .stdin(Stdio::null())
        .output()
        .unwrap();
    let err = String::from_utf8_lossy(&out.stderr);
    assert_eq!(out.status.code(), Some(0), "{err}");
    // The terminal runs on after gooey exits.
    let deadline = std::time::Instant::now() + std::time::Duration::from_secs(10);
    let logged = loop {
        let logged = std::fs::read_to_string(&log).unwrap_or_default();
        if logged.ends_with('\n') || std::time::Instant::now() > deadline {
            break logged;
        }
        std::thread::sleep(std::time::Duration::from_millis(50));
    };
    let exe = std::path::Path::new(env!("CARGO_BIN_EXE_gooey"))
        .canonicalize()
        .unwrap();
    assert_eq!(
        logged,
        format!("fake-term [-e] [{}] [{}]\n", exe.display(), doc.display())
    );
}
