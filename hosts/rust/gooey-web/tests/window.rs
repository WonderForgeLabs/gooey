//! `run` on a real desktop, with a test page in place of `hosts/web`'s.
//! GTK keeps to the one thread that starts it, and every test starts it,
//! so run each test in a process of its own, under a display:
//!
//! ```sh
//! xvfb-run cargo test -p gooey-web --test window -- --ignored --exact <name>
//! ```
//!
//! `a_closed_window_*` and `a_failing_*` wait for someone to close the
//! window (by hand, or a WM_DELETE_WINDOW message).

use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::thread;
use std::time::{Duration, Instant};

use gooey_host::View;
use gooey_web::{Engine, Gui, Pick, run};
use wasmtime::{Result, bail, format_err};

/// A page with Surface 3's calls: the picker answers `pick` at once, and
/// each tree is drawn as JSON and answered with its first label typed.
fn page(pick: &str) -> &'static str {
    let page = format!(
        r#"<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>gooey test page</title></head>
<body style="font: 14px ui-monospace, monospace; margin: 1em">
<h1 style="font-size: 1.2em">gooey-web test page</h1>
<pre id="out">loaded</pre>
<script>
var out = document.getElementById("out");
window.gooey = {{
  picker: function (req) {{
    out.textContent = "picker " + JSON.stringify(req);
    window.ipc.postMessage(JSON.stringify({pick}));
  }},
  tree: function (msg) {{
    out.textContent = "tree rev " + msg.rev + "\n" + JSON.stringify(msg, null, 1);
    window.ipc.postMessage(JSON.stringify({{keys: {{text: msg.root.children[0].label}}}}));
  }},
}};
</script></body></html>"#
    );
    Box::leak(page.into_boxed_str())
}

fn web_page() -> &'static str {
    page(r#"{pick: {engine: "web", always: true}}"#)
}

fn hello_tree() -> String {
    let fixture = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../web/fixtures/hello.tree.json");
    std::fs::read_to_string(&fixture).unwrap()
}

/// Waits for the page's answer to a published tree.
fn answer(view: &dyn View) -> Result<Vec<String>> {
    let deadline = Instant::now() + Duration::from_secs(20);
    loop {
        let input = view.take_input();
        if !input.is_empty() {
            return Ok(input);
        }
        if Instant::now() > deadline {
            bail!("the page sent no input");
        }
        thread::sleep(Duration::from_millis(20));
    }
}

/// How long a player holds its window open after the page answered, so
/// a screenshot can catch it (GOOEY_WEB_TEST_HOLD_MS).
fn hold() {
    let ms = std::env::var("GOOEY_WEB_TEST_HOLD_MS")
        .ok()
        .and_then(|v| v.parse().ok())
        .unwrap_or(0);
    thread::sleep(Duration::from_millis(ms));
}

fn never_plays(_: &Path, _: Arc<dyn View>) -> Result<i32> {
    panic!("the player ran")
}

#[test]
#[ignore = "needs a desktop, one test per process (see the file's comment)"]
fn a_picked_document_plays_in_the_window() {
    let file = PathBuf::from("/tmp/a folder/hellö wörld.gooey");
    let expected = file.clone();
    let picked = file.clone();
    let code = run(
        Gui {
            page: web_page(),
            file: Some(file),
            picker: Some(vec![Engine::Console, Engine::Web]),
            preset: None,
        },
        move |file, pick| {
            assert_eq!(file, picked);
            assert_eq!(
                *pick,
                Pick {
                    engine: Engine::Web,
                    always: true
                }
            );
            Ok(true)
        },
        move |file, view| {
            assert_eq!(file, expected);
            view.publish(hello_tree());
            let input = answer(&*view)?;
            if input != [r#"{"keys":{"text":"hello, WORLD"}}"#] {
                bail!("unexpected input {input:?}");
            }
            hold();
            Ok(7)
        },
    );
    assert_eq!(code.unwrap(), 7);
}

#[test]
#[ignore = "needs a desktop, one test per process (see the file's comment)"]
fn a_document_opens_without_the_picker() {
    let code = run(
        Gui {
            page: web_page(),
            file: Some("hello.gooey".into()),
            picker: None,
            preset: None,
        },
        |_, _| panic!("the picker ran"),
        |_, view| {
            view.publish(hello_tree());
            answer(&*view)?;
            Ok(3)
        },
    );
    assert_eq!(code.unwrap(), 3);
}

/// The remembered engine: `on_pick` runs with it and no picker shows (the
/// test page would answer a picker with `cancel`).
#[test]
#[ignore = "needs a desktop, one test per process (see the file's comment)"]
fn a_preset_opens_the_window_without_the_picker() {
    let preset = Pick {
        engine: Engine::Web,
        always: true,
    };
    let code = run(
        Gui {
            page: page(r#"{cancel: {}}"#),
            file: Some("hello.gooey".into()),
            picker: Some(vec![Engine::Console, Engine::Web]),
            preset: Some(preset),
        },
        move |file, pick| {
            assert_eq!(file, Path::new("hello.gooey"));
            assert_eq!(*pick, preset);
            Ok(true)
        },
        |_, view| {
            view.publish(hello_tree());
            answer(&*view)?;
            Ok(4)
        },
    );
    assert_eq!(code.unwrap(), 4);
}

#[test]
#[ignore = "needs a desktop, one test per process (see the file's comment)"]
fn a_console_pick_ends_the_loop() {
    let code = run(
        Gui {
            page: page(r#"{pick: {engine: "console", always: false}}"#),
            file: Some("hello.gooey".into()),
            picker: Some(vec![Engine::Console, Engine::Web]),
            preset: None,
        },
        |_, pick| {
            assert_eq!(pick.engine, Engine::Console);
            Ok(false)
        },
        never_plays,
    );
    assert_eq!(code.unwrap(), 0);
}

#[test]
#[ignore = "needs a desktop, one test per process (see the file's comment)"]
fn a_cancel_is_1() {
    let code = run(
        Gui {
            page: page(r#"{cancel: {}}"#),
            file: Some("hello.gooey".into()),
            picker: Some(vec![Engine::Console, Engine::Web]),
            preset: None,
        },
        |_, _| panic!("a cancel is no pick"),
        never_plays,
    );
    assert_eq!(code.unwrap(), 1);
}

#[test]
#[ignore = "needs a desktop, one test per process (see the file's comment)"]
fn no_document_in_five_seconds_is_an_error() {
    let started = Instant::now();
    let err = run(
        Gui {
            page: web_page(),
            file: None,
            picker: Some(vec![Engine::Console, Engine::Web]),
            preset: None,
        },
        |_, _| panic!("no document, no pick"),
        never_plays,
    )
    .unwrap_err()
    .to_string();
    assert!(err.contains("gooey FILE.gooey"), "{err}");
    let waited = started.elapsed();
    assert!(
        (Duration::from_secs(5)..Duration::from_secs(8)).contains(&waited),
        "{waited:?}"
    );
}

/// Closed while its player never reads input again: `run` gives up on
/// the player after two seconds.
#[test]
#[ignore = "needs a desktop, one test per process (see the file's comment); close the window"]
fn a_closed_window_ends_a_busy_player() {
    let ended = Arc::new(AtomicBool::new(false));
    let player_ended = ended.clone();
    let code = run(
        Gui {
            page: web_page(),
            file: Some("busy.gooey".into()),
            picker: None,
            preset: None,
        },
        |_, _| panic!("the picker ran"),
        move |_, view| {
            view.publish(hello_tree());
            answer(&*view)?;
            thread::sleep(Duration::from_secs(600));
            player_ended.store(true, Ordering::SeqCst);
            Err(format_err!("the player was left running"))
        },
    );
    assert_eq!(code.unwrap(), 0);
    assert!(!ended.load(Ordering::SeqCst));
}

/// The player fails before its first tree: the page shows the error
/// until the window closes, and `run` gives 1.
#[test]
#[ignore = "needs a desktop, one test per process (see the file's comment); close the window"]
fn a_failing_document_shows_its_error() {
    let code = run(
        Gui {
            page: web_page(),
            file: Some("broken.gooey".into()),
            picker: None,
            preset: None,
        },
        |_, _| panic!("the picker ran"),
        |_, _| {
            Err(format_err!(
                "broken.gooey:3:5: unknown element <Buton>; did you mean <Button>?"
            ))
        },
    );
    assert_eq!(code.unwrap(), 1);
}
