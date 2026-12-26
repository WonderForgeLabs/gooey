//! Running a program for a pack and keeping what it writes
//! (`docs/specs/2026-12-24-gooey-pack-grants.md` §4.4). It is never the
//! terminal's: its stdin is empty, and its output comes here.

use std::collections::HashMap;
use std::io::{PipeReader, Read};
use std::path::PathBuf;
use std::process::{Child, Command as Process, ExitStatus, Stdio};
use std::sync::mpsc::{self, Receiver};
use std::sync::{Arc, Mutex, MutexGuard, Weak};
use std::time::{Duration, Instant};

/// A program and the arguments it always gets.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Command {
    pub program: String,
    pub args: Vec<String>,
    /// Whether a pack may add arguments after those.
    pub more: bool,
    /// The directory it starts in; `None` is this process's.
    pub dir: Option<PathBuf>,
}

impl Command {
    /// Reads `PROGRAM[ ARG…][ ...]`, split at spaces: no shell reads it,
    /// so nothing in it is quoted or expanded. A last `...` lets a pack
    /// add arguments.
    pub(crate) fn parse(text: &str) -> Option<Command> {
        let mut words: Vec<String> = text.split_whitespace().map(str::to_owned).collect();
        let more = words.last().is_some_and(|w| w == "...");
        if more {
            words.pop();
        }
        if words.is_empty() {
            return None;
        }
        Some(Command {
            program: words.remove(0),
            args: words,
            more,
            dir: None,
        })
    }
}

/// The variables a program gets, where they are set. The rest of this
/// process's environment can hold secrets and stays here.
const ENVIRONMENT: &[&str] = &[
    "PATH",
    "HOME",
    "USER",
    "LOGNAME",
    "LANG",
    "LC_ALL",
    "LC_CTYPE",
    "TZ",
    "TMPDIR",
    // What programs on Windows need to start and to find the user's files.
    "SystemRoot",
    "SystemDrive",
    "ComSpec",
    "PATHEXT",
    "TEMP",
    "TMP",
    "USERPROFILE",
    "APPDATA",
    "LOCALAPPDATA",
    "ProgramData",
    "ProgramFiles",
];

/// How long a program asked to stop has before it is killed.
const GRACE: Duration = Duration::from_secs(2);
/// How often its end is looked for.
const LOOK: Duration = Duration::from_millis(5);

/// What a program left.
#[derive(Debug)]
pub(crate) struct Output {
    pub stdout: Vec<u8>,
    pub stderr: Vec<u8>,
    /// Its exit code, or how it ended instead.
    pub ended: Result<i32, String>,
}

/// The programs a host's packs have running, which end with it.
#[derive(Clone)]
pub(crate) struct Children(Arc<Mutex<Running>>);

/// Those of every host of this process, for an end that drops none of them
/// ([`close_all`]).
static HOSTS: Mutex<Vec<Weak<Mutex<Running>>>> = Mutex::new(Vec::new());

/// [`Children::close`] for every host, before this process exits with a
/// host still there, as a signal has it do.
#[cfg_attr(not(unix), allow(dead_code))]
pub(crate) fn close_all() {
    let hosts = HOSTS.lock().unwrap_or_else(|e| e.into_inner());
    for running in hosts.iter().filter_map(Weak::upgrade) {
        Children(running).close();
    }
}

#[derive(Default)]
struct Running {
    next: u64,
    /// The host is gone: nothing more starts.
    closed: bool,
    children: HashMap<u64, Child>,
}

impl Children {
    pub fn new() -> Children {
        let running = Arc::default();
        let mut hosts = HOSTS.lock().unwrap_or_else(|e| e.into_inner());
        hosts.retain(|host| host.strong_count() > 0);
        hosts.push(Arc::downgrade(&running));
        Children(running)
    }

    fn lock(&self) -> MutexGuard<'_, Running> {
        self.0
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner())
    }

    /// Kills every program that is running, and lets none start.
    pub fn close(&self) {
        let mut running = self.lock();
        running.closed = true;
        for child in running.children.values_mut() {
            kill(child);
        }
    }

    /// Runs `command` with `more` after its own arguments, until `due` at
    /// the latest, and keeps the first `limit` bytes of each stream.
    /// `combined` puts both in stdout. The error says why there is no
    /// output, without the command's name.
    pub fn run(
        &self,
        command: &Command,
        more: &[String],
        combined: bool,
        limit: usize,
        due: Instant,
    ) -> Result<Output, String> {
        let cannot = |e: std::io::Error| format!("cannot start {}: {e}", command.program);
        let mut process = Process::new(&command.program);
        process.args(&command.args).args(more).env_clear();
        for name in ENVIRONMENT {
            if let Some(value) = std::env::var_os(name) {
                process.env(name, value);
            }
        }
        if let Some(dir) = &command.dir {
            process.current_dir(dir);
        }
        own_group(&mut process);
        let (stdout, out) = std::io::pipe().map_err(cannot)?;
        let (stderr, err) = std::io::pipe().map_err(cannot)?;
        let err = if combined {
            // Or this end stays open here, and the reader never ends.
            drop(err);
            out.try_clone().map_err(cannot)?
        } else {
            err
        };
        process.stdin(Stdio::null()).stdout(out).stderr(err);

        let id = {
            let mut running = self.lock();
            if running.closed {
                return Err("gooey is ending".into());
            }
            let child = process.spawn().map_err(cannot)?;
            running.next += 1;
            let id = running.next;
            running.children.insert(id, child);
            id
        };
        // The writing ends are the program's alone now, so each stream
        // ends with it.
        drop(process);
        let out = collect(stdout, limit);
        let err = collect(stderr, limit);
        let began = Instant::now();
        let ended = self.wait(id, due);
        // What it started can still hold the streams open. It has until
        // `due`; then the whole group goes.
        let stdout = self.rest(id, &out, due);
        let stderr = self.rest(id, &err, due);
        let mut child = self.lock().children.remove(&id).expect("only run removes");
        let status = child.wait().map_err(|e| e.to_string())?;
        match (ended, stdout, stderr) {
            (true, Some(stdout), Some(stderr)) => Ok(Output {
                stdout,
                stderr,
                ended: status.code().ok_or_else(|| end_of(status)),
            }),
            _ => Err(format!(
                "timed out after {} s",
                began.elapsed().as_secs_f32().round()
            )),
        }
    }

    /// Waits for the program to end, and stops it at `due`. Whether it
    /// ended by itself.
    fn wait(&self, id: u64, due: Instant) -> bool {
        let ended = |by: Instant| {
            loop {
                if has_ended(self.lock().children.get_mut(&id).expect("only run removes")) {
                    return true;
                }
                if Instant::now() >= by {
                    return false;
                }
                std::thread::sleep(LOOK);
            }
        };
        if ended(due) {
            return true;
        }
        let stop = |how: fn(&mut Child)| {
            how(self.lock().children.get_mut(&id).expect("only run removes"));
        };
        stop(terminate);
        if !ended(Instant::now() + GRACE) {
            stop(kill);
            // Nothing refuses it; the end is a moment away.
            ended(Instant::now() + GRACE);
        }
        false
    }

    /// The rest of a stream, or `None` when it did not end by `due`.
    fn rest(&self, id: u64, stream: &Receiver<Vec<u8>>, due: Instant) -> Option<Vec<u8>> {
        let left = due.saturating_duration_since(Instant::now());
        if let Ok(bytes) = stream.recv_timeout(left) {
            return Some(bytes);
        }
        kill(self.lock().children.get_mut(&id).expect("only run removes"));
        None
    }
}

/// Reads `stream` to its end on a thread of its own, so the program never
/// waits for a reader, and gives its first `limit` bytes.
fn collect(mut stream: PipeReader, limit: usize) -> Receiver<Vec<u8>> {
    let (send, receive) = mpsc::channel();
    std::thread::spawn(move || {
        let mut kept = Vec::new();
        let mut buf = [0; 8192];
        while let Ok(n @ 1..) = stream.read(&mut buf) {
            let room = limit.saturating_sub(kept.len());
            kept.extend_from_slice(&buf[..n.min(room)]);
        }
        let _ = send.send(kept);
    });
    receive
}

/// Puts the program in a process group of its own: what stops it stops
/// what it started, and it is never the terminal's foreground group, so it
/// cannot read the terminal gooey reads.
#[cfg(unix)]
fn own_group(process: &mut Process) {
    std::os::unix::process::CommandExt::process_group(process, 0);
}

/// A window of its own would show for each program a windowed gooey runs.
#[cfg(windows)]
fn own_group(process: &mut Process) {
    const CREATE_NO_WINDOW: u32 = 0x0800_0000;
    std::os::windows::process::CommandExt::creation_flags(process, CREATE_NO_WINDOW);
}

/// Whether the program ended. Its process stays until `Child::wait`, so its
/// id, which is its group's, is no other process's until then.
#[cfg(unix)]
fn has_ended(child: &mut Child) -> bool {
    // SAFETY: a zeroed siginfo_t is a valid one to be written over.
    let mut info: libc::siginfo_t = unsafe { std::mem::zeroed() };
    // SAFETY: `info` outlives the call, and the child has not been waited
    // for, so the id is its own.
    let r = unsafe {
        libc::waitid(
            libc::P_PID,
            child.id(),
            &raw mut info,
            libc::WEXITED | libc::WNOHANG | libc::WNOWAIT,
        )
    };
    // SAFETY: waitid filled `info`, or left it zeroed for a child that is
    // still running.
    r != 0 || unsafe { info.si_pid() } != 0
}

#[cfg(windows)]
fn has_ended(child: &mut Child) -> bool {
    !matches!(child.try_wait(), Ok(None))
}

#[cfg(unix)]
fn signal(child: &Child, signal: libc::c_int) {
    let Ok(group) = libc::pid_t::try_from(child.id()) else {
        return;
    };
    // SAFETY: the child has not been waited for, so the group is its own.
    unsafe { libc::kill(-group, signal) };
}

#[cfg(unix)]
fn terminate(child: &mut Child) {
    signal(child, libc::SIGTERM);
}

#[cfg(unix)]
fn kill(child: &mut Child) {
    signal(child, libc::SIGKILL);
}

/// Windows has no request to stop that a program without a window gets.
#[cfg(windows)]
fn terminate(child: &mut Child) {
    kill(child);
}

#[cfg(windows)]
fn kill(child: &mut Child) {
    let _ = child.kill();
}

/// How a program that gave no exit code ended.
fn end_of(status: ExitStatus) -> String {
    status.to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_command_is_words() {
        let words = |s: &str| Command::parse(s).map(|c| (c.program, c.args.join("|"), c.more));
        let want = |p: &str, a: &str, more| Some((p.to_owned(), a.to_owned(), more));
        assert_eq!(
            words("git status --short"),
            want("git", "status|--short", false)
        );
        assert_eq!(words(" git  log ... "), want("git", "log", true));
        assert_eq!(words("echo $HOME;ls"), want("echo", "$HOME;ls", false));
        assert_eq!(words("..."), None);
        assert_eq!(words(" "), None);
    }

    #[cfg(unix)]
    fn sh(script: &str, time: Duration) -> Result<Output, String> {
        sh_to(false, script, time)
    }

    #[cfg(unix)]
    fn sh_to(combined: bool, script: &str, time: Duration) -> Result<Output, String> {
        let command = Command {
            program: "sh".into(),
            args: vec!["-c".into(), script.into()],
            more: true,
            dir: None,
        };
        let more = ["sh".into(), "a b;c".into()];
        Children::new().run(&command, &more, combined, 10, Instant::now() + time)
    }

    #[cfg(unix)]
    #[test]
    fn a_program_can_write_both_streams_as_one() {
        let long = Duration::from_secs(60);
        let out = sh_to(true, "echo out; echo err >&2; exit 3", long).unwrap();
        assert_eq!(
            (out.stdout.as_slice(), out.stderr.as_slice(), out.ended),
            (&b"out\nerr\n"[..], &b""[..], Ok(3))
        );
    }

    #[cfg(unix)]
    #[test]
    fn a_program_leaves_its_streams_and_its_end() {
        let long = Duration::from_secs(60);
        let out = sh("echo \"$1\"; echo err >&2; exit 3", long).unwrap();
        assert_eq!(out.stdout, b"a b;c\n");
        assert_eq!(out.stderr, b"err\n");
        assert_eq!(out.ended, Ok(3));
        // Read to its end, kept to the limit.
        let out = sh("head -c 1000000 /dev/zero | tr '\\0' x", long).unwrap();
        assert_eq!(
            (out.stdout.as_slice(), out.ended),
            (&b"xxxxxxxxxx"[..], Ok(0))
        );
        let out = sh("kill -9 $$", long).unwrap();
        assert!(out.ended.unwrap_err().contains("signal: 9"));
        // It has no terminal and nothing to read.
        let out = sh("cat; test -t 0 || echo none", long).unwrap();
        assert_eq!(out.stdout, b"none\n");
    }

    /// It sees the few variables it is given, and not the rest.
    #[cfg(unix)]
    #[test]
    fn a_program_does_not_get_this_processs_environment() {
        assert!(std::env::var_os("CARGO_MANIFEST_DIR").is_some());
        let command = Command::parse("env").unwrap();
        let due = Instant::now() + Duration::from_secs(60);
        let out = Children::new().run(&command, &[], false, 1 << 20, due);
        let out = String::from_utf8(out.unwrap().stdout).unwrap();
        assert!(out.contains("PATH="), "{out}");
        for line in out.lines() {
            let name = line.split('=').next().unwrap();
            assert!(ENVIRONMENT.contains(&name), "{line}");
        }
    }

    /// At its time the whole group ends: one that ignores being asked, and
    /// one whose child outlives it and holds its output.
    #[cfg(unix)]
    #[test]
    fn a_program_is_stopped_at_its_time() {
        for script in [
            "echo $$; sleep 600",
            "trap '' TERM; echo $$; while :; do sleep 1; done",
            "sleep 600 & echo $!",
        ] {
            let began = Instant::now();
            let got = sh(script, Duration::from_millis(500)).unwrap_err();
            assert!(got.starts_with("timed out"), "{script}: {got}");
            assert!(began.elapsed() < Duration::from_secs(30), "{script}");
        }
    }

    #[cfg(unix)]
    #[test]
    fn a_command_starts_where_it_says() {
        let command = Command {
            program: "pwd".into(),
            args: Vec::new(),
            more: false,
            dir: Some("/".into()),
        };
        let due = Instant::now() + Duration::from_secs(20);
        let out = Children::new().run(&command, &[], false, 10, due);
        assert_eq!(out.unwrap().stdout, b"/\n");
    }

    /// Closing kills what runs, with what it started, and starts no more.
    #[cfg(unix)]
    #[test]
    fn closing_kills_what_is_running() {
        let children = Children::new();
        let command = |script: &str| Command {
            program: "sh".into(),
            args: vec!["-c".into(), script.into()],
            more: false,
            dir: None,
        };
        let far = Instant::now() + Duration::from_secs(600);
        let run = {
            let (children, command) = (children.clone(), command("sleep 600 & wait"));
            std::thread::spawn(move || children.run(&command, &[], false, 10, far))
        };
        while children.lock().children.is_empty() {
            std::thread::sleep(LOOK);
        }
        let began = Instant::now();
        children.close();
        // Its output ends too, which its `sleep` held.
        let out = run.join().unwrap().unwrap();
        assert!(out.ended.unwrap_err().contains("signal: 9"));
        assert!(began.elapsed() < Duration::from_secs(60));
        let after = children.run(&command("true"), &[], false, 10, far);
        assert_eq!(after.unwrap_err(), "gooey is ending");
    }
}
