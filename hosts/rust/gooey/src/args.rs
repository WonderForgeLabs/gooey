//! The command line: what to do, and which document.

use std::fmt;
use std::path::{Path, PathBuf};

use gooey_host::remote;

/// What the command line asks for.
#[derive(Debug, PartialEq)]
pub enum Cmd {
    Run {
        file: PathBuf,
        allow_process: bool,
        offline: bool,
    },
    Check {
        file: PathBuf,
        offline: bool,
    },
    Pull {
        reference: String,
    },
    Version,
}

/// A command-line mistake; the message is for the user.
#[derive(Debug, PartialEq)]
pub struct Usage(pub String);

impl fmt::Display for Usage {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

pub const USAGE: &str = "usage: gooey [--allow-process] [--offline] FILE.gooey\n       gooey --check [--offline] FILE.gooey\n       gooey pull gooey://HOST[:PORT]/NAME:TAG\n       gooey pull gooey://HOST[:PORT]/NAME@sha256:HEX\n       gooey --version";

fn usage(msg: impl Into<String>) -> Usage {
    Usage(format!("{}\n{USAGE}", msg.into()))
}

/// Parses the arguments after the program name.
pub fn parse(argv: &[String]) -> Result<Cmd, Usage> {
    if argv.first().map(String::as_str) == Some("pull") {
        return parse_pull_args(&argv[1..]);
    }
    let mut check = false;
    let mut offline = false;
    let mut allow_process = false;
    let mut file: Option<PathBuf> = None;
    let mut only_files = false;
    for a in argv {
        if only_files || !a.starts_with('-') || a == "-" {
            if file.is_some() {
                return Err(usage("more than one file"));
            }
            file = Some(PathBuf::from(a));
            continue;
        }
        match a.as_str() {
            "--" => only_files = true,
            "--version" => return Ok(Cmd::Version),
            "--check" => check = true,
            "--allow-process" => allow_process = true,
            "--offline" => offline = true,
            _ => return Err(usage(format!("unknown option {a}"))),
        }
    }
    let Some(file) = file else {
        return Err(usage("no file given"));
    };
    if check && allow_process {
        return Err(usage(
            "--check runs nothing, so --allow-process does not apply",
        ));
    }
    Ok(if check {
        Cmd::Check { file, offline }
    } else {
        Cmd::Run {
            file,
            allow_process,
            offline,
        }
    })
}

/// `gooey pull`'s arguments, after the word `pull`.
fn parse_pull_args(rest: &[String]) -> Result<Cmd, Usage> {
    let [reference] = rest else {
        return Err(usage(
            "pull takes one reference, gooey://<host>[:<port>]/<name>:<tag> or gooey://<host>[:<port>]/<name>@sha256:<hex>",
        ));
    };
    if remote::parse_pull(reference).is_none() {
        return Err(usage(format!(
            "{reference} is not gooey://<host>[:<port>]/<name>:<tag> or gooey://<host>[:<port>]/<name>@sha256:<hex>"
        )));
    }
    Ok(Cmd::Pull {
        reference: reference.clone(),
    })
}

/// Resolves `path` to the directory the player gets as `/` and the
/// document's path inside it (`"/name"`). A symlinked document resolves
/// to its target's directory, so it reads files beside its target, not
/// beside the link.
pub fn document(path: &Path) -> Result<(PathBuf, String), Usage> {
    let full = path
        .canonicalize()
        .map_err(|e| Usage(format!("cannot open {}: {e}", path.display())))?;
    if full.is_dir() {
        return Err(Usage(format!(
            "{} is a directory, not a document",
            path.display()
        )));
    }
    let (Some(dir), Some(name)) = (full.parent(), full.file_name()) else {
        return Err(Usage(format!("{} is not a document", path.display())));
    };
    let name = name.to_str().ok_or_else(|| {
        Usage(format!(
            "{}: the file name is not valid UTF-8",
            path.display()
        ))
    })?;
    Ok((dir.to_path_buf(), format!("/{name}")))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn p(a: &[&str]) -> Result<Cmd, Usage> {
        parse(&a.iter().map(|s| s.to_string()).collect::<Vec<_>>())
    }

    fn run(file: &str, allow_process: bool) -> Result<Cmd, Usage> {
        Ok(Cmd::Run {
            file: file.into(),
            allow_process,
            offline: false,
        })
    }

    #[test]
    fn run_forms() {
        assert_eq!(p(&["a.gooey"]), run("a.gooey", false));
        assert_eq!(p(&["--allow-process", "a.gooey"]), run("a.gooey", true));
        assert_eq!(p(&["a.gooey", "--allow-process"]), run("a.gooey", true));
    }

    #[test]
    fn check_and_version() {
        assert_eq!(
            p(&["--check", "a.gooey"]),
            Ok(Cmd::Check {
                file: "a.gooey".into(),
                offline: false,
            })
        );
        assert_eq!(p(&["--version"]), Ok(Cmd::Version));
    }

    #[test]
    fn dash_dash_allows_a_dashed_file() {
        assert_eq!(p(&["--", "-x.gooey"]), run("-x.gooey", false));
    }

    #[test]
    fn mistakes() {
        assert!(
            p(&["--bogus", "a.gooey"])
                .unwrap_err()
                .0
                .contains("--bogus")
        );
        assert!(p(&[]).unwrap_err().0.contains("no file"));
        assert!(p(&["--check"]).unwrap_err().0.contains("no file"));
        assert!(p(&["a", "b"]).unwrap_err().0.contains("more than one"));
        assert!(p(&["--check", "--allow-process", "a"]).is_err());
    }

    #[test]
    fn pull_form() {
        assert_eq!(
            p(&["pull", "gooey://h/a:v1"]),
            Ok(Cmd::Pull {
                reference: "gooey://h/a:v1".into()
            })
        );
    }

    #[test]
    fn pull_mistakes() {
        let one = "pull takes one reference, gooey://<host>[:<port>]/<name>:<tag> or gooey://<host>[:<port>]/<name>@sha256:<hex>";
        assert!(p(&["pull"]).unwrap_err().0.contains(one));
        assert!(p(&["pull", "a", "b"]).unwrap_err().0.contains(one));
        let bad = "gooey://h/a is not gooey://<host>[:<port>]/<name>:<tag> or gooey://<host>[:<port>]/<name>@sha256:<hex>";
        assert!(p(&["pull", "gooey://h/a"]).unwrap_err().0.contains(bad));
    }

    #[test]
    fn offline_forms() {
        assert_eq!(
            p(&["--offline", "a.gooey"]),
            Ok(Cmd::Run {
                file: "a.gooey".into(),
                allow_process: false,
                offline: true
            })
        );
        assert_eq!(
            p(&["--check", "--offline", "a.gooey"]),
            Ok(Cmd::Check {
                file: "a.gooey".into(),
                offline: true
            })
        );
        assert_eq!(p(&["--", "pull"]), run("pull", false));
    }

    fn scratch(name: &str) -> PathBuf {
        let d = std::env::temp_dir().join(format!("gooey-args-{}-{name}", std::process::id()));
        let _ = std::fs::remove_dir_all(&d);
        std::fs::create_dir_all(&d).unwrap();
        d
    }

    #[test]
    fn document_resolves_a_relative_path() {
        let d = scratch("rel").canonicalize().unwrap();
        std::fs::write(d.join("a.gooey"), "x").unwrap();
        std::fs::create_dir(d.join("sub")).unwrap();
        let (dir, guest) = document(&d.join("sub").join("..").join("a.gooey")).unwrap();
        assert_eq!(dir, d);
        assert_eq!(guest, "/a.gooey");
    }

    #[test]
    fn document_keeps_spaces() {
        let d = scratch("sp").canonicalize().unwrap();
        std::fs::create_dir(d.join("my dir")).unwrap();
        std::fs::write(d.join("my dir").join("my doc.gooey"), "x").unwrap();
        let (dir, guest) = document(&d.join("my dir").join("my doc.gooey")).unwrap();
        assert_eq!(dir, d.join("my dir"));
        assert_eq!(guest, "/my doc.gooey");
    }

    #[test]
    fn document_refuses_a_directory_and_a_missing_file() {
        let d = scratch("bad");
        let e = document(&d).unwrap_err();
        assert!(e.0.contains("directory") && e.0.contains(&d.display().to_string()));
        let missing = d.join("nope.gooey");
        let e = document(&missing).unwrap_err();
        assert!(e.0.contains(&missing.display().to_string()), "{e}");
    }
}
