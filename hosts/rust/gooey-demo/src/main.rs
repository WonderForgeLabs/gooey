//! The WASM demo (`hosts/demo`) as one file: the player, the packs and the
//! pages are embedded, so it runs with nothing beside it.

mod prove;

use std::io::{ErrorKind, IsTerminal, Write};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use gooey_host::escape;
use gooey_host::terminal::{self, RawTerminal};
use gooey_host::{
    Capability, Command, Grant, MemoryOutputPipe, PackPolicy, PlayerOptions, exit_code, run_player,
};
use sha2::{Digest, Sha256};

static PLAYER: &[u8] = include_bytes!(env!("GOOEY_PLAYER_WASM"));
macro_rules! packs {
    ($($name:literal),*) => {
        [$(($name, include_bytes!(concat!(env!("GOOEY_PACKS_DIR"), "/", $name, ".wasm")))),*]
    };
}
/// The packs, by the name a page's `@NAME@` and the pack's file have.
static PACKS: [(&str, &[u8]); 7] = packs!("str", "sets", "env", "fs", "net", "exec", "fixture");
const PAGE: &str = include_str!("../../../demo/page.gooey");
const SANDBOX: &str = include_str!("../../../demo/sandbox.gooey");
const REACH: &str = include_str!("../../../demo/reach.gooey");
/// What `reach` may fetch when it is given no address: one sentence.
const ADDRESS: &str = "https://api.github.com/zen";

const USAGE: &str =
    "usage: gooey-demo            open the page: every result comes from a WASM module
       gooey-demo sandbox    the page whose modules loop, panic and eat memory
       gooey-demo reach [URL]
                             the page whose modules read a folder, fetch URL
                             and run a command, each as far as this allows
       gooey-demo prove      check that the results come from the modules
       gooey-demo files DIR  write the pages and the modules to DIR";

fn main() -> ExitCode {
    let argv: Vec<String> = std::env::args().skip(1).collect();
    let argv: Vec<&str> = argv.iter().map(String::as_str).collect();
    let done = match argv[..] {
        [] => open("page.gooey", |_| Ok(vec![])),
        ["sandbox"] => open("sandbox.gooey", |_| Ok(vec![])),
        ["reach"] => reach(ADDRESS),
        ["reach", url] => reach(url),
        ["slow"] => {
            // The page's slow command is this program.
            std::thread::sleep(Duration::from_secs(4));
            println!("done, 4 seconds later");
            Ok(0)
        }
        ["prove"] => prove::run(),
        ["files", dir] => write_files(Path::new(dir)).map(|()| 0),
        _ => {
            eprintln!("{USAGE}");
            return ExitCode::from(2);
        }
    };
    match done {
        Ok(code) => ExitCode::from(code),
        Err(e) => {
            eprintln!("gooey-demo: {e}");
            // Started from Explorer, the window closes when this ends.
            if cfg!(windows) && argv.is_empty() && std::io::stdin().is_terminal() {
                eprintln!("press enter to close");
                let _ = std::io::stdin().read_line(&mut String::new());
            }
            ExitCode::FAILURE
        }
    }
}

/// `sha256:` and the digest, as a page's `<Package>` declares it.
fn digest(bytes: &[u8]) -> String {
    let mut out = String::from("sha256:");
    for b in Sha256::digest(bytes) {
        out.push_str(&format!("{b:02x}"));
    }
    out
}

/// An embedded pack.
fn pack(name: &str) -> &'static [u8] {
    PACKS.iter().find(|(n, _)| *n == name).expect("a pack").1
}

/// A demo page with the digests of the embedded packs filled in.
fn page(source: &str) -> String {
    PACKS.iter().fold(source.into(), |page, (name, bytes)| {
        page.replace(&format!("@{}@", name.to_uppercase()), &digest(bytes))
    })
}

/// Writes the pages and the packs they name to `dir`.
fn write_files(dir: &Path) -> Result<(), String> {
    let put = |name: &str, bytes: &[u8]| {
        let path = dir.join(name);
        std::fs::write(&path, bytes).map_err(|e| format!("{}: {e}", escape::path(&path)))
    };
    std::fs::create_dir_all(dir).map_err(|e| format!("{}: {e}", escape::path(dir)))?;
    put("page.gooey", page(PAGE).as_bytes())?;
    put("sandbox.gooey", page(SANDBOX).as_bytes())?;
    put("reach.gooey", reach_page(ADDRESS).as_bytes())?;
    for (name, bytes) in PACKS {
        put(&format!("{name}.wasm"), bytes)?;
    }
    Ok(())
}

fn reach_page(url: &str) -> String {
    let url = url.replace('&', "&amp;").replace('<', "&lt;");
    page(REACH).replace("@URL@", &url.replace('"', "&quot;"))
}

/// Opens the page that asks for things outside it, allowing it two
/// variables, the folder it is in, `url`'s site and two commands.
fn reach(url: &str) -> Result<u8, String> {
    let (scheme, rest) = url.split_once("://").ok_or("want a URL, as in https://…")?;
    let host = rest.split(['/', '?', '#']).next().unwrap_or_default();
    let allow = |what: String| Grant::parse(&format!("gooey.dev/packs/{what}"));
    let program = std::env::current_exe().map_err(|e| e.to_string())?;
    let page = reach_page(url);
    open("reach.gooey", |folder| {
        std::fs::write(folder.join("reach.gooey"), &page).map_err(|e| e.to_string())?;
        let mut grants = vec![
            allow("env=env:USER,USERNAME".into())?,
            allow(format!("fs=fs:{}", folder.display()))?,
            allow(format!("net=net:{scheme}://{host}"))?,
            allow("exec=exec:who=whoami".into())?,
        ];
        // Not parsed: its path can hold a space.
        grants.push(Grant {
            package: "gooey.dev/packs/exec".into(),
            capability: Capability::Exec,
            scope: vec!["slow".into()],
            command: Some(Command {
                program: program.display().to_string(),
                args: vec!["slow".into()],
                more: false,
            }),
        });
        Ok(grants)
    })
}

/// A new folder of our own under the system's temporary one, removed when
/// dropped. The host reads a page's packs from the folder the page is in.
struct Folder(PathBuf);

impl Folder {
    fn new(name: &str) -> Result<Folder, String> {
        // The clock is in the name because a killed run leaves its folder
        // behind and its process number comes round again; a name that is
        // taken all the same is passed over.
        for _ in 0..100 {
            let now = SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .map_or(0, |d| d.as_nanos());
            let dir = std::env::temp_dir()
                .join(format!("gooey-demo-{}-{now}-{name}", std::process::id()));
            match std::fs::create_dir(&dir) {
                Ok(()) => {
                    let folder = Folder(dir);
                    write_files(&folder.0)?;
                    return Ok(folder);
                }
                Err(e) if e.kind() == ErrorKind::AlreadyExists => {}
                Err(e) => return Err(format!("{}: {e}", escape::path(&dir))),
            }
        }
        Err("no free name for a folder in the temporary folder".into())
    }
}

impl Drop for Folder {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

/// Runs a page in this terminal until it quits. `allow` says what it may
/// reach, given the folder it is in.
fn open(name: &str, allow: impl FnOnce(&Path) -> Result<Vec<Grant>, String>) -> Result<u8, String> {
    if !(std::io::stdin().is_terminal() && std::io::stdout().is_terminal()) {
        return Err(format!("this needs a terminal; `prove` does not\n{USAGE}"));
    }
    let folder = Folder::new("page")?;
    let grants = allow(&folder.0)?;
    let (cols, rows) = terminal::size().map_err(|e| format!("{e:#}"))?;
    let mut env = vec![
        ("COLUMNS".into(), cols.to_string()),
        ("LINES".into(), rows.to_string()),
        (
            "TERM".into(),
            std::env::var("TERM").unwrap_or_else(|_| "xterm-256color".into()),
        ),
    ];
    env.extend(terminal::color_env(|k| std::env::var(k).ok()));
    let err = MemoryOutputPipe::new(1 << 20);
    let options = PlayerOptions {
        net: gooey_host::NetPolicy::default(),
        args: vec!["gooey".into(), format!("/{name}")],
        env,
        dir: folder.0.clone(),
        processes: None,
        console_size: Some(Box::new(|| terminal::size().ok())),
        packs: PackPolicy {
            grants,
            ..PackPolicy::default()
        },
        view: None,
        stdin: None,
        stdout: None,
        stderr: Some(Box::new(err.clone())),
    };
    println!("compiling the WASM modules, a few seconds...");
    #[cfg(unix)]
    terminal::restore_on_signal().map_err(|e| format!("{e:#}"))?;
    let raw = RawTerminal::enter().map_err(|e| format!("{e:#}"))?;
    let ended = run_player(PLAYER, options);
    drop(raw);
    // The player's text, not the demo's: escaped, as gooey does.
    let _ = std::io::stderr().write_all(escape::lines(err.contents()).as_bytes());
    match ended.map_err(|e| format!("{e:#}"))? {
        0 => Ok(0),
        code => Err(format!("the page ended with exit code {}", exit_code(code))),
    }
}
