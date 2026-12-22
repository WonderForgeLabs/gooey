//! `gooey FILE.gooey` runs a markup-only Gooey document in this terminal
//! through the embedded player component (`hosts/player`).

mod args;

use std::io::{IsTerminal, Write};
use std::process::ExitCode;

use args::{Cmd, USAGE, Usage};
use gooey_host::remote;
use gooey_host::terminal::{self, RawTerminal};
use gooey_host::{MemoryOutputPipe, PackPolicy, PlayerOptions, run_player};

/// The player component, built by `hosts/player/build.sh`.
static PLAYER: &[u8] = include_bytes!(env!("GOOEY_PLAYER_WASM"));

const USAGE_EXIT: u8 = 2;

fn main() -> ExitCode {
    let argv: Vec<String> = std::env::args().skip(1).collect();
    match args::parse(&argv).and_then(go) {
        Ok(code) => ExitCode::from(code),
        Err(usage) => {
            eprintln!("gooey: {usage}");
            ExitCode::from(USAGE_EXIT)
        }
    }
}

/// Runs the command and returns the exit code; a `Usage` is exit 2.
fn go(cmd: Cmd) -> Result<u8, Usage> {
    match cmd {
        Cmd::Version => {
            println!("gooey {}", env!("CARGO_PKG_VERSION"));
            Ok(0)
        }
        Cmd::Pull { reference } => Ok(pull(&reference)),
        Cmd::Check { file, offline } => {
            let (dir, guest) = args::document(&file)?;
            let packs = pack_policy(offline, |k| std::env::var(k).ok());
            Ok(play(check_options(dir, guest, packs)))
        }
        Cmd::Run {
            file,
            allow_process,
            offline,
        } => {
            let (dir, guest) = args::document(&file)?;
            if !(std::io::stdin().is_terminal() && std::io::stdout().is_terminal()) {
                return Err(Usage(format!(
                    "{0} needs a terminal on stdin and stdout; use `gooey --check {0}` to load it without one\n{USAGE}",
                    file.display(),
                )));
            }
            // Everything that can refuse comes before the terminal changes.
            let grant = if allow_process {
                Some(terminal::process_grant().map_err(|e| Usage(e.to_string()))?)
            } else {
                None
            };
            let (cols, rows) = terminal::size().map_err(|e| Usage(format!("{e:#}")))?;
            let err = MemoryOutputPipe::new(1 << 20);
            let (processes, stdin) = match grant {
                Some(g) => (Some(g.processes), Some(g.stdin)),
                None => (None, None),
            };
            let mut env = vec![
                ("COLUMNS".into(), cols.to_string()),
                ("LINES".into(), rows.to_string()),
                (
                    "TERM".into(),
                    std::env::var("TERM").unwrap_or_else(|_| "xterm-256color".into()),
                ),
            ];
            env.extend(terminal::color_env(|k| std::env::var(k).ok()));
            let opts = PlayerOptions {
                args: vec!["gooey".into(), guest],
                env,
                dir,
                processes,
                packs: pack_policy(offline, |k| std::env::var(k).ok()),
                stdin,
                stdout: None,
                stderr: Some(Box::new(err.clone())),
            };
            #[cfg(unix)]
            if let Err(e) = terminal::restore_on_signal() {
                eprintln!("gooey: {e:#}");
                return Ok(1);
            }
            let raw = match RawTerminal::enter() {
                Ok(raw) => raw,
                Err(e) => {
                    eprintln!("gooey: {e:#}");
                    return Ok(1);
                }
            };
            let result = run_player(PLAYER, opts);
            // The player's errors go out only now: raw mode includes the
            // alternate screen, which would hide them, and a newline does
            // not return the cursor there.
            drop(raw);
            let _ = std::io::stderr().write_all(&err.contents());
            Ok(report(result))
        }
    }
}

fn check_options(dir: std::path::PathBuf, guest: String, packs: PackPolicy) -> PlayerOptions {
    PlayerOptions {
        args: vec!["gooey".into(), "--check".into(), guest],
        env: Vec::new(),
        dir,
        processes: None,
        packs,
        stdin: None,
        stdout: None,
        stderr: None,
    }
}

/// The pack policy of a run or a check: packs from a Gooey server are
/// fetched, and only read from the cache when `offline` or `GOOEY_OFFLINE`
/// says so. This is where `GOOEY_OFFLINE` and `GOOEY_INSECURE_REGISTRIES`
/// are read.
fn pack_policy(offline: bool, get: impl Fn(&str) -> Option<String>) -> PackPolicy {
    let env_offline = get("GOOEY_OFFLINE").is_some_and(|v| !v.is_empty() && v != "0");
    PackPolicy {
        remote: true,
        offline: offline || env_offline,
        insecure_registries: remote::insecure_from_env(get("GOOEY_INSECURE_REGISTRIES").as_deref()),
        ..PackPolicy::default()
    }
}

/// `gooey pull`: prints what to paste into a document and returns 0, or
/// prints the error and returns 1. A pull reads the server whatever
/// `GOOEY_OFFLINE` says.
fn pull(reference: &str) -> u8 {
    let policy = PackPolicy {
        offline: false,
        ..pack_policy(false, |k| std::env::var(k).ok())
    };
    let pulled = remote::Remote::new()
        .map_err(|e| format!("{reference}: cannot start a fetch: {e}"))
        .and_then(|r| r.pull(&policy, reference));
    match pulled {
        Ok(p) => {
            println!("{p}");
            0
        }
        Err(e) => {
            eprintln!("gooey: {e}");
            1
        }
    }
}

fn play(opts: PlayerOptions) -> u8 {
    report(run_player(PLAYER, opts))
}

/// The player's exit code; an error is printed and is 1. A code outside
/// 0..=255 is 1, not a wrap to 0.
fn report<E: std::fmt::Display>(result: Result<i32, E>) -> u8 {
    match result {
        Ok(code) => u8::try_from(code).unwrap_or(1),
        Err(e) => {
            eprintln!("gooey: {e:#}");
            1
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn env<'a>(pairs: &'a [(&'a str, &'a str)]) -> impl Fn(&str) -> Option<String> + 'a {
        move |k| {
            pairs
                .iter()
                .find(|(n, _)| *n == k)
                .map(|(_, v)| v.to_string())
        }
    }

    #[test]
    fn pack_policy_reads_the_environment() {
        assert!(pack_policy(false, env(&[])).remote);
        assert!(!pack_policy(false, env(&[])).offline);
        assert!(pack_policy(false, env(&[("GOOEY_OFFLINE", "1")])).offline);
        assert!(!pack_policy(false, env(&[("GOOEY_OFFLINE", "0")])).offline);
        assert!(!pack_policy(false, env(&[("GOOEY_OFFLINE", "")])).offline);
        assert!(pack_policy(true, env(&[])).offline);
        let p = pack_policy(false, env(&[("GOOEY_INSECURE_REGISTRIES", "a.lan")]));
        assert_eq!(p.insecure_registries, vec!["a.lan".to_string()]);
        assert!(p.remote);
    }
}
