//! `gooey-demo prove`: the checks of `hosts/demo/prove.py` that need no
//! terminal and no other program, so they run on every system. Each draws
//! the page's first screen through the player and looks at the screen.

use std::sync::{Arc, Mutex};

use gooey_host::packs::PackTrace;
use gooey_host::{MemoryOutputPipe, PackPolicy, PlayerOptions, run_player};

use crate::{Folder, PACKS, PAGE, PLAYER, digest, pack, page};

/// What drawing a page once gave.
struct Shot {
    code: i32,
    screen: String,
    stderr: String,
    /// One line per call into a pack.
    calls: Vec<String>,
}

impl Shot {
    /// What the page shows after a label.
    fn row(&self, label: &str) -> &str {
        self.screen
            .lines()
            // The page's margin, then its boxes' sides.
            .map(|l| l.trim().trim_matches('│'))
            .find_map(|l| l.strip_prefix(label))
            .map_or("(no such row)", str::trim)
    }
}

/// Draws `name` in `folder` with `player`.
fn draw(player: &[u8], folder: &Folder, name: &str) -> Result<Shot, String> {
    let (out, err) = (
        MemoryOutputPipe::new(1 << 20),
        MemoryOutputPipe::new(1 << 16),
    );
    let calls = Arc::new(Mutex::new(Vec::new()));
    let sink = calls.clone();
    let options = PlayerOptions {
        args: ["gooey", "--snapshot", "72x20", &format!("/{name}")]
            .map(String::from)
            .to_vec(),
        env: Vec::new(),
        dir: folder.0.clone(),
        processes: None,
        console_size: None,
        packs: PackPolicy {
            trace: Some(PackTrace::new(move |e| {
                if e.op == "call" {
                    sink.lock().unwrap().push(e.to_string());
                }
            })),
            ..PackPolicy::default()
        },
        view: None,
        stdin: None,
        stdout: Some(Box::new(out.clone())),
        stderr: Some(Box::new(err.clone())),
    };
    let code = run_player(player, options).map_err(|e| format!("{e:#}"))?;
    let calls = calls.lock().unwrap().clone();
    Ok(Shot {
        code,
        screen: String::from_utf8_lossy(&out.contents()).into_owned(),
        stderr: String::from_utf8_lossy(&err.contents()).trim().to_owned(),
        calls,
    })
}

/// `bytes` with every `from` overwritten by `to`, and how many there were.
fn overwrite(bytes: &[u8], from: &[u8], to: &[u8]) -> (Vec<u8>, usize) {
    assert_eq!(from.len(), to.len());
    let (mut out, mut n, mut i) = (bytes.to_vec(), 0, 0);
    while i + from.len() <= out.len() {
        if &out[i..i + from.len()] == from {
            out[i..i + from.len()].copy_from_slice(to);
            n += 1;
            i += from.len();
        } else {
            i += 1;
        }
    }
    (out, n)
}

/// Prints each check, and is 1 when any failed.
pub fn run() -> Result<u8, String> {
    let mut failed = 0;
    let mut check = |what: &str, ok: bool, saw: String| {
        failed += u8::from(!ok);
        println!("{}  {what}\n      {saw}", if ok { "PASS" } else { "FAIL" });
    };
    let write = |folder: &Folder, name: &str, bytes: &[u8]| {
        std::fs::write(folder.0.join(name), bytes).map_err(|e| format!("{name}: {e}"))
    };

    println!(
        "gooey-demo on {} {}",
        std::env::consts::OS,
        std::env::consts::ARCH
    );
    for (name, bytes) in [("player", PLAYER)].into_iter().chain(PACKS) {
        println!("  {}  {:>9}  {name}.wasm", digest(bytes), bytes.len());
    }

    let folder = Folder::new("prove")?;
    let plain = draw(PLAYER, &folder, "page.gooey")?;
    println!("\n{}", plain.screen.trim_end());
    println!();
    for call in &plain.calls {
        println!("{call}");
    }
    println!();
    check(
        "the page draws the modules' results",
        plain.code == 0
            && plain.row("Upper") == "WONDERFORGE"
            && plain.row("Truncate") == "wonde…"
            && plain.row("Has Nav") == "true",
        format!("Upper is {:?}", plain.row("Upper")),
    );
    check(
        "each of the 8 results is a call into a module that ran instructions",
        plain.calls.len() == 8
            && plain
                .calls
                .iter()
                .all(|c| c.contains(" fuel=") && !c.ends_with(" fuel=0")),
        format!(
            "{} calls, each with the fuel wasmtime counted",
            plain.calls.len()
        ),
    );

    // Truncate's ellipsis is three bytes of the compiled module.
    let (patched, n) = overwrite(pack("str"), "…".as_bytes(), b"###");
    write(&folder, "str.wasm", &patched)?;
    write(
        &folder,
        "patched.gooey",
        page(PAGE)
            .replace(&digest(pack("str")), &digest(&patched))
            .as_bytes(),
    )?;
    let shot = draw(PLAYER, &folder, "patched.gooey")?;
    let differ = plain
        .screen
        .lines()
        .zip(shot.screen.lines())
        .filter(|(a, b)| a != b)
        .count();
    check(
        "three bytes overwritten inside str.wasm change the Truncate row and no other",
        shot.row("Truncate") == "wonde###" && differ == 1,
        format!(
            "{n} place patched: {:?} became {:?}, {differ} row differs",
            plain.row("Truncate"),
            shot.row("Truncate")
        ),
    );

    let shot = draw(PLAYER, &folder, "page.gooey")?;
    check(
        "the same altered module under the old digest is refused",
        shot.code == 1 && shot.stderr.contains(&digest(&patched)),
        shot.stderr,
    );

    std::fs::remove_file(folder.0.join("str.wasm")).map_err(|e| format!("str.wasm: {e}"))?;
    let shot = draw(PLAYER, &folder, "page.gooey")?;
    check(
        "without str.wasm the page does not open",
        shot.code == 1 && shot.stderr.contains("no such file"),
        shot.stderr,
    );
    write(&folder, "str.wasm", pack("str"))?;

    // The checkbox is drawn by Gooey's own code, which is only in the player.
    let (player, n) = overwrite(PLAYER, b"[x] ", b"[W] ");
    let shot = draw(&player, &folder, "page.gooey")?;
    check(
        "one byte overwritten inside the player changes how Gooey draws the checkbox",
        plain.row("[x]") == "condition for When" && shot.row("[W]") == "condition for When",
        format!("{n} place patched: [x] became [W]"),
    );

    let shot = draw(PLAYER, &folder, "sandbox.gooey")?;
    let rows = ["loops", "panics", "eats memory"].map(|r| shot.row(r).to_owned());
    check(
        "modules that loop, panic and eat memory are stopped, and the rest of the page draws",
        shot.row("good pack") == "STILL HERE" && rows.iter().all(|r| r.starts_with("ERROR:")),
        rows.join("; "),
    );

    // Here nobody allowed it anything.
    let shot = draw(PLAYER, &folder, "reach.gooey")?;
    check(
        "a page that asks for more than it was allowed does not open",
        shot.code == 1
            && shot
                .stderr
                .contains("which this package is not allowed to do"),
        shot.stderr,
    );

    println!(
        "\n{}",
        if failed == 0 {
            "every check passed".into()
        } else {
            format!("{failed} failed")
        }
    );
    Ok(u8::from(failed > 0))
}
