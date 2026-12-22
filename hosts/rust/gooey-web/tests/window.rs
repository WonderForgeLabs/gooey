//! `run` on a real desktop, with test pages in place of `hosts/web`'s.
//! GTK keeps to the one thread that starts it, and every test starts it,
//! so each runs in a process of its own, under a display
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surface 7):
//!
//! ```sh
//! cargo test -p gooey-web --test window -- --list --ignored
//! xvfb-run dbus-run-session cargo test -p gooey-web --test window -- --ignored --exact NAME
//! ```
//!
//! A test that needs its window closed closes it as a window manager
//! would: a `WM_DELETE_WINDOW` message to the window with its title.
#![cfg(target_os = "linux")]

use std::io::{ErrorKind, Write};
use std::net::{TcpListener, TcpStream};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, mpsc};
use std::thread;
use std::time::{Duration, Instant};

use gooey_host::View;
use gooey_web::{Engine, Gui, Pick, run};
use wasmtime::{Result, bail, format_err};

/// A page with Surface 3's calls. `picker` is the JS answer to the picker
/// (`null` for none); each tree is drawn as JSON and answered with its
/// first label typed; `error` shows its message as text.
fn page(picker: &str) -> &'static str {
    page_with(picker, "", "", "")
}

/// A page as [`page`] gives, with `head` (a script that runs first) in
/// its head, `body` in its body, and `on_tree` at the start of `tree`.
fn page_with(picker: &str, head: &str, body: &str, on_tree: &str) -> &'static str {
    let page = format!(
        r#"<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>gooey test page</title>{head}</head>
<body style="font: 14px ui-monospace, monospace; margin: 1em">
<h1 style="font-size: 1.2em">gooey-web test page</h1>
<pre id="out">Loading…</pre>
{body}
<script>
var out = document.getElementById("out");
window.gooey = {{
  picker: function (req) {{
    out.textContent = "picker " + JSON.stringify(req);
    var answer = {picker};
    if (answer) window.ipc.postMessage(JSON.stringify(answer));
  }},
  tree: function (msg) {{
    out.textContent = "tree rev " + msg.rev + "\n" + JSON.stringify(msg, null, 1);
    {on_tree}
    window.ipc.postMessage(JSON.stringify({{keys: {{text: msg.root.children[0].label}}}}));
  }},
  error: function (err) {{
    out.textContent = "error: " + err.message;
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

/// Waits for input from the page.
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

/// How long a window stays up before a test closes it, so that a
/// screenshot can catch it (GOOEY_WEB_TEST_HOLD_MS, default 0).
fn hold() -> Duration {
    let ms = std::env::var("GOOEY_WEB_TEST_HOLD_MS")
        .ok()
        .and_then(|v| v.parse().ok())
        .unwrap_or(0);
    Duration::from_millis(ms)
}

/// Closes the window titled `title` once it shows and `after` has passed,
/// on a thread of its own.
fn close_window(title: &str, after: Duration) -> Closer {
    let title = title.to_owned();
    let done = Arc::new(AtomicBool::new(false));
    let seen = done.clone();
    let handle = thread::spawn(move || x11::close(&title, after, &seen));
    Closer { done, handle }
}

/// A close on its way. A window whose loop has ended stays on the screen
/// until the process exits (tao destroys it from the loop), so the test
/// says when `run` has returned.
struct Closer {
    done: Arc<AtomicBool>,
    handle: thread::JoinHandle<Instant>,
}

impl Closer {
    /// `run` has returned: the time the close that did it was sent.
    fn finish(self) -> Instant {
        self.done.store(true, Ordering::SeqCst);
        self.handle.join().unwrap()
    }
}

mod x11 {
    use std::sync::atomic::{AtomicBool, Ordering};
    use std::thread;
    use std::time::{Duration, Instant};

    use x11rb::connection::Connection;
    use x11rb::protocol::xproto::{
        AtomEnum, ClientMessageEvent, ConnectionExt, EventMask, MapState, Window,
    };
    use x11rb::rust_connection::RustConnection;

    struct Atoms {
        net_wm_name: u32,
        utf8: u32,
    }

    fn atom(conn: &RustConnection, name: &str) -> u32 {
        conn.intern_atom(false, name.as_bytes())
            .unwrap()
            .reply()
            .unwrap()
            .atom
    }

    fn title_of(conn: &RustConnection, atoms: &Atoms, w: Window) -> Option<String> {
        let utf8 = conn
            .get_property(false, w, atoms.net_wm_name, atoms.utf8, 0, 1024)
            .ok()?
            .reply()
            .ok()?;
        if !utf8.value.is_empty() {
            return String::from_utf8(utf8.value).ok();
        }
        let plain = conn
            .get_property(false, w, AtomEnum::WM_NAME, AtomEnum::ANY, 0, 1024)
            .ok()?
            .reply()
            .ok()?;
        String::from_utf8(plain.value).ok()
    }

    fn find(conn: &RustConnection, atoms: &Atoms, under: Window, title: &str) -> Option<Window> {
        let tree = conn.query_tree(under).ok()?.reply().ok()?;
        for child in tree.children {
            let shown = conn
                .get_window_attributes(child)
                .ok()
                .and_then(|c| c.reply().ok())
                .is_some_and(|a| a.map_state == MapState::VIEWABLE);
            if shown && title_of(conn, atoms, child).as_deref() == Some(title) {
                return Some(child);
            }
            if let Some(found) = find(conn, atoms, child, title) {
                return Some(found);
            }
        }
        None
    }

    /// Sends `WM_DELETE_WINDOW`, as a window manager's close button does,
    /// until the window hides or `done` is set.
    pub fn close(title: &str, after: Duration, done: &AtomicBool) -> Instant {
        let (conn, screen) = x11rb::connect(None).expect("an X display");
        let root = conn.setup().roots[screen].root;
        let atoms = Atoms {
            net_wm_name: atom(&conn, "_NET_WM_NAME"),
            utf8: atom(&conn, "UTF8_STRING"),
        };
        let deadline = Instant::now() + Duration::from_secs(30);
        let window = loop {
            if let Some(w) = find(&conn, &atoms, root, title) {
                break w;
            }
            assert!(Instant::now() < deadline, "no window titled {title:?}");
            thread::sleep(Duration::from_millis(50));
        };
        thread::sleep(after);
        let protocols = atom(&conn, "WM_PROTOCOLS");
        let delete = atom(&conn, "WM_DELETE_WINDOW");
        // The connection stays open until the close took: a close sent
        // just before the connection ended went missing in some runs. A
        // window still open after a second is sent another, as a user
        // would click again.
        for _ in 0..5 {
            let event = ClientMessageEvent::new(32, window, protocols, [delete, 0, 0, 0, 0]);
            conn.send_event(false, window, EventMask::NO_EVENT, event)
                .unwrap();
            conn.flush().unwrap();
            let sent = Instant::now();
            while sent.elapsed() < Duration::from_secs(1) {
                if done.load(Ordering::SeqCst) || !viewable(&conn, window) {
                    return sent;
                }
                thread::sleep(Duration::from_millis(20));
            }
        }
        panic!("the window titled {title:?} stayed open")
    }

    fn viewable(conn: &RustConnection, window: Window) -> bool {
        conn.get_window_attributes(window)
            .ok()
            .and_then(|c| c.reply().ok())
            .is_some_and(|a| a.map_state == MapState::VIEWABLE)
    }
}

/// Ends the process now, as `gooey` does after a window run, once the
/// test's assertions have passed: libc's exit handlers can wait on
/// threads the stopped loop left behind (spec Surface 4, "Ending the
/// process after `run`"). A failed assertion panics before this, as usual.
///
/// An exit code of 0 is then all the harness reports, so `end` first
/// writes `GOOEY-DESKTOP-PASS <test name>` on a line of its own, and
/// `.github/scripts/gooey-desktop-tests.sh` requires that line: a process
/// that exits 0 without running the test fails there. The line goes to the
/// process's stdout, not through `println!`, which the harness captures and
/// `_exit` would drop. The name is the test thread's, which libtest sets.
fn end() -> ! {
    let name = std::thread::current()
        .name()
        .expect("libtest names the test's thread")
        .to_owned();
    let mut out = std::io::stdout().lock();
    let _ = writeln!(out, "\nGOOEY-DESKTOP-PASS {name}");
    let _ = out.flush();
    drop(out);
    let _ = std::io::stderr().flush();
    // SAFETY: _exit ends the process at once; nothing after it runs.
    unsafe { libc::_exit(0) }
}

fn never_plays(_: &Path, _: Arc<dyn View>) -> Result<i32> {
    panic!("the player ran")
}

#[test]
#[ignore = "needs a display"]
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
            close_window("hellö wörld.gooey", hold());
            if answer(&*view)? != [r#"{"close":{}}"#] {
                bail!("no close");
            }
            Ok(7)
        },
    );
    assert_eq!(code.unwrap(), 7);
    end();
}

#[test]
#[ignore = "needs a display"]
fn a_document_opens_without_the_picker_and_ends_with_the_app() {
    let code = run(
        Gui {
            page: web_page(),
            file: Some("/docs/hello.gooey".into()),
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
    end();
}

/// The remembered engine: `on_pick` runs with it and no picker shows (the
/// test page would answer a picker with `cancel`).
#[test]
#[ignore = "needs a display"]
fn a_preset_opens_the_window_without_the_picker() {
    let preset = Pick {
        engine: Engine::Web,
        always: false,
    };
    let code = run(
        Gui {
            page: page(r#"{cancel: {}}"#),
            file: Some("/docs/hello.gooey".into()),
            picker: Some(vec![Engine::Console, Engine::Web]),
            preset: Some(preset),
        },
        move |file, pick| {
            assert_eq!(file, Path::new("/docs/hello.gooey"));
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
    end();
}

/// A remembered console engine shows nothing, so no web engine starts:
/// WebKitGTK runs its web and network processes as children.
#[test]
#[ignore = "needs a display"]
fn a_preset_console_starts_no_web_engine() {
    let code = run(
        Gui {
            page: web_page(),
            file: Some("/docs/hello.gooey".into()),
            picker: Some(vec![Engine::Console, Engine::Web]),
            preset: Some(Pick {
                engine: Engine::Console,
                always: false,
            }),
        },
        |_, _| Ok(false),
        never_plays,
    );
    assert_eq!(code.unwrap(), 0);
    assert_eq!(children(), Vec::<String>::new());
    end();
}

/// The names of this process's children.
fn children() -> Vec<String> {
    let me = std::process::id().to_string();
    let mut names = Vec::new();
    for entry in std::fs::read_dir("/proc").unwrap().flatten() {
        let Ok(stat) = std::fs::read_to_string(entry.path().join("stat")) else {
            continue;
        };
        // "pid (comm) state ppid …"; comm may hold spaces and parentheses.
        let Some((head, rest)) = stat.rsplit_once(") ") else {
            continue;
        };
        let ppid = rest.split(' ').nth(1);
        if ppid == Some(me.as_str()) {
            let name = head.split_once(" (").map_or(head, |(_, n)| n);
            names.push(name.to_owned());
        }
    }
    names
}

#[test]
#[ignore = "needs a display"]
fn a_console_pick_ends_the_loop() {
    let code = run(
        Gui {
            page: page(r#"{pick: {engine: "console", always: false}}"#),
            file: Some("/docs/hello.gooey".into()),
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
    end();
}

#[test]
#[ignore = "needs a display"]
fn a_cancel_is_1() {
    let code = run(
        Gui {
            page: page(r#"{cancel: {}}"#),
            file: Some("/docs/hello.gooey".into()),
            picker: Some(vec![Engine::Console, Engine::Web]),
            preset: None,
        },
        |_, _| panic!("a cancel is no pick"),
        never_plays,
    );
    assert_eq!(code.unwrap(), 1);
    end();
}

/// A closed picker is a cancel.
#[test]
#[ignore = "needs a display"]
fn a_closed_picker_is_1() {
    let closer = close_window("gooey", hold());
    let code = run(
        Gui {
            page: page("null"),
            file: Some("/docs/hello.gooey".into()),
            picker: Some(vec![Engine::Console, Engine::Web]),
            preset: None,
        },
        |_, _| panic!("no pick"),
        never_plays,
    );
    closer.finish();
    assert_eq!(code.unwrap(), 1);
    end();
}

/// Closed while its player never reads input again: `run` gives up on
/// the player after two seconds and returns 0.
#[test]
#[ignore = "needs a display"]
fn a_closed_window_ends_a_busy_player() {
    let (sent, closed) = mpsc::channel();
    let code = run(
        Gui {
            page: web_page(),
            file: Some("/docs/busy.gooey".into()),
            picker: None,
            preset: None,
        },
        |_, _| panic!("the picker ran"),
        move |_, view| {
            view.publish(hello_tree());
            answer(&*view)?;
            let closer = close_window("busy.gooey", Duration::ZERO);
            sent.send(closer).unwrap();
            thread::sleep(Duration::from_secs(600));
            Err(format_err!("the player was left running"))
        },
    );
    let returned = Instant::now();
    assert_eq!(code.unwrap(), 0);
    let close_sent = closed.recv().unwrap().finish();
    let waited = returned - close_sent;
    assert!(
        (Duration::from_millis(1900)..Duration::from_millis(3500)).contains(&waited),
        "{waited:?}"
    );
    end();
}

/// The player fails before its first tree: the page shows the error
/// until the window closes, and `run` gives 1.
#[test]
#[ignore = "needs a display"]
fn a_failing_document_shows_its_error() {
    let closer = close_window("broken.gooey", hold().max(Duration::from_millis(500)));
    let code = run(
        Gui {
            page: web_page(),
            file: Some("/docs/broken.gooey".into()),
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
    closer.finish();
    assert_eq!(code.unwrap(), 1);
    end();
}

/// `on_pick` fails (the document cannot be opened): the window shows it,
/// and closing the window returns that error.
#[test]
#[ignore = "needs a display"]
fn an_on_pick_error_is_returned_when_the_window_closes() {
    let closer = close_window("gooey", hold().max(Duration::from_millis(500)));
    let err = run(
        Gui {
            page: web_page(),
            file: Some("/docs/gone.gooey".into()),
            picker: None,
            preset: Some(Pick {
                engine: Engine::Web,
                always: false,
            }),
        },
        |_, _| Err(format_err!("cannot open /docs/gone.gooey")),
        never_plays,
    )
    .unwrap_err();
    closer.finish();
    assert_eq!(err.to_string(), "cannot open /docs/gone.gooey");
    end();
}

/// The page's `fetch` and `<img>` aimed at a loopback listener make no
/// request there (spec Surface 7), and each is refused by the policy: a
/// `securitypolicyviolation` listener, set up before anything else runs,
/// reports every blocked URL, so another block (mixed content) alone
/// cannot pass this.
#[test]
#[ignore = "needs a display"]
fn the_page_reaches_no_network() {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    listener.set_nonblocking(true).unwrap();
    let at = format!("http://{}", listener.local_addr().unwrap());
    let page = page_with(
        "null",
        r#"<script>
document.addEventListener("securitypolicyviolation", function (e) {
  window.ipc.postMessage(JSON.stringify({keys: {text: "blocked " + e.blockedURI}}));
});
</script>"#,
        &format!(r#"<img src="{at}/static.png" alt="">"#),
        &format!(
            r#"if (msg.rev === 1) {{
      fetch("{at}/fetch").catch(function () {{}});
      var img = new Image(); img.src = "{at}/image.png"; document.body.append(img);
      setTimeout(function () {{
        window.ipc.postMessage(JSON.stringify({{keys: {{text: "done"}}}}));
      }}, 1500);
      return;
    }}"#
        ),
    );
    let blocked = Arc::new(std::sync::Mutex::new(Vec::new()));
    let reports = blocked.clone();
    let code = run(
        Gui {
            page,
            file: Some("/docs/net.gooey".into()),
            picker: None,
            preset: None,
        },
        |_, _| panic!("the picker ran"),
        move |_, view| {
            view.publish(hello_tree());
            loop {
                for event in answer(&*view)? {
                    let event: serde_json::Value = serde_json::from_str(&event)?;
                    let text = event["keys"]["text"].as_str().unwrap_or_default();
                    match text.strip_prefix("blocked ") {
                        Some(uri) => reports.lock().unwrap().push(uri.to_owned()),
                        None if text == "done" => return Ok(0),
                        None => bail!("unexpected input {event}"),
                    }
                }
            }
        },
    );
    assert_eq!(code.unwrap(), 0);
    match listener.accept() {
        Err(e) if e.kind() == ErrorKind::WouldBlock => {}
        other => panic!("the page reached the listener: {other:?}"),
    }
    // The listener does see a connection that is made.
    let _client = TcpStream::connect(listener.local_addr().unwrap()).unwrap();
    listener.set_nonblocking(false).unwrap();
    listener.accept().unwrap();
    let mut blocked = blocked.lock().unwrap().clone();
    blocked.sort();
    let mut expected = ["/fetch", "/image.png", "/static.png"].map(|p| format!("{at}{p}"));
    expected.sort();
    assert_eq!(blocked, expected);
    end();
}
