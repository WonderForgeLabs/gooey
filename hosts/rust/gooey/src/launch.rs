//! The console engine from a double-click: a terminal that runs
//! `<gooey> FILE.gooey` (`docs/specs/2026-12-21-gooey-web-engine.md`,
//! Surface 6). Each platform's command is built by a plain function, so
//! every one is tested on Linux.
// The console-only build (no `gui`) registers nothing and starts no
// terminal, but keeps this code and its tests.
#![cfg_attr(not(feature = "gui"), allow(dead_code))]

use std::io;
use std::path::Path;

/// Starts a terminal of its own running `exe file` (both absolute) and
/// returns without waiting for it.
pub fn console(exe: &Path, file: &Path) -> io::Result<()> {
    imp::console(exe, file)
}

#[cfg(all(unix, not(target_os = "macos")))]
mod imp {
    use std::io;
    use std::path::Path;
    use std::process::{Command, Stdio};

    pub fn console(exe: &Path, file: &Path) -> io::Result<()> {
        let terminal = std::env::var_os("TERMINAL");
        let path = std::env::var_os("PATH");
        let Some(argv) =
            super::linux::terminal_argv(terminal.as_deref(), path.as_deref(), exe, file)
        else {
            return Err(io::Error::new(
                io::ErrorKind::NotFound,
                "no terminal found: set $TERMINAL, or install x-terminal-emulator, gnome-terminal, konsole or xterm",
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
    pub const TERMINALS: &[&str] = &["x-terminal-emulator", "gnome-terminal", "konsole", "xterm"];

    /// The command line that opens a terminal running `exe file`: the
    /// first that exists of `terminal` (`$TERMINAL`) and [`TERMINALS`] on
    /// `path`. gnome-terminal takes the command after `--`, every other
    /// after `-e`. None: no terminal is installed.
    pub fn terminal_argv(
        terminal: Option<&OsStr>,
        path: Option<&OsStr>,
        exe: &Path,
        file: &Path,
    ) -> Option<Vec<OsString>> {
        let found = terminal
            .filter(|t| !t.is_empty())
            .into_iter()
            .chain(TERMINALS.iter().map(OsStr::new))
            .find_map(|t| find(t, path))?;
        let flag = if found.file_name().is_some_and(|n| n == "gnome-terminal") {
            "--"
        } else {
            "-e"
        };
        Some(vec![
            found.into_os_string(),
            flag.into(),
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

/// Releases the console Explorer gave this process, which started it as
/// a console program; one shared with a shell (more than this process
/// attached) stays.
#[cfg(windows)]
pub fn free_explorer_console() {
    use windows_sys::Win32::System::Console::{FreeConsole, GetConsoleProcessList};
    let mut ids = [0u32; 2];
    // SAFETY: ids holds two process ids; the call writes at most that.
    let attached = unsafe { GetConsoleProcessList(ids.as_mut_ptr(), ids.len() as u32) };
    if attached == 1 {
        // SAFETY: this process has a console, and nothing holds its handles.
        unsafe { FreeConsole() };
    }
}

#[cfg(windows)]
mod imp {
    use std::io;
    use std::os::windows::process::CommandExt;
    use std::path::Path;
    use std::process::Command;
    use windows_sys::Win32::System::Threading::CREATE_NEW_CONSOLE;

    pub fn console(exe: &Path, file: &Path) -> io::Result<()> {
        if let (Some(wt), Some(exe_s), Some(file_s)) = (wt(), exe.to_str(), file.to_str()) {
            return Command::new(wt)
                .args(super::windows::wt_args(exe_s, file_s))
                .spawn()
                .map(drop);
        }
        Command::new(exe)
            .arg(file)
            .creation_flags(CREATE_NEW_CONSOLE)
            .spawn()
            .map(drop)
    }

    /// `wt.exe` on `PATH`. Windows Terminal's is an app execution alias,
    /// a reparse point that only `symlink_metadata` opens.
    fn wt() -> Option<std::path::PathBuf> {
        std::env::split_paths(&std::env::var_os("PATH")?)
            .map(|dir| dir.join("wt.exe"))
            .find(|p| std::fs::symlink_metadata(p).is_ok())
    }
}

#[cfg(any(test, windows))]
mod windows {
    /// `wt.exe`'s arguments for a new tab running `exe file`. wt reads
    /// `;` as the end of a command, so a `;` in either is `\;`.
    pub fn wt_args(exe: &str, file: &str) -> [String; 3] {
        let esc = |s: &str| s.replace(';', r"\;");
        ["--".into(), esc(exe), esc(file)]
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
                    format!("{} is not valid UTF-8", p.display()),
                )
            })
        };
        let text = super::macos::command_script(&utf8(exe)?, &utf8(file)?);
        let (script, mut out) = create()?;
        out.write_all(text.as_bytes())?;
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

    /// The `.command` script Terminal runs: it removes itself, then
    /// becomes `exe file`.
    pub fn command_script(exe: &str, file: &str) -> String {
        format!(
            "#!/bin/sh\nrm -- \"$0\"\nexec {} {}\n",
            sh_quote(exe),
            sh_quote(file)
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
    fn windows_terminal_escapes_semicolons() {
        assert_eq!(
            windows::wt_args(r"C:\My Apps\gooey.exe", r"C:\docs\a;b.gooey"),
            ["--", r"C:\My Apps\gooey.exe", r"C:\docs\a\;b.gooey"]
        );
    }

    #[test]
    fn macos_command_script_quotes_and_removes_itself() {
        let script = macos::command_script(
            "/Users/zoë/Applications/Gooey.app/Contents/MacOS/gooey",
            "/Users/zoë/My Docs/it's $HOME.gooey",
        );
        assert_eq!(
            script,
            "#!/bin/sh\nrm -- \"$0\"\nexec '/Users/zoë/Applications/Gooey.app/Contents/MacOS/gooey' '/Users/zoë/My Docs/it'\\''s $HOME.gooey'\n"
        );
    }

    /// The script, run by `sh`: it is gone afterwards, and the program
    /// got the file as one argument, unchanged.
    #[cfg(unix)]
    #[test]
    fn macos_command_script_runs_under_sh() {
        use std::os::unix::fs::PermissionsExt;
        let dir = std::env::temp_dir().join(format!("gooey-launch-{}-sh", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let out = dir.join("args");
        let prog = dir.join("my prog");
        std::fs::write(
            &prog,
            format!(
                "#!/bin/sh\nfor a in \"$@\"; do printf '[%s]' \"$a\"; done > '{}'\n",
                out.display()
            ),
        )
        .unwrap();
        std::fs::set_permissions(&prog, std::fs::Permissions::from_mode(0o755)).unwrap();
        let file = "/tmp/it's a \"doc\" $HOME `x`.gooey";
        let script = dir.join("gooey-test.command");
        std::fs::write(&script, macos::command_script(prog.to_str().unwrap(), file)).unwrap();
        let status = std::process::Command::new("sh")
            .arg(&script)
            .status()
            .unwrap();
        assert!(status.success());
        assert!(!script.exists(), "the script did not remove itself");
        assert_eq!(std::fs::read_to_string(&out).unwrap(), format!("[{file}]"));
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[cfg(unix)]
    mod terminals {
        use super::super::linux::{TERMINALS, terminal_argv};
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

        fn argv(terminal: Option<&str>, bin: &Path) -> Option<Vec<OsString>> {
            terminal_argv(
                terminal.map(OsStr::new),
                Some(bin.as_os_str()),
                Path::new("/opt/my apps/gooey"),
                Path::new("/home/zoë/my doc.gooey"),
            )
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
            let all: Vec<&str> = std::iter::once("myterm")
                .chain(TERMINALS.iter().copied())
                .collect();
            // Remove the first choice each time: the next one is chosen.
            for (i, want) in all.iter().enumerate() {
                let d = bin(&format!("order{i}"), &all[i..]);
                assert_eq!(chosen(Some("myterm"), &d).as_deref(), Some(*want));
                std::fs::remove_dir_all(&d).unwrap();
            }
            let d = bin("none", &[]);
            assert_eq!(chosen(Some("myterm"), &d), None);
            std::fs::remove_dir_all(&d).unwrap();
        }

        #[test]
        fn terminal_env_may_be_a_path_and_may_be_missing() {
            let d = bin("env", &["xterm", "kitty"]);
            let kitty = d.join("kitty");
            assert_eq!(
                argv(kitty.to_str(), &d).unwrap()[0],
                kitty.clone().into_os_string()
            );
            assert_eq!(chosen(Some("nosuchterm"), &d).as_deref(), Some("xterm"));
            assert_eq!(chosen(Some(""), &d).as_deref(), Some("xterm"));
            assert_eq!(chosen(None, &d).as_deref(), Some("xterm"));
            // Not executable: not a terminal.
            std::fs::set_permissions(&kitty, std::fs::Permissions::from_mode(0o644)).unwrap();
            assert_eq!(chosen(Some("kitty"), &d).as_deref(), Some("xterm"));
            std::fs::remove_dir_all(&d).unwrap();
        }

        #[test]
        fn gnome_terminal_uses_double_dash() {
            let d = bin("gnome", &["gnome-terminal", "xterm"]);
            let tail = |a: Vec<OsString>| a[1..].to_vec();
            let want = |flag: &str| -> Vec<OsString> {
                vec![
                    flag.into(),
                    "/opt/my apps/gooey".into(),
                    "/home/zoë/my doc.gooey".into(),
                ]
            };
            assert_eq!(tail(argv(None, &d).unwrap()), want("--"));
            assert_eq!(tail(argv(Some("xterm"), &d).unwrap()), want("-e"));
            std::fs::remove_dir_all(&d).unwrap();
        }
    }
}
