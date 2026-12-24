//! The console engine from a double-click: a terminal that runs
//! `<gooey> <file>` and stays open when that run fails
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surface 6), and on
//! Windows the console Explorer gives `--picker` (Surface 4). Each
//! platform's command is built by a plain function, so every one is tested
//! on Linux.
// The console-only build (no `gui`) starts no terminal, but keeps this
// code and its tests.
#![cfg_attr(not(feature = "gui"), allow(dead_code))]

use std::io;
use std::path::Path;

/// Starts a terminal of its own running `exe file` (both absolute) and
/// returns without waiting for it.
pub fn console(exe: &Path, file: &Path) -> io::Result<()> {
    imp::console(exe, file)
}

/// The shell text that keeps a terminal open after a failed run.
#[cfg(any(test, unix))]
mod sh {
    macro_rules! after {
        () => {
            r#"c=$?; [ $c -eq 0 ] || { printf '\ngooey exited with code %s. Press Enter to close.\n' "$c"; read _; }; exit $c"#
        };
    }

    /// After a command: on a non-zero exit, say so and wait for Enter;
    /// then exit with the command's code. The macOS script's tail.
    #[cfg_attr(not(target_os = "macos"), allow(dead_code))]
    pub const AFTER: &str = after!();

    /// `sh -c HOLD exe file`: runs `exe file`, the paths as positional
    /// arguments, never parsed as shell text, then [`AFTER`]. Linux's.
    #[cfg_attr(not(all(unix, not(target_os = "macos"))), allow(dead_code))]
    pub const HOLD: &str = concat!(r#""$0" "$1"; "#, after!());
}

#[cfg(all(unix, not(target_os = "macos")))]
mod imp {
    use std::io;
    use std::path::Path;
    use std::process::{Command, Stdio};

    pub fn console(exe: &Path, file: &Path) -> io::Result<()> {
        let terminal = std::env::var_os("TERMINAL");
        let path = std::env::var_os("PATH");
        let mut notes = Vec::new();
        let mut note = |n: String| {
            eprintln!("gooey: {n}");
            notes.push(n);
        };
        let argv =
            super::linux::terminal_argv(terminal.as_deref(), path.as_deref(), exe, file, &mut note);
        let Some(argv) = argv else {
            return Err(io::Error::new(
                io::ErrorKind::NotFound,
                super::linux::no_terminal(&notes),
            ));
        };
        Command::new(&argv[0])
            .args(&argv[1..])
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .map(drop)
    }
}

/// Linux and the other XDG desktops: the first terminal there is.
#[cfg(any(all(test, unix), all(unix, not(target_os = "macos"))))]
mod linux {
    use std::ffi::{OsStr, OsString};
    use std::os::unix::fs::PermissionsExt;
    use std::path::{Path, PathBuf};

    /// The terminals tried after `$TERMINAL`, in order.
    pub const TERMINALS: &[&str] = &[
        "x-terminal-emulator",
        "gnome-terminal",
        "ptyxis",
        "kgx",
        "konsole",
        "xterm",
    ];

    /// What comes before the command, by the terminal's base name; None
    /// for a terminal not in the table, whose `-e` might take one
    /// shell-parsed string and run a hostile file name as shell.
    pub fn command_flag(terminal: &Path) -> Option<&'static str> {
        let name = terminal.file_name().and_then(OsStr::to_str)?;
        KNOWN
            .iter()
            .find(|(n, _)| *n == name)
            .map(|(_, flag)| *flag)
    }

    /// Every terminal gooey can pass a file to, with the flag before the
    /// command.
    const KNOWN: &[(&str, &str)] = &[
        ("gnome-terminal", "--"),
        ("ptyxis", "--"),
        ("kgx", "--"),
        ("xfce4-terminal", "-x"),
        ("mate-terminal", "-x"),
        ("tilix", "-x"),
        ("x-terminal-emulator", "-e"),
        ("konsole", "-e"),
        ("xterm", "-e"),
    ];

    /// The error when no terminal is found: the terminals gooey looks
    /// for, every one `$TERMINAL` may name, then the `notes`
    /// [`terminal_argv`] gave (a skipped `$TERMINAL`).
    pub fn no_terminal(notes: &[String]) -> String {
        let known: Vec<&str> = KNOWN.iter().map(|(n, _)| *n).collect();
        let mut msg = format!(
            "no terminal found: install one of {}, or set $TERMINAL to one of {}",
            TERMINALS.join(", "),
            known.join(", ")
        );
        for n in notes {
            msg.push_str("; ");
            msg.push_str(n);
        }
        msg
    }

    /// The command line that opens a terminal running `exe file` through
    /// [`super::sh::HOLD`]: the first that exists of `terminal`
    /// (`$TERMINAL`, used only when [`command_flag`] knows it; else
    /// skipped with a `note`) and [`TERMINALS`] on `path`. None: no
    /// terminal is installed.
    pub fn terminal_argv(
        terminal: Option<&OsStr>,
        path: Option<&OsStr>,
        exe: &Path,
        file: &Path,
        note: &mut dyn FnMut(String),
    ) -> Option<Vec<OsString>> {
        let terminal = terminal.filter(|t| !t.is_empty()).filter(|t| {
            let known = command_flag(Path::new(t)).is_some();
            if !known {
                note(format!(
                    "$TERMINAL ({}) is not a terminal gooey knows how to pass a file to; skipped",
                    gooey_host::escape::path(Path::new(t))
                ));
            }
            known
        });
        let found = terminal
            .into_iter()
            .chain(TERMINALS.iter().map(OsStr::new))
            .find_map(|t| find(t, path))?;
        let flag = command_flag(&found)?;
        Some(vec![
            found.into_os_string(),
            flag.into(),
            "sh".into(),
            "-c".into(),
            super::sh::HOLD.into(),
            exe.into(),
            file.into(),
        ])
    }

    /// `name` as an executable file: a path as it is, a bare name on
    /// `path`.
    fn find(name: &OsStr, path: Option<&OsStr>) -> Option<PathBuf> {
        let name = Path::new(name);
        if name.components().count() > 1 {
            return executable(name).then(|| name.to_path_buf());
        }
        std::env::split_paths(path?)
            .map(|dir| dir.join(name))
            .find(|p| executable(p))
    }

    fn executable(p: &Path) -> bool {
        std::fs::metadata(p).is_ok_and(|m| m.is_file() && m.permissions().mode() & 0o111 != 0)
    }
}

/// Whether [`free_explorer_console`] released this process's console.
#[cfg(windows)]
static FREED: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

/// Releases the console Explorer gave this process, which started it as
/// a console program; one shared with a shell (more than this process
/// attached) stays. The three standard handles are then null: a child
/// started with them inherited, and no explicit `Stdio`, gets no
/// `STARTF_USESTDHANDLES`, so a `CREATE_NEW_CONSOLE` child gets its own
/// console's handles; and writes to them go nowhere.
#[cfg(windows)]
pub fn free_explorer_console() {
    use windows_sys::Win32::System::Console::{
        FreeConsole, GetConsoleProcessList, STD_ERROR_HANDLE, STD_INPUT_HANDLE, STD_OUTPUT_HANDLE,
        SetStdHandle,
    };
    let mut ids = [0u32; 2];
    // SAFETY: ids holds two process ids; the call writes at most that.
    let attached = unsafe { GetConsoleProcessList(ids.as_mut_ptr(), ids.len() as u32) };
    if attached != 1 {
        return;
    }
    // SAFETY: the console is this process's alone; a null standard handle
    // is "none".
    unsafe {
        FreeConsole();
        for std in [STD_INPUT_HANDLE, STD_OUTPUT_HANDLE, STD_ERROR_HANDLE] {
            SetStdHandle(std, std::ptr::null_mut());
        }
    }
    FREED.store(true, std::sync::atomic::Ordering::SeqCst);
}

/// Whether gooey's own messages must go to [`message_box`].
#[cfg(windows)]
pub fn console_freed() -> bool {
    FREED.load(std::sync::atomic::Ordering::SeqCst)
}

/// `msg` in an error message box captioned Gooey.
#[cfg(windows)]
pub fn message_box(msg: &str) {
    use windows_sys::Win32::UI::WindowsAndMessaging::{MB_ICONERROR, MB_OK, MessageBoxW};
    let wide = |s: &str| -> Vec<u16> { s.encode_utf16().chain(std::iter::once(0)).collect() };
    let (text, caption) = (wide(msg), wide("Gooey"));
    // SAFETY: both strings are NUL-terminated; no owner window.
    unsafe {
        MessageBoxW(
            std::ptr::null_mut(),
            text.as_ptr(),
            caption.as_ptr(),
            MB_OK | MB_ICONERROR,
        )
    };
}

#[cfg(windows)]
mod imp {
    use std::io;
    use std::os::windows::process::CommandExt;
    use std::path::Path;
    use std::process::Command;
    use windows_sys::Win32::System::Console::{
        GetStdHandle, STD_ERROR_HANDLE, STD_INPUT_HANDLE, STD_OUTPUT_HANDLE, SetStdHandle,
    };
    use windows_sys::Win32::System::Threading::CREATE_NEW_CONSOLE;

    pub fn console(exe: &Path, file: &Path) -> io::Result<()> {
        let root = std::env::var_os("SystemRoot")
            .ok_or_else(|| io::Error::other("SystemRoot is not set, so cmd.exe is not found"))?;
        let cmd = super::windows::Console::new(Path::new(&root), exe, file);
        let mut command = Command::new(&cmd.program);
        command
            .raw_arg(cmd.line)
            .envs(cmd.env)
            .creation_flags(CREATE_NEW_CONSOLE);
        // No Stdio, and null standard handles for the spawn: std then sets
        // no STARTF_USESTDHANDLES, and the child gets its new console's
        // handles, even when this process shares a shell's console (whose
        // handles it would otherwise pass on, leaving the window blank).
        // The shell's handles come back once the child has started.
        let stds = [STD_INPUT_HANDLE, STD_OUTPUT_HANDLE, STD_ERROR_HANDLE];
        // SAFETY: GetStdHandle and SetStdHandle take any of the three ids;
        // null is "none", and each saved handle is put back unchanged.
        let saved = stds.map(|std| unsafe { GetStdHandle(std) });
        for std in stds {
            unsafe { SetStdHandle(std, std::ptr::null_mut()) };
        }
        let spawned = command.spawn();
        for (std, handle) in stds.into_iter().zip(saved) {
            unsafe { SetStdHandle(std, handle) };
        }
        spawned.map(drop)
    }
}

#[cfg(any(test, windows))]
mod windows {
    use std::ffi::OsString;
    use std::path::{Path, PathBuf};

    /// `cmd.exe`'s command line: `/d` skips AutoRun, `/s` strips exactly
    /// the outer quotes, and delayed expansion (`/v:on`, `!VAR!`) puts the
    /// paths in after the line is parsed, without processing them again,
    /// so a path holding `!`, `^`, `%` or `&` stays itself. On a non-zero
    /// exit it says so and waits for a key.
    pub const LINE: &str = r#"/d /v:on /s /c ""!GOOEY_EXE!" "!GOOEY_FILE!" || (echo gooey exited with code !errorlevel!. & pause)""#;

    /// How the console run starts: `cmd.exe` by absolute path (a bare
    /// name would be searched for in gooey's own directory first), the
    /// fixed [`LINE`], and the paths only in the environment.
    pub struct Console {
        pub program: PathBuf,
        pub line: &'static str,
        pub env: [(&'static str, OsString); 2],
    }

    impl Console {
        pub fn new(system_root: &Path, exe: &Path, file: &Path) -> Console {
            Console {
                program: system_root.join("System32").join("cmd.exe"),
                line: LINE,
                env: [("GOOEY_EXE", exe.into()), ("GOOEY_FILE", file.into())],
            }
        }
    }
}

#[cfg(target_os = "macos")]
mod imp {
    use std::hash::{BuildHasher, Hasher};
    use std::io::{self, Write};
    use std::os::unix::fs::OpenOptionsExt;
    use std::path::Path;
    use std::process::Command;

    pub fn console(exe: &Path, file: &Path) -> io::Result<()> {
        let utf8 = |p: &Path| {
            p.to_str().map(str::to_owned).ok_or_else(|| {
                io::Error::new(
                    io::ErrorKind::InvalidInput,
                    format!("{} is not valid UTF-8", gooey_host::escape::path(p)),
                )
            })
        };
        let text = super::macos::command_script(&utf8(exe)?, &utf8(file)?);
        let (script, mut out) = create()?;
        if let Err(e) = out.write_all(text.as_bytes()) {
            let _ = std::fs::remove_file(&script);
            return Err(e);
        }
        drop(out);
        let status = Command::new("open")
            .args(["-a", "Terminal"])
            .arg(&script)
            .status();
        match status {
            Ok(s) if s.success() => Ok(()),
            other => {
                let _ = std::fs::remove_file(&script);
                Err(match other {
                    Ok(s) => io::Error::other(format!("open -a Terminal failed ({s})")),
                    Err(e) => e,
                })
            }
        }
    }

    /// A new `$TMPDIR/gooey-<random>.command`, mode 0700.
    fn create() -> io::Result<(std::path::PathBuf, std::fs::File)> {
        let dir = std::env::temp_dir();
        loop {
            let n = std::collections::hash_map::RandomState::new()
                .build_hasher()
                .finish();
            let path = dir.join(format!("gooey-{n:016x}.command"));
            match std::fs::OpenOptions::new()
                .write(true)
                .create_new(true)
                .mode(0o700)
                .open(&path)
            {
                Ok(f) => return Ok((path, f)),
                Err(e) if e.kind() == io::ErrorKind::AlreadyExists => continue,
                Err(e) => return Err(e),
            }
        }
    }
}

#[cfg(any(test, target_os = "macos"))]
mod macos {
    /// `s` as one word of a POSIX shell command line.
    pub fn sh_quote(s: &str) -> String {
        format!("'{}'", s.replace('\'', r"'\''"))
    }

    /// The `.command` script Terminal runs: it removes itself, runs
    /// `exe file`, and on a non-zero exit says so and waits for Enter.
    pub fn command_script(exe: &str, file: &str) -> String {
        format!(
            "#!/bin/sh\nrm -- \"$0\"\n{} {}; {}\n",
            sh_quote(exe),
            sh_quote(file),
            super::sh::AFTER
        )
    }
}

#[cfg(not(any(unix, windows)))]
mod imp {
    use std::io;
    use std::path::Path;

    pub fn console(_exe: &Path, _file: &Path) -> io::Result<()> {
        Err(io::Error::other(
            "starting a terminal is supported on Linux, Windows and macOS only",
        ))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn windows_console_command_line() {
        let exe = Path::new(r"C:\Program Files\Gooey\gooey.exe");
        let file = Path::new(r"C:\Users\zoë\50% off! ^caret & co.gooey");
        let cmd = windows::Console::new(Path::new(r"C:\Windows"), exe, file);
        assert_eq!(
            cmd.program,
            Path::new(r"C:\Windows").join("System32").join("cmd.exe")
        );
        assert_eq!(
            cmd.line,
            r#"/d /v:on /s /c ""!GOOEY_EXE!" "!GOOEY_FILE!" || (echo gooey exited with code !errorlevel!. & pause)""#
        );
        // The paths travel only as variables, unchanged, never in the line.
        assert_eq!(
            cmd.env,
            [("GOOEY_EXE", exe.into()), ("GOOEY_FILE", file.into())]
        );
        assert!(!cmd.line.contains("zoë"));
    }

    #[test]
    fn macos_command_script_quotes_and_removes_itself() {
        let script = macos::command_script(
            "/Users/zoë/Applications/Gooey.app/Contents/MacOS/gooey",
            "/Users/zoë/My Docs/it's $HOME.gooey",
        );
        assert_eq!(
            script,
            concat!(
                "#!/bin/sh\n",
                "rm -- \"$0\"\n",
                "'/Users/zoë/Applications/Gooey.app/Contents/MacOS/gooey' '/Users/zoë/My Docs/it'\\''s $HOME.gooey'; ",
                "c=$?; [ $c -eq 0 ] || { printf '\\ngooey exited with code %s. Press Enter to close.\\n' \"$c\"; read _; }; exit $c\n",
            )
        );
    }

    /// A program in a fresh directory that writes each argument in
    /// brackets to `args` there, then exits with `code`.
    #[cfg(unix)]
    fn program(name: &str, code: i32) -> (std::path::PathBuf, std::path::PathBuf) {
        use std::os::unix::fs::PermissionsExt;
        let dir = std::env::temp_dir().join(format!("gooey-launch-{}-{name}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let prog = dir.join("my prog");
        std::fs::write(
            &prog,
            format!(
                "#!/bin/sh\nfor a in \"$@\"; do printf '[%s]' \"$a\"; done > '{}'\nexit {code}\n",
                dir.join("args").display()
            ),
        )
        .unwrap();
        std::fs::set_permissions(&prog, std::fs::Permissions::from_mode(0o755)).unwrap();
        (dir, prog)
    }

    /// A file name that a shell would take apart.
    #[cfg(unix)]
    const AWKWARD: &str = "/tmp/it's a \"doc\" $(echo x) `x`.gooey";

    /// The script, run by `sh`: it is gone afterwards, and the program
    /// got the file as one argument, unchanged.
    #[cfg(unix)]
    #[test]
    fn macos_command_script_runs_under_sh() {
        let (dir, prog) = program("script", 0);
        let script = dir.join("gooey-test.command");
        std::fs::write(
            &script,
            macos::command_script(prog.to_str().unwrap(), AWKWARD),
        )
        .unwrap();
        let out = std::process::Command::new("sh")
            .arg(&script)
            .stdin(std::process::Stdio::null())
            .output()
            .unwrap();
        assert!(out.status.success());
        assert!(out.stdout.is_empty(), "{:?}", out.stdout);
        assert!(!script.exists(), "the script did not remove itself");
        let args = std::fs::read_to_string(dir.join("args")).unwrap();
        assert_eq!(args, format!("[{AWKWARD}]"));
        std::fs::remove_dir_all(&dir).unwrap();
    }

    /// `sh -c HOLD prog file`, as a terminal runs it: a zero exit ends at
    /// once and says nothing; a non-zero one prints its code and waits
    /// for Enter, then exits with that code.
    #[cfg(unix)]
    #[test]
    fn a_failed_console_run_waits_for_enter() {
        use std::io::Write;
        use std::process::{Command, Stdio};
        use std::time::{Duration, Instant};
        let hold = |prog: &Path| {
            Command::new("sh")
                .args(["-c", sh::HOLD])
                .arg(prog)
                .arg(AWKWARD)
                .stdin(Stdio::piped())
                .stdout(Stdio::piped())
                .spawn()
                .unwrap()
        };

        let (dir, prog) = program("ok", 0);
        // stdin stays open: a read would block, and none happens.
        let out = hold(&prog).wait_with_output().unwrap();
        assert_eq!(out.status.code(), Some(0));
        assert!(out.stdout.is_empty(), "{:?}", out.stdout);
        let args = std::fs::read_to_string(dir.join("args")).unwrap();
        assert_eq!(args, format!("[{AWKWARD}]"));
        std::fs::remove_dir_all(&dir).unwrap();

        let (dir, prog) = program("fail", 3);
        let mut child = hold(&prog);
        let start = Instant::now();
        while start.elapsed() < Duration::from_millis(500) {
            assert!(child.try_wait().unwrap().is_none(), "ended without Enter");
            std::thread::sleep(Duration::from_millis(20));
        }
        child.stdin.take().unwrap().write_all(b"\n").unwrap();
        let out = child.wait_with_output().unwrap();
        assert_eq!(out.status.code(), Some(3));
        assert_eq!(
            String::from_utf8_lossy(&out.stdout),
            "\ngooey exited with code 3. Press Enter to close.\n"
        );
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[cfg(unix)]
    mod terminals {
        use super::super::linux::{TERMINALS, command_flag, terminal_argv};
        use super::super::sh::HOLD;
        use std::ffi::{OsStr, OsString};
        use std::os::unix::fs::PermissionsExt;
        use std::path::{Path, PathBuf};

        /// A `bin` directory holding a fake executable for each name.
        fn bin(name: &str, terminals: &[&str]) -> PathBuf {
            let d =
                std::env::temp_dir().join(format!("gooey-terminals-{}-{name}", std::process::id()));
            let _ = std::fs::remove_dir_all(&d);
            std::fs::create_dir_all(&d).unwrap();
            for t in terminals {
                let p = d.join(t);
                std::fs::write(&p, "#!/bin/sh\n").unwrap();
                std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o755)).unwrap();
            }
            d
        }

        /// The argument list, and the notes it gave.
        fn argv_noted(terminal: Option<&str>, bin: &Path) -> (Option<Vec<OsString>>, Vec<String>) {
            let mut notes = Vec::new();
            let argv = terminal_argv(
                terminal.map(OsStr::new),
                Some(bin.as_os_str()),
                Path::new("/opt/my apps/gooey"),
                Path::new("/home/zoë/my doc.gooey"),
                &mut |n| notes.push(n),
            );
            (argv, notes)
        }

        fn argv(terminal: Option<&str>, bin: &Path) -> Option<Vec<OsString>> {
            argv_noted(terminal, bin).0
        }

        fn chosen(terminal: Option<&str>, bin: &Path) -> Option<String> {
            argv(terminal, bin).map(|a| {
                Path::new(&a[0])
                    .file_name()
                    .unwrap()
                    .to_string_lossy()
                    .into_owned()
            })
        }

        #[test]
        fn terminal_choice_order() {
            assert_eq!(
                TERMINALS,
                [
                    "x-terminal-emulator",
                    "gnome-terminal",
                    "ptyxis",
                    "kgx",
                    "konsole",
                    "xterm"
                ]
            );
            let all: Vec<&str> = std::iter::once("tilix")
                .chain(TERMINALS.iter().copied())
                .collect();
            // Remove the first choice each time: the next one is chosen.
            for (i, want) in all.iter().enumerate() {
                let d = bin(&format!("order{i}"), &all[i..]);
                assert_eq!(chosen(Some("tilix"), &d).as_deref(), Some(*want));
                std::fs::remove_dir_all(&d).unwrap();
            }
            let d = bin("none", &[]);
            assert_eq!(chosen(Some("tilix"), &d), None);
            std::fs::remove_dir_all(&d).unwrap();
        }

        #[test]
        fn unknown_terminal_is_skipped() {
            let d = bin("unknown", &["xterm", "kitty"]);
            let kitty = d.join("kitty");
            for terminal in ["kitty", kitty.to_str().unwrap()] {
                let (argv, notes) = argv_noted(Some(terminal), &d);
                assert_eq!(Path::new(&argv.unwrap()[0]), d.join("xterm"), "{terminal}");
                assert_eq!(notes.len(), 1, "{notes:?}");
                assert!(notes[0].contains("skipped"), "{notes:?}");
            }
            // Unset or empty: no note.
            for terminal in [None, Some("")] {
                let (argv, notes) = argv_noted(terminal, &d);
                assert!(argv.is_some());
                assert!(notes.is_empty(), "{notes:?}");
            }
            std::fs::remove_dir_all(&d).unwrap();
        }

        /// The note, which gooey prints, escapes `$TERMINAL`'s controls.
        #[test]
        fn a_skipped_terminal_is_named_escaped() {
            let d = bin("escaped", &["xterm"]);
            let (_, notes) = argv_noted(Some("kitty\x1b]0;pwn\x07"), &d);
            assert_eq!(notes.len(), 1, "{notes:?}");
            assert!(notes[0].contains(r"(kitty\x1b]0;pwn\x07)"), "{notes:?}");
            assert!(!notes[0].contains(['\x1b', '\x07']), "{notes:?}");
            std::fs::remove_dir_all(&d).unwrap();
        }

        #[test]
        fn terminal_env_may_be_a_path_and_may_be_missing() {
            let d = bin("env", &["xterm", "xfce4-terminal"]);
            let xfce = d.join("xfce4-terminal");
            let argv = argv(xfce.to_str(), &d).unwrap();
            assert_eq!(argv[0], xfce.clone().into_os_string());
            assert_eq!(argv[1], "-x");
            // Known but not installed: the next one, with no note.
            let (argv, notes) = argv_noted(Some("tilix"), &d);
            assert_eq!(Path::new(&argv.unwrap()[0]), d.join("xterm"));
            assert!(notes.is_empty(), "{notes:?}");
            // Not executable: not a terminal.
            std::fs::set_permissions(&xfce, std::fs::Permissions::from_mode(0o644)).unwrap();
            assert_eq!(chosen(xfce.to_str(), &d).as_deref(), Some("xterm"));
            std::fs::remove_dir_all(&d).unwrap();
        }

        #[test]
        fn gnome_terminal_uses_double_dash() {
            let d = bin("gnome", &["gnome-terminal", "xterm"]);
            let tail = |a: Vec<OsString>| a[1..].to_vec();
            let want = |flag: &str| -> Vec<OsString> {
                vec![
                    flag.into(),
                    "sh".into(),
                    "-c".into(),
                    HOLD.into(),
                    "/opt/my apps/gooey".into(),
                    "/home/zoë/my doc.gooey".into(),
                ]
            };
            assert_eq!(tail(argv(None, &d).unwrap()), want("--"));
            assert_eq!(tail(argv(Some("xterm"), &d).unwrap()), want("-e"));
            std::fs::remove_dir_all(&d).unwrap();
        }

        #[test]
        fn each_terminal_gets_its_flag() {
            for (name, flag) in [
                ("gnome-terminal", Some("--")),
                ("ptyxis", Some("--")),
                ("kgx", Some("--")),
                ("xfce4-terminal", Some("-x")),
                ("mate-terminal", Some("-x")),
                ("tilix", Some("-x")),
                ("x-terminal-emulator", Some("-e")),
                ("konsole", Some("-e")),
                ("xterm", Some("-e")),
                ("alacritty", None),
                ("kitty", None),
            ] {
                assert_eq!(command_flag(Path::new(name)), flag, "{name}");
                let path = Path::new("/usr/bin").join(name);
                assert_eq!(command_flag(&path), flag, "{}", path.display());
            }
        }

        #[test]
        fn no_terminal_names_every_known_one_and_the_notes() {
            use super::super::linux::no_terminal;
            let msg = no_terminal(&[]);
            let (install, set) = msg.split_once("or set $TERMINAL to one of ").unwrap();
            // Only the terminals gooey looks for are offered to install.
            for name in TERMINALS {
                assert!(install.contains(name), "{name}: {msg}");
            }
            for name in ["xfce4-terminal", "mate-terminal", "tilix"] {
                assert!(!install.contains(name), "{name}: {msg}");
            }
            for name in TERMINALS
                .iter()
                .chain(&["xfce4-terminal", "mate-terminal", "tilix"])
            {
                assert!(set.contains(name), "{name}: {msg}");
            }
            let d = bin("noterm", &[]);
            let (argv, notes) = argv_noted(Some("kitty"), &d);
            assert!(argv.is_none());
            let msg = no_terminal(&notes);
            assert!(
                msg.contains("$TERMINAL (kitty)") && msg.contains("skipped"),
                "{msg}"
            );
            std::fs::remove_dir_all(&d).unwrap();
        }

        #[test]
        fn hold_is_the_spec_text() {
            assert_eq!(
                HOLD,
                r#""$0" "$1"; c=$?; [ $c -eq 0 ] || { printf '\ngooey exited with code %s. Press Enter to close.\n' "$c"; read _; }; exit $c"#
            );
        }
    }
}
