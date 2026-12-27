//! The command line: what to do, and which document.

use std::fmt;
use std::net::{Ipv4Addr, SocketAddr};
use std::path::{Path, PathBuf};

use gooey_host::escape;
use gooey_host::remote;
use gooey_host::{Capability, Grant};

/// Where a document runs.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Engine {
    /// In this terminal.
    Console,
    /// In a desktop window (`gooey-web`).
    Web,
}

/// How a window draws the document, in place of the document's own
/// `<Gooey Render="…">`.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Render {
    /// As a terminal shows it.
    Cells,
    /// With a desktop's controls and text.
    Desktop,
}

impl Render {
    /// The attribute's value, and the player's `--render`.
    #[cfg_attr(not(feature = "gui"), allow(dead_code))]
    pub fn name(self) -> &'static str {
        match self {
            Render::Cells => "cells",
            Render::Desktop => "desktop",
        }
    }
}

/// What a run or a check says of the document's WASM packages.
#[derive(Debug, Default, PartialEq)]
pub struct Packs {
    /// `--offline`.
    pub offline: bool,
    /// `--strict`: no package calls another.
    pub strict: bool,
    /// What they may do, one per `--allow`.
    pub grants: Vec<Grant>,
}

/// How many instances `gooey serve` keeps, as its options say it: each for
/// one package, or for all with `None`. The last one that fits a package
/// holds, and one that names it comes before one for all.
#[derive(Debug, Default, PartialEq)]
pub struct Keeps {
    /// `--warm [PACKAGE=]N`.
    pub warm: Vec<(Option<String>, usize)>,
    /// `--most [PACKAGE=]N`.
    pub most: Vec<(Option<String>, usize)>,
    /// `--clean PACKAGE`.
    pub clean: Vec<String>,
}

/// Where `gooey serve` listens when it is not told.
pub const LISTEN: SocketAddr = SocketAddr::new(std::net::IpAddr::V4(Ipv4Addr::LOCALHOST), 7373);

/// The most that `--warm` and `--most` take: as many calls as `gooey serve`
/// has connections.
const INSTANCES: usize = 512;

/// What the command line asks for.
#[derive(Debug, PartialEq)]
pub enum Cmd {
    Run {
        file: PathBuf,
        allow_process: bool,
        engine: Engine,
        /// `None`: as the document says. Only with [`Engine::Web`].
        render: Option<Render>,
        packs: Packs,
    },
    /// The file manager's command: the remembered engine, or the picker.
    /// With no file, the OS hands the document over once the event loop
    /// runs (macOS: an open-documents event).
    Picker {
        file: Option<PathBuf>,
    },
    Check {
        file: PathBuf,
        packs: Packs,
    },
    Pull {
        reference: String,
    },
    /// Answers web requests with the functions of the document's packages.
    Serve {
        file: PathBuf,
        listen: SocketAddr,
        keeps: Keeps,
        packs: Packs,
    },
    /// Makes gooey the handler for `.gooey` files, for the current user.
    Register,
    /// Undoes `Register`.
    Unregister,
    /// Clears the remembered engine.
    ForgetEngine,
    /// Clears what pages were allowed on the screen (access.rs).
    ForgetAccess,
    Version,
}

/// A command-line mistake; the message is for the user. An argument or a
/// path in it is escaped (`gooey_host::escape`): the message is printed
/// on the terminal.
#[derive(Debug, PartialEq)]
pub struct Usage(pub String);

impl fmt::Display for Usage {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

pub const USAGE: &str =
    "usage: gooey [--engine console|web] [--allow-process] [--allow GRANT]... [--strict] [--offline] FILE.gooey
       gooey --render cells|desktop [--allow GRANT]... [--strict] [--offline] FILE.gooey
       gooey --picker [FILE.gooey]
       gooey --check [--allow GRANT]... [--strict] [--offline] FILE.gooey
       gooey serve [--listen 127.0.0.1:PORT] [--warm [PACKAGE=]N] [--most [PACKAGE=]N]
             [--clean PACKAGE] [--allow GRANT]... [--strict] [--offline] FILE.gooey
       gooey pull gooey://HOST[:PORT]/NAME:TAG
       gooey pull gooey://HOST[:PORT]/NAME@sha256:HEX
       gooey register | unregister
       gooey settings --forget | --forget-access
       gooey --version
GRANT lets one WASM package do one thing. PACKAGE is its Id in the document, or
its digest.
       PACKAGE=env:NAME[,NAME...]   read those environment variables
       PACKAGE=fs:DIR               read the files under DIR
       PACKAGE=net:https://HOST[,...]   send HTTP requests to those addresses
       'PACKAGE=exec:NAME=PROGRAM ARG...'   run that command, by that name;
                                    a last ... lets the page add arguments
       PACKAGE=pack:PACKAGE         call that other package of the document
With --strict, or GOOEY_STRICT=1, no package calls another.
gooey serve answers web requests of this machine with the functions of the
document's WASM packages. A package has at most --most instances (8), of which
--warm (0) are started before a call needs them; with --clean each call gets a
new one.";

fn usage(msg: impl Into<String>) -> Usage {
    Usage(format!("{}\n{USAGE}", msg.into()))
}

/// The command for this launch: `exe` is this executable's path, and
/// `macos` whether this is macOS. There, inside an app bundle
/// (`…/Name.app/Contents/MacOS/gooey`), a `-psn_…` argument (which macOS
/// can pass to a bundle's first launch) is dropped, and a launch with no
/// other arguments is the OS opening the app for a document: `--picker`
/// with no file. Every other launch is [`parse`] of `argv`.
pub fn command(argv: &[String], exe: &Path, macos: bool) -> Result<Cmd, Usage> {
    if !(macos && in_app_bundle(exe)) {
        return parse(argv, macos);
    }
    let argv: Vec<String> = argv
        .iter()
        .filter(|a| !a.starts_with("-psn_"))
        .cloned()
        .collect();
    if argv.is_empty() {
        return Ok(Cmd::Picker { file: None });
    }
    parse(&argv, macos)
}

/// Whether `exe` is an app bundle's executable, `….app/Contents/MacOS/X`.
fn in_app_bundle(exe: &Path) -> bool {
    let mut up = exe.ancestors().skip(1);
    let (Some(macos), Some(contents), Some(app)) = (up.next(), up.next(), up.next()) else {
        return false;
    };
    macos.file_name().is_some_and(|n| n == "MacOS")
        && contents.file_name().is_some_and(|n| n == "Contents")
        && app.extension().is_some_and(|e| e == "app")
}

/// Parses the arguments after the program name. `pull`, `serve`,
/// `register`, `unregister` and `settings` are commands only as the first argument;
/// `gooey -- register` runs a document named `register`. `--picker` with
/// no file is valid only when `macos` is true: only macOS hands the
/// document over after the start. `--allow-process` applies to the
/// console engine only: a window run has no processes. `--render` applies
/// to a window only, and with no `--engine` it asks for one.
pub fn parse(argv: &[String], macos: bool) -> Result<Cmd, Usage> {
    if let Some((first, rest)) = argv.split_first() {
        match first.as_str() {
            "pull" => return parse_pull_args(rest),
            "serve" => return parse_serve_args(rest),
            "register" | "unregister" => {
                if let Some(extra) = rest.first() {
                    return Err(usage(format!(
                        "{first} takes no arguments, not {}",
                        escape::controls(extra)
                    )));
                }
                return Ok(if first == "register" {
                    Cmd::Register
                } else {
                    Cmd::Unregister
                });
            }
            "settings" => {
                return match rest {
                    [forget] if forget == "--forget" => Ok(Cmd::ForgetEngine),
                    [forget] if forget == "--forget-access" => Ok(Cmd::ForgetAccess),
                    _ => Err(usage("settings takes --forget or --forget-access")),
                };
            }
            _ => {}
        }
    }

    let mut check = false;
    let mut packs = Packs::default();
    let mut picker = false;
    let mut allow_process = false;
    let mut engine: Option<Engine> = None;
    let mut render: Option<Render> = None;
    let mut file: Option<PathBuf> = None;
    let mut only_files = false;
    let mut args = argv.iter();
    while let Some(a) = args.next() {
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
            "--picker" => picker = true,
            "--allow-process" => allow_process = true,
            "--allow" => packs.grants.push(grant(args.next())?),
            "--offline" => packs.offline = true,
            "--strict" => packs.strict = true,
            "--engine" => {
                if engine.is_some() {
                    return Err(usage("--engine is given more than once"));
                }
                engine = Some(match args.next().map(String::as_str) {
                    Some("console") => Engine::Console,
                    Some("web") => Engine::Web,
                    Some(other) => {
                        return Err(usage(format!(
                            "unknown engine {}; the engines are console and web",
                            escape::controls(other)
                        )));
                    }
                    None => return Err(usage("--engine needs console or web")),
                });
            }
            "--render" => {
                if render.is_some() {
                    return Err(usage("--render is given more than once"));
                }
                render = Some(match args.next().map(String::as_str) {
                    Some("cells") => Render::Cells,
                    Some("desktop") => Render::Desktop,
                    Some(other) => {
                        return Err(usage(format!(
                            "unknown render {}; a window draws cells or desktop",
                            escape::controls(other)
                        )));
                    }
                    None => return Err(usage("--render needs cells or desktop")),
                });
            }
            _ => {
                return Err(usage(format!("unknown option {}", escape::controls(a))));
            }
        }
    }
    if render.is_some() && (check || picker || engine == Some(Engine::Console)) {
        return Err(usage(
            "--render says how a window draws a document, so it goes with --engine web only",
        ));
    }
    if check && picker {
        return Err(usage("--check and --picker do not go together"));
    }
    if check && allow_process {
        return Err(usage(
            "--check runs nothing, so --allow-process does not apply",
        ));
    }
    if check && engine.is_some() {
        return Err(usage("--check runs nothing, so --engine does not apply"));
    }
    if picker && engine.is_some() {
        return Err(usage(
            "--picker asks for the engine, so --engine does not apply",
        ));
    }
    if picker && packs.offline {
        return Err(usage(
            "--picker takes no --offline; set GOOEY_OFFLINE=1 instead",
        ));
    }
    if picker && packs.strict {
        return Err(usage(
            "--picker takes no --strict; set GOOEY_STRICT=1 instead",
        ));
    }
    strict_calls_nothing(&packs)?;
    if picker && allow_process {
        return Err(usage(
            "--picker grants nothing, so --allow-process does not apply",
        ));
    }
    if picker && !packs.grants.is_empty() {
        return Err(usage("--picker grants nothing, so --allow does not apply"));
    }
    if render.is_some() {
        engine = Some(Engine::Web);
    }
    if engine == Some(Engine::Web) && allow_process {
        return Err(usage(
            "--allow-process applies to the console engine only, not to --engine web",
        ));
    }
    if picker {
        if file.is_none() && !macos {
            return Err(usage(
                "--picker needs a file; only macOS hands one over after the start",
            ));
        }
        return Ok(Cmd::Picker { file });
    }
    let Some(file) = file else {
        return Err(usage("no file given"));
    };
    Ok(if check {
        Cmd::Check { file, packs }
    } else {
        Cmd::Run {
            file,
            allow_process,
            engine: engine.unwrap_or(Engine::Console),
            render,
            packs,
        }
    })
}

/// `--allow`'s value.
fn grant(value: Option<&String>) -> Result<Grant, Usage> {
    let Some(grant) = value else {
        return Err(usage(
            "--allow needs PACKAGE=env:NAME, PACKAGE=fs:DIR, PACKAGE=net:https://HOST, PACKAGE=exec:NAME=PROGRAM or PACKAGE=pack:PACKAGE",
        ));
    };
    Grant::parse(grant).map_err(|e| {
        usage(format!(
            "--allow {}: {}",
            escape::controls(grant),
            escape::controls(e)
        ))
    })
}

fn strict_calls_nothing(packs: &Packs) -> Result<(), Usage> {
    let calls = |g: &Grant| g.capability == Capability::Pack;
    if packs.strict && packs.grants.iter().any(calls) {
        return Err(usage(
            "with --strict no package calls another, so --allow PACKAGE=pack:PACKAGE does not apply",
        ));
    }
    Ok(())
}

/// `gooey serve`'s arguments, after the word `serve`.
fn parse_serve_args(rest: &[String]) -> Result<Cmd, Usage> {
    let mut packs = Packs::default();
    let mut keeps = Keeps::default();
    let mut listen: Option<SocketAddr> = None;
    let mut file: Option<PathBuf> = None;
    let mut only_files = false;
    let mut args = rest.iter();
    while let Some(a) = args.next() {
        if only_files || !a.starts_with('-') || a == "-" {
            if file.is_some() {
                return Err(usage("more than one file"));
            }
            file = Some(PathBuf::from(a));
            continue;
        }
        match a.as_str() {
            "--" => only_files = true,
            "--allow" => packs.grants.push(grant(args.next())?),
            "--offline" => packs.offline = true,
            "--strict" => packs.strict = true,
            "--listen" => {
                if listen.is_some() {
                    return Err(usage("--listen is given more than once"));
                }
                let address = args.next().and_then(|a| a.parse().ok());
                listen = Some(address.ok_or_else(|| {
                    usage("--listen needs an address and a port, such as 127.0.0.1:7373")
                })?);
            }
            "--warm" => keeps.warm.push(instances(a, args.next(), 0)?),
            "--most" => keeps.most.push(instances(a, args.next(), 1)?),
            "--clean" => match args.next() {
                Some(package) => keeps.clean.push(package.clone()),
                None => return Err(usage("--clean needs PACKAGE")),
            },
            _ => {
                return Err(usage(format!(
                    "serve has no option {}",
                    escape::controls(a)
                )));
            }
        }
    }
    strict_calls_nothing(&packs)?;
    let Some(file) = file else {
        return Err(usage("no file given"));
    };
    Ok(Cmd::Serve {
        file,
        listen: listen.unwrap_or(LISTEN),
        keeps,
        packs,
    })
}

/// `[PACKAGE=]N`, with N at least `least`.
fn instances(
    option: &str,
    value: Option<&String>,
    least: usize,
) -> Result<(Option<String>, usize), Usage> {
    let (package, n) = match value.and_then(|v| v.rsplit_once('=')) {
        Some((package, n)) => (Some(package.to_owned()), Some(n)),
        None => (None, value.map(String::as_str)),
    };
    let n = n.and_then(|n| n.parse().ok());
    match n.filter(|n| (least..=INSTANCES).contains(n)) {
        Some(n) => Ok((package, n)),
        None => Err(usage(format!(
            "{option} needs N or PACKAGE=N, with N from {least} to {INSTANCES}"
        ))),
    }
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
            "{} is not gooey://<host>[:<port>]/<name>:<tag> or gooey://<host>[:<port>]/<name>@sha256:<hex>",
            escape::controls(reference)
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
    let shown = || escape::path(path);
    let full = path
        .canonicalize()
        .map_err(|e| Usage(format!("cannot open {}: {e}", shown())))?;
    if full.is_dir() {
        return Err(Usage(format!("{} is a directory, not a document", shown())));
    }
    let (Some(dir), Some(name)) = (full.parent(), full.file_name()) else {
        return Err(Usage(format!("{} is not a document", shown())));
    };
    let name = name
        .to_str()
        .ok_or_else(|| Usage(format!("{}: the file name is not valid UTF-8", shown())))?;
    Ok((dir.to_path_buf(), format!("/{name}")))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn argv(a: &[&str]) -> Vec<String> {
        a.iter().map(|s| s.to_string()).collect()
    }

    /// Parses as on Linux and Windows.
    fn p(a: &[&str]) -> Result<Cmd, Usage> {
        parse(&argv(a), false)
    }

    /// Parses as on macOS.
    fn p_mac(a: &[&str]) -> Result<Cmd, Usage> {
        parse(&argv(a), true)
    }

    fn run(file: &str, allow_process: bool) -> Result<Cmd, Usage> {
        Ok(Cmd::Run {
            file: file.into(),
            allow_process,
            engine: Engine::Console,
            render: None,
            packs: Packs::default(),
        })
    }

    #[test]
    fn allow_adds_one_grant_each() {
        let args = |a: &[&str]| parse(&a.iter().map(|s| s.to_string()).collect::<Vec<_>>(), false);
        let grants = |cmd| match cmd {
            Ok(Cmd::Run { packs, .. } | Cmd::Check { packs, .. }) => packs.grants,
            other => panic!("{other:?}"),
        };
        let both = ["--allow", "a=env:HOME", "--allow", "b=env:X,Y", "p.gooey"];
        let want = vec![
            Grant::parse("a=env:HOME").unwrap(),
            Grant::parse("b=env:X,Y").unwrap(),
        ];
        assert_eq!(grants(args(&both)), want);
        assert_eq!(grants(args(&[&["--check"], &both[..]].concat())), want);
        assert_eq!(
            grants(args(&[&["--engine", "web"], &both[..]].concat())),
            want
        );
        for (bad, why) in [
            (
                &["--allow"][..],
                "--allow needs PACKAGE=env:NAME, PACKAGE=fs:DIR, PACKAGE=net:https://HOST, PACKAGE=exec:NAME=PROGRAM or PACKAGE=pack:PACKAGE",
            ),
            (
                &["--allow", "a=env", "p.gooey"],
                "--allow a=env: env needs the names",
            ),
            (&["--allow", "a=\x1b[2Jx:y", "p.gooey"], r"\x1b[2J"),
            (
                &["--picker", "--allow", "a=env:X", "p.gooey"],
                "--picker grants nothing",
            ),
        ] {
            let Err(Usage(e)) = args(bad) else {
                panic!("{bad:?} was accepted")
            };
            assert!(e.contains(why) && !e.contains('\x1b'), "{bad:?}: {e}");
        }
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
                packs: Packs::default(),
            })
        );
        assert_eq!(p(&["--version"]), Ok(Cmd::Version));
    }

    #[test]
    fn dash_dash_allows_a_dashed_file() {
        assert_eq!(p(&["--", "-x.gooey"]), run("-x.gooey", false));
    }

    #[test]
    fn engine_web() {
        let web = Ok(Cmd::Run {
            file: "a.gooey".into(),
            allow_process: false,
            engine: Engine::Web,
            render: None,
            packs: Packs::default(),
        });
        assert_eq!(p(&["--engine", "web", "a.gooey"]), web);
        assert_eq!(p(&["a.gooey", "--engine", "web"]), web);
        assert_eq!(
            p(&["--engine", "console", "a.gooey"]),
            run("a.gooey", false)
        );
        assert_eq!(
            p(&["--engine", "console", "--allow-process", "a.gooey"]),
            Ok(Cmd::Run {
                file: "a.gooey".into(),
                allow_process: true,
                engine: Engine::Console,
                render: None,
                packs: Packs::default(),
            })
        );
    }

    #[test]
    fn render_is_for_a_window() {
        let web = |render| {
            Ok(Cmd::Run {
                file: "a.gooey".into(),
                allow_process: false,
                engine: Engine::Web,
                render: Some(render),
                packs: Packs::default(),
            })
        };
        assert_eq!(p(&["--render", "cells", "a.gooey"]), web(Render::Cells));
        assert_eq!(
            p(&["--engine", "web", "a.gooey", "--render", "desktop"]),
            web(Render::Desktop)
        );
        for argv in [
            &["--render", "cells", "--engine", "console", "a.gooey"][..],
            &["--check", "--render", "cells", "a.gooey"],
            &["--picker", "--render", "cells", "a.gooey"],
        ] {
            let e = p(argv).unwrap_err();
            assert!(e.0.contains("goes with --engine web only"), "{argv:?}: {e}");
        }
        let e = p(&["--render", "cells", "--allow-process", "a.gooey"]).unwrap_err();
        assert!(e.0.contains("console engine only"), "{e}");
        let e = p(&["--render", "pixels", "a.gooey"]).unwrap_err();
        assert!(e.0.contains("unknown render pixels"), "{e}");
        let e = p(&["--render", "\x1b[2J", "a.gooey"]).unwrap_err();
        assert!(e.0.contains(r"unknown render \x1b[2J;"), "{e}");
        let e = p(&["a.gooey", "--render"]).unwrap_err();
        assert!(e.0.contains("--render needs"), "{e}");
        let e = p(&["--render", "cells", "--render", "desktop", "a.gooey"]).unwrap_err();
        assert!(e.0.contains("more than once"), "{e}");
    }

    #[test]
    fn allow_process_with_engine_web_is_usage() {
        for argv in [
            &["--engine", "web", "--allow-process", "a.gooey"][..],
            &["--allow-process", "a.gooey", "--engine", "web"],
        ] {
            let e = p(argv).unwrap_err();
            assert!(
                e.0.contains("--allow-process applies to the console engine only"),
                "{argv:?}: {e}"
            );
        }
    }

    #[test]
    fn engine_unknown_is_usage() {
        let e = p(&["--engine", "gtk", "a.gooey"]).unwrap_err();
        assert!(e.0.contains("unknown engine gtk"), "{e}");
        let e = p(&["a.gooey", "--engine"]).unwrap_err();
        assert!(e.0.contains("--engine needs"), "{e}");
        let e = p(&["--engine", "web", "--engine", "console", "a.gooey"]).unwrap_err();
        assert!(e.0.contains("more than once"), "{e}");
        let e = p(&["--check", "--engine", "web", "a.gooey"]).unwrap_err();
        assert!(e.0.contains("--engine does not apply"), "{e}");
    }

    #[test]
    fn picker_takes_a_file() {
        let picker = Ok(Cmd::Picker {
            file: Some("my doc.gooey".into()),
        });
        assert_eq!(p(&["--picker", "my doc.gooey"]), picker);
        assert_eq!(p(&["my doc.gooey", "--picker"]), picker);
        let e = p(&["--picker", "--allow-process", "a.gooey"]).unwrap_err();
        assert!(e.0.contains("--allow-process does not apply"), "{e}");
        let e = p(&["--picker", "--check", "a.gooey"]).unwrap_err();
        assert!(e.0.contains("do not go together"), "{e}");
    }

    #[test]
    fn picker_without_a_file_is_macos_only() {
        // macOS: the document arrives as an open-documents event.
        assert_eq!(p_mac(&["--picker"]), Ok(Cmd::Picker { file: None }));
        let e = p_mac(&["--picker", "--allow-process"]).unwrap_err();
        assert!(e.0.contains("--allow-process does not apply"), "{e}");
        let e = p_mac(&["--picker", "--engine", "web"]).unwrap_err();
        assert!(e.0.contains("--engine does not apply"), "{e}");
        // Elsewhere nothing hands one over.
        let e = p(&["--picker"]).unwrap_err();
        assert!(e.0.contains("--picker needs a file"), "{e}");
        // A file works on both.
        let picker = Ok(Cmd::Picker {
            file: Some("a.gooey".into()),
        });
        assert_eq!(p(&["--picker", "a.gooey"]), picker);
        assert_eq!(p_mac(&["--picker", "a.gooey"]), picker);
    }

    #[test]
    fn a_mac_app_bundle_ignores_a_psn_argument() {
        let bundled = Path::new("/Applications/Gooey.app/Contents/MacOS/gooey");
        assert_eq!(
            command(&argv(&["-psn_0_1234567"]), bundled, true),
            Ok(Cmd::Picker { file: None })
        );
        assert_eq!(
            command(&argv(&["-psn_0_1234567", "a.gooey"]), bundled, true),
            run("a.gooey", false)
        );
        // Outside a bundle, or off macOS, it is an unknown option.
        let plain = Path::new("/usr/local/bin/gooey");
        let e = command(&argv(&["-psn_0_1234567"]), plain, true).unwrap_err();
        assert!(e.0.contains("unknown option -psn_0_1234567"), "{e}");
        let e = command(&argv(&["-psn_0_1234567"]), bundled, false).unwrap_err();
        assert!(e.0.contains("unknown option -psn_0_1234567"), "{e}");
    }

    #[test]
    fn a_bare_launch_from_a_mac_app_bundle_is_the_picker() {
        let bundled = Path::new("/Applications/Gooey.app/Contents/MacOS/gooey");
        let picker = Ok(Cmd::Picker { file: None });
        assert_eq!(command(&[], bundled, true), picker);
        // Off macOS, or with arguments, or outside a bundle: the command line.
        assert!(command(&[], bundled, false).is_err());
        assert_eq!(
            command(&["a.gooey".into()], bundled, true),
            run("a.gooey", false)
        );
        for exe in [
            "/usr/local/bin/gooey",
            "/Applications/Gooey/Contents/MacOS/gooey",
            "/Applications/Gooey.app/Contents/Resources/gooey",
            "/Gooey.app/MacOS/gooey",
            "gooey",
        ] {
            let e = command(&[], Path::new(exe), true).unwrap_err();
            assert!(e.0.contains("no file"), "{exe}: {e}");
        }
    }

    #[test]
    fn picker_and_engine_together_is_usage() {
        for argv in [
            &["--picker", "--engine", "web", "a.gooey"][..],
            &["--engine", "console", "--picker", "a.gooey"],
        ] {
            let e = p(argv).unwrap_err();
            assert!(e.0.contains("--engine does not apply"), "{argv:?}: {e}");
        }
    }

    #[test]
    fn register_and_unregister() {
        assert_eq!(p(&["register"]), Ok(Cmd::Register));
        assert_eq!(p(&["unregister"]), Ok(Cmd::Unregister));
        let e = p(&["register", "a.gooey"]).unwrap_err();
        assert!(e.0.contains("takes no arguments"), "{e}");
        assert!(p(&["unregister", "--all"]).is_err());
        // Only the first argument is a command.
        assert_eq!(p(&["--", "register"]), run("register", false));
        let e = p(&["a.gooey", "register"]).unwrap_err();
        assert!(e.0.contains("more than one"), "{e}");
    }

    #[test]
    fn settings_forget() {
        assert_eq!(p(&["settings", "--forget"]), Ok(Cmd::ForgetEngine));
        for argv in [
            &["settings"][..],
            &["settings", "--bogus"],
            &["settings", "--forget", "x"],
        ] {
            let e = p(argv).unwrap_err();
            assert!(e.0.contains("settings takes --forget"), "{argv:?}: {e}");
        }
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
        let shown = p(&["pull", "gooey://h/\x1b[2J"]).unwrap_err().0;
        assert!(shown.contains(r"gooey://h/\x1b[2J is not"), "{shown}");
    }

    #[test]
    fn strict_forms() {
        for args in [
            &["--strict", "a.gooey"][..],
            &["--check", "--strict", "a.gooey"],
        ] {
            match p(args) {
                Ok(Cmd::Run { packs, .. } | Cmd::Check { packs, .. }) => assert!(packs.strict),
                other => panic!("{args:?}: {other:?}"),
            }
        }
        for (args, why) in [
            (&["--picker", "--strict", "a.gooey"][..], "GOOEY_STRICT=1"),
            (
                &["--strict", "--allow", "a=pack:b", "a.gooey"],
                "no package calls another",
            ),
        ] {
            assert!(p(args).unwrap_err().0.contains(why), "{args:?}");
        }
    }

    #[test]
    fn offline_forms() {
        assert_eq!(
            p(&["--offline", "a.gooey"]),
            Ok(Cmd::Run {
                file: "a.gooey".into(),
                allow_process: false,
                engine: Engine::Console,
                render: None,
                packs: Packs {
                    offline: true,
                    ..Packs::default()
                },
            })
        );
        assert_eq!(
            p(&["--check", "--offline", "a.gooey"]),
            Ok(Cmd::Check {
                file: "a.gooey".into(),
                packs: Packs {
                    offline: true,
                    ..Packs::default()
                },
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

    #[test]
    fn serve_takes_an_address_and_how_many_to_keep() {
        assert_eq!(
            p(&["serve", "a.gooey"]),
            Ok(Cmd::Serve {
                file: "a.gooey".into(),
                listen: "127.0.0.1:7373".parse().unwrap(),
                keeps: Keeps::default(),
                packs: Packs::default(),
            })
        );
        let all = [
            "serve",
            "--listen",
            "[::1]:0",
            "--warm",
            "2",
            "--warm",
            "acme/a=1",
            "--most",
            "acme/a=3",
            "--clean",
            "acme/b",
            "--allow",
            "acme/a=env:HOME",
            "--offline",
            "--",
            "--strict",
        ];
        assert_eq!(
            p(&all),
            Ok(Cmd::Serve {
                file: "--strict".into(),
                listen: "[::1]:0".parse().unwrap(),
                keeps: Keeps {
                    warm: vec![(None, 2), (Some("acme/a".into()), 1)],
                    most: vec![(Some("acme/a".into()), 3)],
                    clean: vec!["acme/b".into()],
                },
                packs: Packs {
                    offline: true,
                    strict: false,
                    grants: vec![Grant::parse("acme/a=env:HOME").unwrap()],
                },
            })
        );
    }

    #[test]
    fn serve_says_what_is_wrong() {
        for (args, says) in [
            (&["serve"][..], "no file given"),
            (&["serve", "a", "b"], "more than one file"),
            (&["serve", "--check", "a"], "serve has no option --check"),
            (&["serve", "--listen", "7373", "a"], "--listen needs"),
            (&["serve", "--listen"], "--listen needs"),
            (&["serve", "--warm", "x", "a"], "--warm needs"),
            (&["serve", "--warm", "p=-1", "a"], "from 0 to 512"),
            (&["serve", "--most", "0", "a"], "from 1 to 512"),
            (&["serve", "--most", "513", "a"], "from 1 to 512"),
            (&["serve", "--clean"], "--clean needs"),
            (
                &["serve", "--strict", "--allow", "a=pack:b", "a"],
                "with --strict",
            ),
        ] {
            let error = p(args).unwrap_err().0;
            assert!(error.contains(says), "{args:?}: {error}");
        }
    }
}
