//! The WASM demo (`hosts/demo`) as one file: the player, the packs and the
//! two pages are embedded, so it runs with nothing beside it.

mod prove;

use std::io::{ErrorKind, IsTerminal, Write};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::{SystemTime, UNIX_EPOCH};

use gooey_host::escape;
use gooey_host::terminal::{self, RawTerminal};
use gooey_host::{MemoryOutputPipe, PackPolicy, PlayerOptions, exit_code, run_player};
use sha2::{Digest, Sha256};

static PLAYER: &[u8] = include_bytes!(env!("GOOEY_PLAYER_WASM"));
static STR: &[u8] = include_bytes!(concat!(env!("GOOEY_PACKS_DIR"), "/str.wasm"));
static SETS: &[u8] = include_bytes!(concat!(env!("GOOEY_PACKS_DIR"), "/sets.wasm"));
static FIXTURE: &[u8] = include_bytes!(concat!(env!("GOOEY_PACKS_DIR"), "/fixture.wasm"));
const PAGE: &str = include_str!("../../../demo/page.gooey");
const SANDBOX: &str = include_str!("../../../demo/sandbox.gooey");

const USAGE: &str =
    "usage: gooey-demo            open the page: every result comes from a WASM module
       gooey-demo sandbox    the page whose modules loop, panic and eat memory
       gooey-demo prove      check that the results come from the modules
       gooey-demo files DIR  write the pages and the modules to DIR";

fn main() -> ExitCode {
    let argv: Vec<String> = std::env::args().skip(1).collect();
    let argv: Vec<&str> = argv.iter().map(String::as_str).collect();
    let done = match argv[..] {
        [] => open("page.gooey"),
        ["sandbox"] => open("sandbox.gooey"),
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

/// A demo page with the digests of the embedded packs filled in.
fn page(source: &str) -> String {
    source
        .replace("@STR@", &digest(STR))
        .replace("@SETS@", &digest(SETS))
        .replace("@FIXTURE@", &digest(FIXTURE))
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
    put("str.wasm", STR)?;
    put("sets.wasm", SETS)?;
    put("fixture.wasm", FIXTURE)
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

/// Runs a page in this terminal until it quits.
fn open(name: &str) -> Result<u8, String> {
    if !(std::io::stdin().is_terminal() && std::io::stdout().is_terminal()) {
        return Err(format!("this needs a terminal; `prove` does not\n{USAGE}"));
    }
    let folder = Folder::new("page")?;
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
        args: vec!["gooey".into(), format!("/{name}")],
        env,
        dir: folder.0.clone(),
        processes: None,
        console_size: Some(Box::new(|| terminal::size().ok())),
        packs: PackPolicy::default(),
        net: gooey_host::NetPolicy::default(),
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
