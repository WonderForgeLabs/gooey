//! The built binary, run as a user would, with no terminal.

use std::process::{Command, Output, Stdio};

/// gooey with a home and a cache of the tests' own, empty when they begin, so
/// that no test finds packs an earlier run compiled, or leaves any in the real
/// ones. Windows does not take its cache directory from the environment.
fn command() -> Command {
    static EMPTIED: std::sync::Once = std::sync::Once::new();
    let home = std::path::Path::new(env!("CARGO_TARGET_TMPDIR")).join("gooey-cli-home");
    EMPTIED.call_once(|| {
        let _ = std::fs::remove_dir_all(&home);
        std::fs::create_dir_all(&home).unwrap();
    });
    let mut cmd = Command::new(env!("CARGO_BIN_EXE_gooey"));
    cmd.env("HOME", &home)
        .env("XDG_CACHE_HOME", home.join("cache"));
    cmd
}

fn gooey(args: &[&str]) -> Output {
    command()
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

/// `err` holds `escaped` and no raw control: a terminal reading it moves
/// no cursor, sets no title and rings no bell.
fn assert_escaped(err: &[u8], escaped: &str) {
    let text = String::from_utf8_lossy(err);
    assert!(text.contains(escaped), "{escaped} not in {text:?}");
    let raw = text
        .chars()
        .find(|&c| c != '\n' && (c.is_control() || c == '\u{fffd}'));
    assert_eq!(raw, None, "a raw control in {text:?}");
}

#[test]
fn an_argument_with_an_escape_is_escaped_in_the_usage_error() {
    let out = gooey(&["--bad\x1b[2J\x07"]);
    assert_eq!(out.status.code(), Some(2));
    assert_escaped(&out.stderr, r"unknown option --bad\x1b[2J\x07");
}

#[test]
fn a_file_name_with_an_escape_is_escaped_in_the_usage_error() {
    let out = gooey(&["missing\x1b]0;pwn\x07\r.gooey"]);
    assert_eq!(out.status.code(), Some(2));
    assert_escaped(&out.stderr, r"missing\x1b]0;pwn\x07\x0d.gooey");
}

/// The player's own stderr on `--check` reaches the terminal escaped: a
/// template error quotes the document's text, here a C1 CSI (XML refuses
/// a character reference to ESC, not to U+009B).
#[test]
fn check_escapes_the_players_stderr() {
    let dir = Scratch::new("check-c1");
    let doc = dir.0.join("c1.gooey");
    std::fs::write(
        &doc,
        r#"<Gooey xmlns="wonderforge.io/gooey/2026"><Text>{{.X&#x9b;[2J}}</Text></Gooey>"#,
    )
    .unwrap();
    let out = gooey(&["--check", doc.to_str().unwrap()]);
    assert_eq!(
        out.status.code(),
        Some(1),
        "{}",
        String::from_utf8_lossy(&out.stderr)
    );
    assert_escaped(&out.stderr, r"\u009b[2J");
}

/// A document the player cannot read, named with an ESC: the player's
/// error names it, escaped on the way out. Root reads any file, so the
/// test says so and checks nothing there.
#[cfg(unix)]
#[test]
fn check_escapes_an_unreadable_documents_name() {
    use std::os::unix::fs::PermissionsExt;
    // SAFETY: geteuid only reads this process's effective user id.
    if unsafe { libc::geteuid() } == 0 {
        eprintln!("skipped: root reads a mode 000 file");
        return;
    }
    let dir = Scratch::new("check-mode000");
    let doc = dir.0.join("secret\x1b[2J.gooey");
    std::fs::write(&doc, "<Gooey/>").unwrap();
    std::fs::set_permissions(&doc, std::fs::Permissions::from_mode(0o000)).unwrap();
    let out = gooey(&["--check", doc.to_str().unwrap()]);
    assert_eq!(
        out.status.code(),
        Some(1),
        "{}",
        String::from_utf8_lossy(&out.stderr)
    );
    assert_escaped(&out.stderr, r"secret\x1b[2J.gooey");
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
    /// What is written here is typed.
    keys: std::fs::File,
}

#[cfg(unix)]
impl OnPty {
    /// Starts gooey on `doc` (relative to this crate) with `envs` added to
    /// the test's environment.
    fn spawn(doc: &str, envs: &[(&str, &str)]) -> Self {
        Self::spawn_with(&[doc], envs)
    }

    /// Starts gooey with `args`.
    fn spawn_with(args: &[&str], envs: &[(&str, &str)]) -> Self {
        Self::spawn_logging(args, envs, None)
    }

    /// Starts gooey with `args`, and its stderr in `log` if there is one.
    fn spawn_logging(args: &[&str], envs: &[(&str, &str)], log: Option<std::fs::File>) -> Self {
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
        let keys = std::fs::File::from(master.try_clone().unwrap());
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
        let child = command()
            .args(args)
            .current_dir(env!("CARGO_MANIFEST_DIR"))
            .env("TERM", "xterm-256color")
            .envs(envs.iter().copied())
            .stdin(tty())
            .stdout(tty())
            .stderr(log.map_or_else(tty, Stdio::from))
            .spawn()
            .unwrap();
        OnPty {
            child,
            screen,
            slave,
            keys,
        }
    }

    fn len(&self) -> usize {
        self.screen.lock().unwrap().len()
    }

    fn shown(&self, from: usize, s: &[u8]) -> bool {
        let screen = self.screen.lock().unwrap();
        screen.len() >= from && screen[from..].windows(s.len()).any(|w| w == s)
    }

    /// Waits up to two minutes for `s` to appear at or after byte `from`.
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

    /// Makes the terminal `cols` wide.
    fn resize(&self, cols: u16) {
        use std::os::fd::AsRawFd;
        let size = libc::winsize {
            ws_row: 30,
            ws_col: cols,
            ws_xpixel: 0,
            ws_ypixel: 0,
        };
        // SAFETY: slave is an open terminal and size a valid winsize.
        let set = unsafe { libc::ioctl(self.slave.as_raw_fd(), libc::TIOCSWINSZ, &raw const size) };
        assert_eq!(set, 0, "TIOCSWINSZ: {}", std::io::Error::last_os_error());
    }

    /// Waits up to a minute for gooey to end by itself.
    fn ended(&mut self) -> std::process::ExitStatus {
        use std::time::{Duration, Instant};
        let end = Instant::now() + Duration::from_secs(60);
        loop {
            if let Some(s) = self.child.try_wait().unwrap() {
                return s;
            }
            if Instant::now() > end {
                let _ = self.child.kill();
                panic!("gooey did not exit:\n{}", self.dump());
            }
            std::thread::sleep(Duration::from_millis(20));
        }
    }

    /// The terminal is out of raw mode.
    fn assert_cooked(&self) {
        use std::os::fd::AsRawFd;
        // SAFETY: a zeroed termios is a valid out-value for tcgetattr.
        let mut mode: libc::termios = unsafe { std::mem::zeroed() };
        // SAFETY: slave is an open terminal and mode a valid out-pointer.
        let got = unsafe { libc::tcgetattr(self.slave.as_raw_fd(), &mut mode) };
        assert_eq!(got, 0);
        assert_ne!(mode.c_lflag & libc::ICANON, 0, "the terminal is still raw");
        assert_ne!(
            mode.c_lflag & libc::ECHO,
            0,
            "the terminal still does not echo"
        );
    }

    /// What was written after the alternate screen was left for the last
    /// time: what a user can read once gooey has ended.
    fn after_the_app(&self) -> String {
        const LEAVE: &str = "\x1b[?1049l";
        let all = self.dump();
        let at = all.rfind(LEAVE).expect("the alternate screen was not left");
        all[at + LEAVE.len()..].to_owned()
    }
}

/// [`pack_page`] whose package wants `access`, and `gooey`'s environment
/// with a config directory of the test's own.
#[cfg(unix)]
fn asking_page(name: &str, access: &str) -> Option<(Scratch, String, String)> {
    let body = "<Button Content=\"open\" Click=\"{{p:Read `note.txt` | into .Note}}\"/><Text>it says {{.Note}}.</Text>";
    let (dir, page) = pack_page(name, "fs", body)?;
    let text = std::fs::read_to_string(&page).unwrap();
    let wants = format!("><Want Access=\"{access}\"/></Package>");
    let text = text.replacen(
        "\"/>\n  </Gooey.Packages>",
        &format!("\"{wants}\n  </Gooey.Packages>"),
        1,
    );
    assert!(text.contains(&wants), "{text}");
    std::fs::write(&page, text).unwrap();
    std::fs::create_dir(dir.0.join("docs")).unwrap();
    std::fs::write(dir.0.join("docs").join("note.txt"), "read by the pack").unwrap();
    let home = dir.0.join("home").to_str().unwrap().to_owned();
    Some((dir, page, home))
}

/// A page opened with no --allow asks for what it wants in the terminal,
/// before anything of it runs. A yes gives its packs that, and is
/// remembered until a pack changes or `--forget-access`.
#[cfg(unix)]
#[test]
fn a_page_asks_once_for_what_it_wants() {
    let Some((dir, page, home)) = asking_page("ask-yes", "fs:docs") else {
        return;
    };
    let envs = [("HOME", &home[..]), ("XDG_CONFIG_HOME", &home[..])];
    let docs = dir.0.join("docs").canonicalize().unwrap();
    let line = format!("- read the files in {}", docs.display());
    let opens = |answer: Option<&[u8]>| {
        let mut run = OnPty::spawn_with(&[&page], &envs);
        if let Some(answer) = answer {
            assert!(run.wait_for(0, b"[y/N] "), "{:?}", run.dump());
            assert!(run.shown(0, line.as_bytes()), "{:?}", run.dump());
            // Nothing of the page yet.
            assert!(!run.shown(0, b"it says"), "{:?}", run.dump());
            std::io::Write::write_all(&mut run.keys, answer).unwrap();
        }
        let up = run.wait_for(0, b"it says nothing yet.");
        std::io::Write::write_all(&mut run.keys, b" ").unwrap();
        let read = run.wait_for(0, b"read by the pack.");
        let asked = run.shown(0, b"[y/N]");
        let _ = run.child.kill();
        let _ = run.child.wait();
        assert!(up && read && asked == answer.is_some(), "{:?}", run.dump());
    };
    opens(Some(b"y\n"));
    opens(None);
    let forget = Command::new(env!("CARGO_BIN_EXE_gooey"))
        .args(["settings", "--forget-access"])
        .envs(envs)
        .status();
    assert!(forget.unwrap().success());
    opens(Some(b"yes\n"));
}

/// A page that wants what a pattern would name is not opened: it says so,
/// where a question would promise what no answer could give.
#[cfg(unix)]
#[test]
fn a_page_that_wants_a_pattern_is_an_error() {
    let Some((_dir, page, home)) = asking_page("ask-star", "net:https://*.example.com") else {
        return;
    };
    let envs = [("HOME", &home[..]), ("XDG_CONFIG_HOME", &home[..])];
    let mut run = OnPty::spawn_with(&[&page], &envs);
    let code = run.child.wait().unwrap().code();
    assert!(
        run.wait_for(0, b"a * stands for nothing in net"),
        "{:?}",
        run.dump()
    );
    assert_eq!(code, Some(1));
    assert!(!run.shown(0, b"[y/N]"), "{:?}", run.dump());
}

/// Every user of the machine can call what is served, so what a page was
/// allowed when it was opened does not count there, nor the other way round.
#[cfg(unix)]
#[test]
fn a_page_that_is_served_asks_for_itself() {
    let Some((_dir, page, home)) = asking_page("ask-served", "fs:docs") else {
        return;
    };
    let envs = [("HOME", &home[..]), ("XDG_CONFIG_HOME", &home[..])];
    let serve = ["serve", "--listen", "127.0.0.1:0", &page];
    let on_pty = |args: &[&str], answer: &[u8], then: &[u8]| {
        let mut run = OnPty::spawn_with(args, &envs);
        let asked = run.wait_for(0, b"[y/N] ");
        std::io::Write::write_all(&mut run.keys, answer).unwrap();
        let after = run.wait_for(0, then);
        let _ = run.child.kill();
        let _ = run.child.wait();
        assert!(asked && after, "{args:?}: {:?}", run.dump());
        run.dump()
    };
    // Without a terminal, for a script: what it says, and whether it serves.
    let quietly = || {
        let mut child = Command::new(env!("CARGO_BIN_EXE_gooey"))
            .args(serve)
            .envs(envs)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .spawn()
            .unwrap();
        let mut said = String::new();
        let mut out = std::io::BufReader::new(child.stdout.take().unwrap());
        std::io::BufRead::read_line(&mut out, &mut said).unwrap();
        let _ = child.kill();
        let mut err = String::new();
        std::io::Read::read_to_string(&mut child.stderr.take().unwrap(), &mut err).unwrap();
        let _ = child.wait();
        (said.contains("http://127.0.0.1:"), err)
    };

    on_pty(&[&page], b"y\n", b"it says nothing yet.");
    let (serves, err) = quietly();
    assert!(
        !serves && err.contains("Serve it once in a terminal"),
        "{err}"
    );
    on_pty(&serve, b"n\n", b"so it was not served");
    let question = on_pty(&serve, b"y\n", b"ctrl+c stops this.");
    assert!(question.contains("Every user and program"), "{question:?}");
    let (serves, err) = quietly();
    assert!(serves, "{err}");

    // And that one does not open a page.
    let forget = Command::new(env!("CARGO_BIN_EXE_gooey"))
        .args(["settings", "--forget-access"])
        .envs(envs)
        .status();
    assert!(forget.unwrap().success());
    on_pty(&serve, b"y\n", b"ctrl+c stops this.");
    on_pty(&[&page], b"n\n", b"so it was not opened");
}

/// Anything but a yes opens nothing, and is not remembered as one.
#[cfg(unix)]
#[test]
fn a_page_that_is_not_allowed_is_not_opened() {
    let Some((_dir, page, home)) = asking_page("ask-no", "fs:docs") else {
        return;
    };
    let envs = [("HOME", &home[..]), ("XDG_CONFIG_HOME", &home[..])];
    for answer in [&b"\n"[..], b"no\n"] {
        let mut run = OnPty::spawn_with(&[&page], &envs);
        assert!(run.wait_for(0, b"[y/N] "), "{:?}", run.dump());
        std::io::Write::write_all(&mut run.keys, answer).unwrap();
        let code = run.child.wait().unwrap().code();
        assert!(
            run.wait_for(0, b"page.gooey was not allowed that, so it was not opened"),
            "{:?}",
            run.dump()
        );
        assert_eq!(code, Some(1));
        assert!(!run.shown(0, b"it says"), "{:?}", run.dump());
    }
}

/// `--check` asks nobody: it says what is wrong with what a page wants,
/// and else refuses the pack as it does without a <Want>.
#[cfg(unix)]
#[test]
fn check_reads_what_a_page_wants_and_asks_nobody() {
    for (access, wanted) in [
        ("fs:nowhere", "asks for \"fs:nowhere\": "),
        (
            "sudo",
            "want env:NAME, fs:DIR, net:https://HOST, exec:NAME=PROGRAM or pack:PACKAGE",
        ),
        ("fs:docs", "start gooey with --allow acme/p=fs:DIR"),
    ] {
        let Some((_dir, page, _)) = asking_page("ask-check", access) else {
            return;
        };
        let out = gooey(&["--check", &page]);
        let err = String::from_utf8_lossy(&out.stderr);
        assert_eq!(out.status.code(), Some(1), "{access}: {err}");
        assert!(err.contains(wanted), "{access}: {err}");
    }
}

/// SIGTERM, as `kill` and `timeout` send it, puts the terminal back: the
/// reset reaches the terminal, it leaves raw mode, and gooey exits with
/// 128 + 15.
#[cfg(unix)]
#[test]
fn sigterm_puts_the_terminal_back() {
    let mut run = OnPty::spawn(HELLO, &[]);
    let started = run.wait_for(0, b"WORLD");
    let mark = run.len();
    // SAFETY: a plain kill of the child this test started.
    unsafe { libc::kill(run.child.id() as libc::pid_t, libc::SIGTERM) };
    let status = run.ended();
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
    run.assert_cooked();
}

/// A panic of the host while the document is on the screen: once the
/// terminal is restored it shows the panic's report, its controls
/// escaped, after what the player had written to stderr. The player's
/// thread panics in its question for the size (`panic_for_tests` in
/// main.rs, which release builds lack).
#[cfg(all(unix, debug_assertions))]
#[test]
fn a_host_panic_shows_after_the_terminal_is_restored() {
    const PANIC: &str = "thread 'gooey-player' panicked at";
    let envs = [("GOOEY_TEST_PANIC_AT_COLS", "100"), ("RUST_BACKTRACE", "0")];
    let mut run = OnPty::spawn(HELLO, &envs);
    let started = run.wait_for(0, b"WORLD");
    run.resize(100);
    let status = run.ended();
    assert!(started, "the document never drew:\n{}", run.dump());
    assert_eq!(status.code(), Some(101), "{status}");
    // The last line of the report.
    assert!(run.wait_for(0, b"RUST_BACKTRACE"), "{:?}", run.dump());
    run.assert_cooked();
    let shown = run.after_the_app();
    let panic = shown
        .find(PANIC)
        .unwrap_or_else(|| panic!("no panic to read: {shown:?}\nof {:?}", run.dump()));
    assert_eq!(run.dump().matches(PANIC).count(), 1, "{:?}", run.dump());
    assert!(shown.contains(r"a test's panic \x1b[2J"), "{shown:?}");
    // One line per Go package with an init (GODEBUG=inittrace=1), in the
    // words of the Go runtime that built the player (go.work's version). A
    // Go that words it otherwise fails here with nothing wrong in gooey.
    let guest = shown.find("init internal/");
    assert!(guest.is_some_and(|g| g < panic), "{shown:?}");
}

/// With stderr in a file, nothing there waits for the terminal: the panic is
/// written as it happens, before the player's text, which still comes at the
/// end.
#[cfg(all(unix, debug_assertions))]
#[test]
fn a_host_panic_goes_to_a_log_at_once() {
    let dir = Scratch::new("panic-log");
    let log = dir.0.join("log");
    let envs = [("GOOEY_TEST_PANIC_AT_COLS", "100"), ("RUST_BACKTRACE", "0")];
    let to = std::fs::File::create(&log).unwrap();
    let mut run = OnPty::spawn_logging(&[HELLO], &envs, Some(to));
    let started = run.wait_for(0, b"WORLD");
    run.resize(100);
    let status = run.ended();
    assert!(started, "the document never drew:\n{}", run.dump());
    assert_eq!(status.code(), Some(101), "{status}");
    let log = std::fs::read_to_string(&log).unwrap();
    let panic = log.find("thread 'gooey-player'");
    let guest = log.find("init internal/");
    assert!(panic.is_some() && panic < guest, "{log:?}");
}

/// A load error longer than what gooey keeps of the player's stderr shows
/// its end, which says what is wrong, and how much of it is missing.
#[cfg(unix)]
#[test]
fn a_long_load_error_shows_its_end() {
    let dir = Scratch::new("long-error");
    let doc = dir.0.join("long.gooey");
    let long = "é".repeat(600 << 10);
    std::fs::write(
        &doc,
        format!(
            r#"<Gooey xmlns="wonderforge.io/gooey/2026"><Text>{{{{.X {long}}}}}</Text></Gooey>"#
        ),
    )
    .unwrap();
    let mut run = OnPty::spawn(doc.to_str().unwrap(), &[]);
    let status = run.ended();
    assert_eq!(status.code(), Some(1), "{status}");
    // Two bytes each, 1.2 MB: the start is dropped, in the middle of the
    // quoted path, and the end is the part to read.
    let whole = run.wait_for(0, "é}} is not a valid binding path".as_bytes());
    let shown = run.after_the_app();
    let start: String = shown.chars().take(200).collect();
    assert!(whole, "the end of the error is missing after {start:?}");
    let dropped = start
        .split_once("gooey: the first ")
        .and_then(|(_, rest)| rest.split_once(" bytes of the player's stderr were dropped\r\né"))
        .and_then(|(n, _)| n.parse::<usize>().ok());
    assert!(dropped.is_some_and(|n| n > 100_000), "{start:?}");
    assert!(!shown.contains(r"\x"), "a character was cut: {start:?}");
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

/// A terminal that says it draws sixel, with cells of 10x20 pixels, gets a
/// picture in sixel at that size. gooey asks before it starts the player,
/// which cannot (`gooey_host::terminal::probe`).
#[cfg(unix)]
#[test]
fn a_terminal_that_draws_sixel_gets_the_picture() {
    use std::io::Write;

    // One pixel.
    const PNG: &[u8] = b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR\0\0\0\x01\0\0\0\x01\x08\x02\0\0\0\x90wS\xde\0\0\0\x0cIDATx\x9cc8\xa1\xa1\x01\0\x02\xd4\x01\x19\x05P\x8f\xa4\0\0\0\0IEND\xaeB`\x82";
    let dir = Scratch::new("sixel");
    std::fs::write(dir.0.join("dot.png"), PNG).unwrap();
    let page = dir.0.join("page.gooey");
    std::fs::write(
        &page,
        r#"<Gooey xmlns="wonderforge.io/gooey/2026"><VStack><Image Src="dot.png" Cols="2" Rows="1" HAlign="Start"/></VStack></Gooey>"#,
    )
    .unwrap();
    let mut run = OnPty::spawn(page.to_str().unwrap(), &[]);
    let asked = run.wait_for(0, b"\x1b[c");
    run.keys.write_all(b"\x1b[6;20;10t\x1b[?61;4;22c").unwrap();
    let drawn = run.wait_for(0, b"\x1bP0;1;0q\"1;1;20;20");
    let _ = run.child.kill();
    let _ = run.child.wait();
    assert!(asked, "the terminal was never asked:\n{:?}", run.dump());
    assert!(drawn, "no 20x20 sixel picture:\n{:?}", run.dump());
}

/// A resize of the terminal reaches the page while it runs: WASI sends the
/// player no notice, so it asks the host (`gooey:host/terminal`), and lays
/// the page out again at the new size.
#[cfg(unix)]
#[test]
fn a_resize_lays_the_page_out_again() {
    let mut run = OnPty::spawn("tests/color.gooey", &[]);
    // The page's border fills the window, so its last row is as wide as
    // the window, and is its last row.
    let last = |cols: usize| format!("╰{}╯", "─".repeat(cols - 2)).into_bytes();
    let started = run.wait_for(0, &last(80));
    let mark = run.len();
    run.resize(100);
    let grown = run.wait_for(mark, &last(100));
    let screen = run.screen.lock().unwrap()[mark..].to_vec();
    let rows = 1 + screen.windows(2).filter(|w| w == b"\r\n").count();
    let _ = run.child.kill();
    let _ = run.child.wait();
    assert!(started, "the document never drew:\n{:?}", run.dump());
    assert!(grown, "100 columns were never drawn:\n{:?}", run.dump());
    assert_eq!(rows, 30, "rows drawn after the resize:\n{:?}", run.dump());
}

/// A directory with the pack `pack` and a page holding `body`, which
/// reaches it by the prefix `p`: its Id is `acme/p`. `None` (with a note)
/// when `GOOEY_PACKS_DIR` is unset; with `CI` set, that fails instead. The
/// page has one property, the string `Note`.
fn pack_page(name: &str, pack: &str, body: &str) -> Option<(Scratch, String)> {
    let note = r#"<x:Property Name="Note" Type="string" Default="nothing yet"/>"#;
    pack_page_with(name, pack, note, body)
}

/// [`pack_page`] with the properties `declared`.
fn pack_page_with(name: &str, pack: &str, declared: &str, body: &str) -> Option<(Scratch, String)> {
    use sha2::Digest;
    let Some(packs) = std::env::var_os("GOOEY_PACKS_DIR") else {
        assert!(std::env::var_os("CI").is_none(), "GOOEY_PACKS_DIR is unset");
        eprintln!("skipped: GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it");
        return None;
    };
    let dir = Scratch::new(name);
    let bytes = std::fs::read(std::path::Path::new(&packs).join(format!("{pack}.wasm"))).unwrap();
    std::fs::write(dir.0.join("p.wasm"), &bytes).unwrap();
    let digest: String = sha2::Sha256::digest(&bytes)
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect();
    let page = format!(
        r#"<Gooey xmlns:x="wonderforge.io/gooey/x" xmlns:p="acme/p">
  <Gooey.Packages>
    <Package Id="acme/p" Mode="wasm" Source="p.wasm" Digest="sha256:{digest}"/>
  </Gooey.Packages>
  {declared}
  <VStack>{body}</VStack>
</Gooey>"#
    );
    let file = dir.0.join("page.gooey");
    std::fs::write(&file, page).unwrap();
    let file = file.to_str().unwrap().to_owned();
    Some((dir, file))
}

/// A page cannot give its packs anything: the one who starts gooey does,
/// variable by variable, and a refusal says how.
#[test]
fn a_page_reads_only_the_variables_it_was_allowed() {
    let Some((_dir, page)) = pack_page("env-check", "env", "<Text>{{p:Get `PATH`}}</Text>") else {
        return;
    };
    let check = |args: &[&str]| {
        let out = gooey(&[&["--check"], args, &[&page[..]]].concat());
        let err = String::from_utf8_lossy(&out.stderr).into_owned();
        (out.status.code(), err)
    };
    let (code, err) = check(&[]);
    assert_eq!(code, Some(1), "{err}");
    assert!(
        err.contains("start gooey with --allow acme/p=env:NAME"),
        "{err}"
    );
    let (code, err) = check(&["--allow", "acme/p=env:HOME"]);
    assert_eq!(code, Some(1), "{err}");
    assert!(
        err.contains("\"PATH\" is not a variable this package is allowed to read; allowed: HOME"),
        "{err}"
    );
    let (code, err) = check(&["--allow", "acme/p=env:HOME,PATH"]);
    assert_eq!(code, Some(0), "{err}");
}

#[cfg(unix)]
#[test]
fn an_allowed_variable_shows_on_the_page() {
    let Some((_dir, page)) = pack_page(
        "env-run",
        "env",
        "<Text>it says {{p:Get `GOOEY_TEST_SAYS`}}.</Text>",
    ) else {
        return;
    };
    let args = ["--allow", "acme/p=env:GOOEY_TEST_SAYS", &page];
    let mut run = OnPty::spawn_with(&args, &[("GOOEY_TEST_SAYS", "hello from outside")]);
    let shown = run.wait_for(0, b"it says hello from outside.");
    let _ = run.child.kill();
    let _ = run.child.wait();
    assert!(shown, "{:?}", run.dump());
}

/// The fs pack on a page reads the directory `--allow` names, which need
/// not be the page's.
#[cfg(unix)]
#[test]
fn an_allowed_directory_is_read_on_a_click() {
    let Some((dir, page)) = pack_page(
        "fs-run",
        "fs",
        "<Button Content=\"open\" Click=\"{{p:Read `note.txt` | into .Note}}\"/><Text>it says {{.Note}}.</Text>",
    ) else {
        return;
    };
    let docs = dir.0.join("elsewhere");
    std::fs::create_dir(&docs).unwrap();
    std::fs::write(docs.join("note.txt"), "read by the pack").unwrap();
    let out = gooey(&["--check", &page]);
    let err = String::from_utf8_lossy(&out.stderr).into_owned();
    assert_eq!(out.status.code(), Some(1), "{err}");
    assert!(
        err.contains("reads files, which this package is not allowed to do"),
        "{err}"
    );

    let allow = format!("acme/p=fs:{}", docs.display());
    // The frame after the click redraws only what changed.
    clicked(&page, &allow, "read by the pack.");
}

/// What a click on `page`'s one button puts after "it says ", with
/// `allow` granted. `wanted` is waited for.
#[cfg(unix)]
fn clicked(page: &str, allow: &str, wanted: &str) {
    let mut run = OnPty::spawn_with(&["--allow", allow, page], &[]);
    let up = run.wait_for(0, b"it says nothing yet.");
    std::io::Write::write_all(&mut run.keys, b" ").unwrap();
    let shown = run.wait_for(0, wanted.as_bytes());
    let _ = run.child.kill();
    let _ = run.child.wait();
    assert!(up && shown, "{:?}", run.dump());
}

/// A pack's list goes into a page's own `records` property and shows as
/// rows, a number and a truth among them, and a failure shows beside it.
#[cfg(unix)]
#[test]
fn a_packs_list_fills_the_rows_of_a_page() {
    let Some((dir, page)) = pack_page_with(
        "fs-rows",
        "fs",
        r#"<x:Property Name="Rows" Type="records"/><x:Property Name="RowsError" Type="string"/>"#,
        r#"<Button Content="list" Click="{{p:List `docs` | into .Rows}}"/>
  <Text>rows: {{.RowsError}}.</Text>
  <ItemsView Items="{{.Rows}}" Height="3"><ItemsView.ItemTemplate>
    <Text>{{.name}} has {{.size}}, {{.dir}}</Text>
  </ItemsView.ItemTemplate></ItemsView>"#,
    ) else {
        return;
    };
    let docs = dir.0.join("docs");
    std::fs::create_dir(&docs).unwrap();
    std::fs::write(docs.join("a.txt"), "12345").unwrap();
    let allow = format!("acme/p=fs:{}", dir.0.display());
    let mut run = OnPty::spawn_with(&["--allow", &allow, &page], &[]);
    let up = run.wait_for(0, b"rows: .");
    std::io::Write::write_all(&mut run.keys, b" ").unwrap();
    let listed = run.wait_for(0, b"a.txt has 5, false");
    std::fs::remove_dir_all(&docs).unwrap();
    std::io::Write::write_all(&mut run.keys, b" ").unwrap();
    let failed = run.wait_for(0, b"ERROR: p:List: ");
    let _ = run.child.kill();
    let _ = run.child.wait();
    assert!(
        up && listed && failed,
        "{up} {listed} {failed} {:?}",
        run.dump()
    );
}

#[cfg(unix)]
#[test]
fn an_allowed_command_runs_on_a_click() {
    let Some((_dir, page)) = pack_page(
        "exec-run",
        "exec",
        "<Button Content=\"run\" Click=\"{{p:Run `count` | into .Note}}\"/><Text>it says {{.Note}}.</Text>",
    ) else {
        return;
    };
    clicked(&page, "acme/p=exec:count=expr 40 + 2", "42");
}

/// A program a page runs does not outlive the page when a signal ends
/// gooey, such as the SIGHUP of a terminal window that is closed.
#[cfg(unix)]
#[test]
fn a_signal_ends_the_program_a_page_runs() {
    let Some((dir, page)) = pack_page(
        "exec-signal",
        "exec",
        "<Button Content=\"run\" Click=\"{{p:Run `tick` | into .Note}}\"/><Text>it says {{.Note}}.</Text>",
    ) else {
        return;
    };
    // It grows a file for as long as it runs, and no longer than a minute.
    let (script, ticks) = (dir.0.join("tick.sh"), dir.0.join("ticks"));
    let line = "i=0; while [ $i -lt 600 ]; do i=$((i+1)); echo t >> \"$1\"; sleep 0.1; done";
    std::fs::write(&script, line).unwrap();
    let allow = format!(
        "acme/p=exec:tick=sh {} {}",
        script.display(),
        ticks.display()
    );
    let ticked = || std::fs::metadata(&ticks).map_or(0, |m| m.len());
    for signo in [libc::SIGHUP, libc::SIGTERM] {
        let _ = std::fs::remove_file(&ticks);
        let mut run = OnPty::spawn_with(&["--allow", &allow, &page], &[]);
        assert!(run.wait_for(0, b"it says nothing yet."), "{:?}", run.dump());
        std::io::Write::write_all(&mut run.keys, b" ").unwrap();
        let end = std::time::Instant::now() + std::time::Duration::from_secs(60);
        while ticked() == 0 {
            assert!(std::time::Instant::now() < end, "{:?}", run.dump());
            std::thread::sleep(std::time::Duration::from_millis(20));
        }
        // SAFETY: a plain kill of the child this test started.
        unsafe { libc::kill(run.child.id() as libc::pid_t, signo) };
        assert_eq!(run.ended().code(), Some(128 + signo));
        let left = ticked();
        std::thread::sleep(std::time::Duration::from_secs(1));
        assert_eq!(ticked(), left, "signal {signo}: the program still runs");
    }
}

#[cfg(unix)]
#[test]
fn an_allowed_address_is_fetched_on_a_click() {
    use std::io::{Read, Write};
    let server = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let at = format!("http://{}", server.local_addr().unwrap());
    let body = format!(
        "<Button Content=\"get\" Click=\"{{{{p:Get `{at}/n` | into .Note}}}}\"/><Text>it says {{{{.Note}}}}.</Text>"
    );
    let Some((_dir, page)) = pack_page("net-run", "net", &body) else {
        return;
    };
    std::thread::spawn(move || {
        for stream in server.incoming() {
            let mut stream = stream.unwrap();
            let _ = stream.read(&mut [0; 4096]);
            let _ = stream.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 7\r\n\r\nQUxZvJk");
        }
    });
    clicked(&page, &format!("acme/p=net:{at}"), "QUxZvJk.");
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
        .env("XDG_CACHE_HOME", home.join("cache"))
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

#[test]
fn allow_process_is_for_the_console_engine_only() {
    let out = gooey(&["--engine", "web", "--allow-process", HELLO]);
    assert_eq!(out.status.code(), Some(2));
    let err = String::from_utf8_lossy(&out.stderr);
    assert!(err.contains("console engine only"), "{err}");
}

#[cfg(unix)]
#[test]
fn a_non_utf8_argument_is_a_usage_error() {
    use std::os::unix::ffi::OsStrExt;
    let out = command()
        .arg("--check")
        .arg(std::ffi::OsStr::from_bytes(b"doc\xff.gooey"))
        .stdin(Stdio::null())
        .output()
        .unwrap();
    assert_eq!(out.status.code(), Some(2));
    let err = String::from_utf8_lossy(&out.stderr);
    assert!(err.contains("not valid UTF-8"), "{err}");
    assert!(!err.contains("panicked"), "{err}");
}

/// Every window path ends through gooey's after-`run` exit (spec Surface
/// 4, "Ending the process after `run`"): the exit code and the message
/// gooey printed both survive it, the message once. With no desktop
/// (`DISPLAY` and `WAYLAND_DISPLAY` empty) `run` returns its
/// `gooey_web::Usage` before any window opens, so the run is exit 2 and
/// names the console engine. Linux only: elsewhere there is always a
/// desktop, and the window would open.
#[cfg(all(feature = "gui", target_os = "linux"))]
#[test]
fn a_window_run_ends_with_its_code_and_its_message() {
    let home = Scratch::new("window-exit");
    let none = std::ffi::OsStr::new("");
    for args in [&["--engine", "web", HELLO][..], &["--picker", HELLO]] {
        let out = gooey_at(
            &home.0,
            args,
            &[("DISPLAY", none), ("WAYLAND_DISPLAY", none)],
        );
        let err = String::from_utf8_lossy(&out.stderr);
        assert_eq!(out.status.code(), Some(2), "{args:?}: {err}");
        assert_eq!(err.matches("gooey: ").count(), 1, "{args:?}: {err}");
        assert!(err.contains("--engine console"), "{args:?}: {err}");
    }
}
