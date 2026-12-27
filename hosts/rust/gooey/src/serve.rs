//! `gooey serve`: answers web requests of this machine with the functions of a
//! document's WASM packages (`docs/functions.md`). It is the document that
//! says which packages, and pins them, so the same file is a page and what is
//! served. Nothing of it is drawn.

use std::io::{IsTerminal, Write};
use std::net::SocketAddr;
use std::path::Path;
use std::sync::Arc;

use gooey_host::packs::PackHost;
use gooey_host::packs::node::{Deployed, Keep, Node, NodeLimits, Offered, STACK};
use gooey_host::player::gooey::host::packs::LoadError;
use gooey_host::player::gooey::pack::types::Kind;
use gooey_host::serve::{self, CALLER};
use gooey_host::telemetry::Telemetry;
use gooey_host::terminal;
use gooey_host::{Capability, Grant, MemoryOutputPipe, PackPolicy, PlayerOptions, escape};
use serde::Deserialize;

use crate::access::Access;
use crate::args::{self, Keeps, Packs, Usage};
use crate::{access, allowed_here, engine, page_policy, report, run_player};

/// What the player's `--packages` prints.
#[derive(Deserialize)]
struct Declared {
    strict: bool,
    packages: Vec<Package>,
}

#[derive(Deserialize)]
struct Package {
    id: String,
    source: String,
    digest: String,
}

pub fn serve(file: &Path, listen: SocketAddr, keeps: &Keeps, packs: Packs) -> Result<u8, Usage> {
    let (dir, guest) = args::document(file)?;
    let listener = match serve::listen(listen) {
        Ok(listener) => listener,
        Err(e) => return Ok(failed(e)),
    };
    let mut policy = page_policy(packs)?;
    if policy.grants.is_empty() {
        match allowed(file) {
            Ok(grants) => policy.grants = grants,
            Err(code) => return Ok(code),
        }
    }
    let get = |name: &str| std::env::var(name).ok();
    let tell = |line: &str| eprintln!("gooey: {}", escape::controls(line));
    let telemetry = match Telemetry::from_env(get, tell) {
        Ok(telemetry) => telemetry,
        Err(e) => return Ok(failed(escape::controls(e))),
    };
    policy.telemetry = telemetry.clone();
    let declared = match declared(&dir, guest) {
        Ok(declared) => declared,
        Err(code) => return Ok(code),
    };
    let packages = match deployed(&declared.packages, keeps) {
        Ok(packages) => packages,
        Err(e) => {
            return Ok(failed(format!(
                "{}: {}",
                escape::path(file),
                escape::controls(e)
            )));
        }
    };
    policy.strict |= declared.strict;
    // Who starts this asked for exactly that.
    policy.grants.extend(packages.iter().map(|p| Grant {
        package: CALLER.into(),
        capability: Capability::Pack,
        scope: vec![p.id.clone()],
        command: None,
    }));
    let file = escape::path(file).to_string();
    // The packs run on it while they are loaded, and need the room.
    let run = move || {
        let host = PackHost::new(dir, policy).map_err(|e| format!("{e:#}"))?;
        let limits = NodeLimits {
            running: at_once(&packages),
            ..NodeLimits::default()
        };
        let node =
            Node::new(host, packages, limits).map_err(|(id, e)| format!("{id}: {}", why(e)))?;
        let address = listener.local_addr().map_err(|e| e.to_string())?;
        let mut welcome = welcome(&file, address, node.offers());
        if telemetry.is_on() {
            welcome = format!("Traces and metrics are sent, as OTEL_* says.\n{welcome}");
        }
        let stop = async move {
            let stop = serve::asked_to_stop();
            // Now a signal stops it as it should, so it can say it is there.
            println!("{welcome}");
            let _ = std::io::stdout().flush();
            match stop {
                Ok(stop) => stop.await,
                // Then a signal ends the process at once.
                Err(_) => std::future::pending().await,
            }
        };
        let served = serve::serve(Arc::new(node), listener, stop);
        telemetry.stop();
        served.map_err(|e| e.to_string())
    };
    let thread = std::thread::Builder::new()
        .name("gooey-serve".into())
        .stack_size(STACK)
        .spawn(run);
    let ended = match thread.map(|t| t.join()) {
        Ok(Ok(ended)) => ended,
        // It said why on stderr, as every panic does.
        Ok(Err(_)) => return Ok(1),
        Err(e) => Err(format!("starting a thread: {e}")),
    };
    Ok(match ended {
        Ok(()) => 0,
        Err(e) => failed(escape::controls(e)),
    })
}

/// Why a package was not loaded.
fn why(e: LoadError) -> String {
    match e {
        LoadError::Refused(m) | LoadError::NotFound(m) | LoadError::Invalid(m) => m,
        LoadError::DigestMismatch(m) => {
            format!(
                "its file is {}, and the document pins {}",
                m.actual, m.declared
            )
        }
        LoadError::ForbiddenImport(m) => format!("it imports {m}, which a package may not"),
        LoadError::Trapped(m) => format!("it failed while it started: {m}"),
    }
}

fn failed(why: impl std::fmt::Display) -> u8 {
    eprintln!("gooey: {why}");
    1
}

/// What the packages may do, when no `--allow` says it: what the page asks for
/// and was allowed for being served. What it was allowed when it was opened
/// does not count, because then nobody else could have it do that.
fn allowed(file: &Path) -> Result<Vec<Grant>, u8> {
    let asked = access::asked(file).map(|asked| asked.map(Access::served));
    if std::io::stdin().is_terminal() && std::io::stdout().is_terminal() {
        return allowed_here(asked);
    }
    let asked = asked.map_err(|e| failed(escape::controls(e)))?;
    let Some(asked) = asked else {
        return Ok(Vec::new());
    };
    if engine::config_dir().is_some_and(|c| asked.remembered(&c)) {
        return Ok(asked.grants);
    }
    Err(failed(format!(
        "{} asks to use this computer. It wants to:\n  - {}\nServe it once in a terminal to be \
         asked, or say with --allow what it may do",
        asked.name(),
        asked.lines.join("\n  - ")
    )))
}

/// Asks the player which packages the document declares. The error is its
/// exit code, and it has said why.
fn declared(dir: &Path, guest: String) -> Result<Declared, u8> {
    let out = MemoryOutputPipe::new(1 << 20);
    let code = run_player(PlayerOptions {
        args: vec!["gooey".into(), "--packages".into(), guest],
        env: Vec::new(),
        dir: dir.into(),
        processes: None,
        console_size: None,
        packs: PackPolicy {
            wasm: false,
            ..PackPolicy::default()
        },
        view: None,
        stdin: Some(terminal::no_input()),
        stdout: Some(Box::new(out.clone())),
        stderr: Some(terminal::escaped_stderr()),
    });
    match report(code) {
        0 => serde_json::from_slice(&out.contents())
            .map_err(|e| failed(format!("reading the document's packages: {e}"))),
        code => Err(code),
    }
}

/// The packages to serve, each kept as the options say.
fn deployed(packages: &[Package], keeps: &Keeps) -> Result<Vec<Deployed>, String> {
    if packages.is_empty() {
        return Err("it declares no WASM package, so there is no function to serve".into());
    }
    if packages.iter().any(|p| p.id == CALLER) {
        return Err(format!(
            "a package named {CALLER} cannot be served: grants name web requests that way"
        ));
    }
    let named = (keeps.warm.iter().chain(&keeps.most))
        .filter_map(|(id, _)| id.as_ref())
        .chain(&keeps.clean);
    for id in named {
        if !packages.iter().any(|p| p.id == *id) {
            return Err(format!("it declares no WASM package {id}"));
        }
    }
    let of = |list: &[(Option<String>, usize)], id: &str| {
        let last = |wanted: Option<&str>| {
            let mut fits = list.iter().rev().filter(|(p, _)| p.as_deref() == wanted);
            fits.next().map(|(_, n)| *n)
        };
        last(Some(id)).or_else(|| last(None))
    };
    (packages.iter())
        .map(|p| {
            let default = Keep::default();
            let least = of(&keeps.warm, &p.id).unwrap_or(default.least);
            let most = of(&keeps.most, &p.id);
            if most.is_some_and(|most| most < least) {
                return Err(format!(
                    "{}: --warm {least} is more than --most lets it have",
                    p.id
                ));
            }
            Ok(Deployed {
                id: p.id.clone(),
                source: p.source.clone(),
                digest: p.digest.clone(),
                keep: Keep {
                    least,
                    most: most.unwrap_or(default.most.max(least)),
                    clean: keeps.clean.contains(&p.id),
                },
            })
        })
        .collect()
}

/// The calls that run at once: what a node lets run by itself, or all that
/// one package was given.
fn at_once(packages: &[Deployed]) -> usize {
    let most = packages.iter().map(|p| p.keep.most).max();
    most.unwrap_or(0).max(NodeLimits::default().running)
}

/// What is served, where, and one call to try.
fn welcome<'a>(
    file: &str,
    address: SocketAddr,
    offers: impl Iterator<Item = &'a Offered>,
) -> String {
    let at = format!("http://{address}/functions");
    let mut text = format!("The functions of {file} are at {at}\n");
    let mut example = None;
    for offer in offers {
        text += &format!("  {}\n", escape::controls(&offer.id));
        for f in &offer.functions {
            let signature = offer.signatures.iter().find(|s| s.name == f.name);
            let takes = signature.map_or(&[][..], |s| &s.parameters[..]);
            text += &format!("    {}", escape::controls(&f.name));
            text += "\n";
            if example.is_none() {
                let arguments: Vec<_> = match signature {
                    Some(_) => takes.iter().map(|k| sample(*k)).collect(),
                    None => vec![sample(Kind::Text)],
                };
                example = Some(format!(
                    "curl --json '[{}]' {at}/{}/{}",
                    arguments.join(", "),
                    encoded(&offer.id),
                    encoded(&f.name)
                ));
            }
        }
    }
    if let Some(example) = example {
        text += &format!("Try one:\n  {example}\n");
    }
    text + "Only programs on this machine can call them. ctrl+c stops this."
}

/// An argument of `kind`, for a shell's single quotes.
fn sample(kind: Kind) -> &'static str {
    match kind {
        Kind::Text => r#""hello""#,
        Kind::Int => "1",
        Kind::Boolean => "true",
        Kind::Float => "1.5",
        Kind::Duration => "1000000000",
        Kind::Color => r##""#3366ff""##,
        Kind::Json => "[1, 2, 3]",
        // One dot, as a PNG.
        Kind::Image => concat!(
            r#""iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9"#,
            r#"awAAAABJRU5ErkJggg==""#
        ),
    }
}

/// `text` in a URL's path, its slashes kept: only what neither a URL nor a
/// shell reads as something else stays as it is.
fn encoded(text: &str) -> String {
    let plain = |b: u8| b.is_ascii_alphanumeric() || b"-._~/:@".contains(&b);
    (text.bytes())
        .map(|b| match plain(b) {
            true => char::from(b).to_string(),
            false => format!("%{b:02X}"),
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn packages(ids: &[&str]) -> Vec<Package> {
        let package = |id: &&str| Package {
            id: id.to_string(),
            source: "a.wasm".into(),
            digest: String::new(),
        };
        ids.iter().map(package).collect()
    }

    #[test]
    fn what_names_a_package_comes_before_what_is_for_all() {
        let keeps = Keeps {
            warm: vec![(Some("a".into()), 3), (None, 1), (None, 2)],
            most: vec![(Some("a".into()), 4)],
            clean: vec!["b".into()],
        };
        let kept = deployed(&packages(&["a", "b"]), &keeps).unwrap();
        let kept: Vec<_> = kept
            .iter()
            .map(|d| (d.keep.least, d.keep.most, d.keep.clean))
            .collect();
        assert_eq!(kept, [(3, 4, false), (2, 8, true)]);
        // More warm ones than the most there are by default.
        let keeps = Keeps {
            warm: vec![(None, 20)],
            ..Keeps::default()
        };
        assert_eq!(
            deployed(&packages(&["a"]), &keeps).unwrap()[0].keep.most,
            20
        );
    }

    #[test]
    fn a_package_runs_as_many_calls_as_it_was_given() {
        let with = |most: usize| {
            let keeps = Keeps {
                most: vec![(Some("a".into()), most)],
                ..Keeps::default()
            };
            at_once(&deployed(&packages(&["a", "b"]), &keeps).unwrap())
        };
        assert_eq!((with(2), with(200)), (64, 200));
    }

    #[test]
    fn what_cannot_be_served_says_why() {
        let error = |ids: &[&str], keeps: Keeps| deployed(&packages(ids), &keeps).err().unwrap();
        let none = Keeps::default;
        assert!(error(&[], none()).contains("declares no WASM package"));
        assert!(error(&["a", "http"], none()).contains("named http"));
        let of_c = Keeps {
            clean: vec!["c".into()],
            ..none()
        };
        assert!(error(&["a"], of_c).contains("no WASM package c"));
        let crossed = Keeps {
            warm: vec![(None, 3)],
            most: vec![(None, 2)],
            ..none()
        };
        assert!(error(&["a"], crossed).contains("a: --warm 3 is more"));
    }

    #[test]
    fn an_address_has_nothing_a_shell_reads() {
        assert_eq!(encoded("gooey.dev/packs/str"), "gooey.dev/packs/str");
        assert_eq!(encoded("a b'$(x)\u{e9}"), "a%20b%27%24%28x%29%C3%A9");
    }
}
