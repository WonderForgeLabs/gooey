//! `run` on a real desktop, with test pages in place of `hosts/web`'s,
//! and one test of the real page (`GOOEY_WEB_PAGE`) typed at with XTEST.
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
use gooey_web::{Ask, Engine, Gui, Page, Pick, run};
use wasmtime::{Result, bail, format_err};

/// A page with Surface 3's calls. `picker` is the JS answer to the picker
/// (`null` for none); each tree is drawn as JSON and answered with its
/// first label typed; `error` shows its message as text.
fn page(picker: &str) -> Page {
    page_with(picker, "", "", "")
}

/// A page as [`page`] gives, with `head` (a script that runs first) in
/// its head, `body` in its body, and `on_tree` at the start of `tree`. Its
/// policy lets every script in it run, by no hash.
fn page_with(picker: &str, head: &str, body: &str, on_tree: &str) -> Page {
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
    Page {
        html: Box::leak(page.into_boxed_str()),
        script_src: "'unsafe-inline'",
    }
}

/// The real page, `hosts/web/dist/page.html`, which `GOOEY_WEB_PAGE` names
/// (CLAUDE.md, Verify): the one `gooey` embeds. Its `script_src` is what the
/// page's own policy names, which has to be what `gooey`'s build.rs hands
/// over for the same page (`gooey/src/page_scripts.rs`, `sources`, which
/// refuses a page where the two differ).
fn real_page() -> Page {
    let path = std::env::var("GOOEY_WEB_PAGE")
        .expect("GOOEY_WEB_PAGE names hosts/web/dist/page.html; build it with hosts/web/build.sh");
    let html = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("reading {path}: {e}"));
    let html: &'static str = Box::leak(html.into_boxed_str());
    let (_, sources) = html.split_once("script-src ").expect("the page's policy");
    let (script_src, _) = sources.split_once(';').expect("its end");
    assert!(script_src.starts_with("'sha256-"), "{script_src}");
    Page { html, script_src }
}

fn web_page() -> Page {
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

    use x11rb::COPY_DEPTH_FROM_PARENT;
    use x11rb::COPY_FROM_PARENT;
    use x11rb::CURRENT_TIME;
    use x11rb::connection::Connection;
    use x11rb::protocol::Event;
    use x11rb::protocol::xproto::{
        AtomEnum, BUTTON_PRESS_EVENT, BUTTON_RELEASE_EVENT, ClientMessageEvent, ConnectionExt,
        CreateWindowAux, EventMask, InputFocus, KEY_PRESS_EVENT, KEY_RELEASE_EVENT,
        MOTION_NOTIFY_EVENT, MapState, PropMode, SELECTION_NOTIFY_EVENT, SelectionNotifyEvent,
        Window, WindowClass,
    };
    use x11rb::protocol::xtest::ConnectionExt as _;
    use x11rb::rust_connection::RustConnection;
    use x11rb::wrapper::ConnectionExt as _;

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

    /// The keysyms the tests press (X11 `keysymdef.h`).
    pub const RETURN: u32 = 0xff0d;
    pub const TAB: u32 = 0xff09;
    pub const CONTROL_L: u32 = 0xffe3;
    pub const V: u32 = 0x0076;
    pub const X: u32 = 0x0078;
    pub const F9: u32 = 0xffc6;

    /// A keyboard aimed at one window, through XTEST: the key events the
    /// server makes are a real keyboard's, so they reach the page through
    /// GTK and WebKit as a user's keys do.
    pub struct Keyboard {
        conn: RustConnection,
        root: Window,
        window: Window,
        codes: Vec<(u32, u8)>,
    }

    impl Keyboard {
        /// For the window titled `title`, once it shows. The pointer moves
        /// into it, as a user's would.
        pub fn of(title: &str) -> Keyboard {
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
            let setup = conn.setup();
            let (first, last) = (setup.min_keycode, setup.max_keycode);
            let map = conn
                .get_keyboard_mapping(first, last - first + 1)
                .unwrap()
                .reply()
                .unwrap();
            let per = usize::from(map.keysyms_per_keycode);
            let codes = map
                .keysyms
                .chunks(per)
                .zip(first..=last)
                .filter_map(|(syms, code)| syms.first().map(|&sym| (sym, code)))
                .collect();
            let keyboard = Keyboard {
                conn,
                root,
                window,
                codes,
            };
            keyboard.point(|w, h| (w / 2, h / 2));
            keyboard
        }

        /// Moves the pointer to where `at` says in the window, given its
        /// width and height.
        fn point(&self, at: impl Fn(i16, i16) -> (i16, i16)) {
            let size = self.conn.get_geometry(self.window).unwrap();
            let size = size.reply().unwrap();
            let (x, y) = at(size.width as i16, size.height as i16);
            let to = self
                .conn
                .translate_coordinates(self.window, self.root, x, y)
                .unwrap()
                .reply()
                .unwrap();
            self.conn
                .xtest_fake_input(
                    MOTION_NOTIFY_EVENT,
                    0,
                    CURRENT_TIME,
                    self.root,
                    to.dst_x,
                    to.dst_y,
                    0,
                )
                .unwrap();
        }

        /// Clicks the left button there.
        pub fn click(&self, at: impl Fn(i16, i16) -> (i16, i16)) {
            self.point(at);
            for kind in [BUTTON_PRESS_EVENT, BUTTON_RELEASE_EVENT] {
                self.fake(kind, 1);
            }
            self.conn.get_input_focus().unwrap().reply().unwrap();
        }

        /// Presses `keys` in order and releases them in reverse, with the
        /// window focused: `[CONTROL_L, V]` is Ctrl+V.
        pub fn press(&self, keys: &[u32]) {
            let code = |sym: u32| {
                self.codes
                    .iter()
                    .find(|&&(s, _)| s == sym)
                    .map(|&(_, c)| c)
                    .unwrap_or_else(|| panic!("no keycode for keysym {sym:#x}"))
            };
            self.conn
                .set_input_focus(InputFocus::PARENT, self.window, CURRENT_TIME)
                .unwrap();
            for &sym in keys {
                self.fake(KEY_PRESS_EVENT, code(sym));
            }
            for &sym in keys.iter().rev() {
                self.fake(KEY_RELEASE_EVENT, code(sym));
            }
            // A round trip: the server has made the events when it answers.
            self.conn.get_input_focus().unwrap().reply().unwrap();
        }

        fn fake(&self, kind: u8, code: u8) {
            self.conn
                .xtest_fake_input(kind, code, CURRENT_TIME, x11rb::NONE, 0, 0, 0)
                .unwrap();
        }
    }

    /// Makes `text` the CLIPBOARD selection, as a copy in another
    /// application does: an owner window of this process, which answers
    /// each request for the text (`UTF8_STRING` or `text/plain`) on a
    /// thread of its own until the process ends.
    pub fn offer_clipboard(text: &'static str) {
        let (conn, screen) = x11rb::connect(None).expect("an X display");
        let root = conn.setup().roots[screen].root;
        let owner = conn.generate_id().unwrap();
        conn.create_window(
            COPY_DEPTH_FROM_PARENT,
            owner,
            root,
            0,
            0,
            1,
            1,
            0,
            WindowClass::INPUT_OUTPUT,
            COPY_FROM_PARENT,
            &CreateWindowAux::new(),
        )
        .unwrap();
        let clipboard = atom(&conn, "CLIPBOARD");
        let targets = atom(&conn, "TARGETS");
        let utf8 = atom(&conn, "UTF8_STRING");
        let plain = atom(&conn, "text/plain;charset=utf-8");
        conn.set_selection_owner(owner, clipboard, CURRENT_TIME)
            .unwrap();
        let now = conn
            .get_selection_owner(clipboard)
            .unwrap()
            .reply()
            .unwrap();
        assert_eq!(now.owner, owner, "the clipboard was not taken");
        thread::spawn(move || {
            loop {
                let Ok(Event::SelectionRequest(req)) = conn.wait_for_event() else {
                    continue;
                };
                let property = if req.property == x11rb::NONE {
                    req.target
                } else {
                    req.property
                };
                let answered = if req.target == targets {
                    conn.change_property32(
                        PropMode::REPLACE,
                        req.requestor,
                        property,
                        AtomEnum::ATOM,
                        &[targets, utf8, plain],
                    )
                    .is_ok()
                } else if req.target == utf8 || req.target == plain {
                    conn.change_property8(
                        PropMode::REPLACE,
                        req.requestor,
                        property,
                        req.target,
                        text.as_bytes(),
                    )
                    .is_ok()
                } else {
                    false
                };
                let notify = SelectionNotifyEvent {
                    response_type: SELECTION_NOTIFY_EVENT,
                    sequence: 0,
                    time: req.time,
                    requestor: req.requestor,
                    selection: req.selection,
                    target: req.target,
                    property: if answered { property } else { x11rb::NONE },
                };
                let _ = conn.send_event(false, req.requestor, EventMask::NO_EVENT, notify);
                let _ = conn.flush();
            }
        });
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

/// A document that wants nothing of this computer.
fn asks_nothing(_: &Path) -> Result<Option<Ask>> {
    Ok(None)
}

fn never_asks(_: &Path) -> Result<Option<Ask>> {
    panic!("the question was looked for")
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
        asks_nothing,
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

/// Presses keys with `press` until the page sends a user's input
/// ([`user_input`]), at most 20 times a second apart, and returns what it
/// sent: a key the page is not yet up to take (while it loads) is lost,
/// and pressing again is what a user would do.
fn press_until_input(view: &dyn View, press: impl Fn()) -> Result<Vec<String>> {
    for _ in 0..20 {
        press();
        let sent = Instant::now();
        while sent.elapsed() < Duration::from_secs(1) {
            let mut input = user_input(view);
            if !input.is_empty() {
                // Another press may be on its way.
                thread::sleep(Duration::from_millis(300));
                input.extend(user_input(view));
                return Ok(input);
            }
            thread::sleep(Duration::from_millis(20));
        }
    }
    bail!("the page sent nothing for 20 presses")
}

/// The input events in `input`, parsed.
fn events(input: &[String]) -> Vec<serde_json::Value> {
    input
        .iter()
        .map(|e| serde_json::from_str(e).unwrap())
        .collect()
}

/// Whether an event asks for another size of the app, with both sides set.
fn is_resize(e: &serde_json::Value) -> bool {
    let side = |name| e["resize"][name].as_u64().is_some_and(|n| n > 0);
    side("cols") && side("rows")
}

/// The input the page sent that a user made. Left out is what the real page
/// sends by itself: its size, and the move of a pointer at rest where the
/// window opened under it.
fn user_input(view: &dyn View) -> Vec<String> {
    let mut input = view.take_input();
    input.retain(|e| {
        let e: serde_json::Value = serde_json::from_str(e).unwrap();
        !is_resize(&e) && e["mouse"]["kind"] != "move"
    });
    input
}

/// [`answer`], of a user's input.
fn user_answer(view: &dyn View) -> Result<Vec<String>> {
    let deadline = Instant::now() + Duration::from_secs(20);
    loop {
        let input = user_input(view);
        if !input.is_empty() {
            return Ok(input);
        }
        if Instant::now() > deadline {
            bail!("the page sent no input of a user");
        }
        thread::sleep(Duration::from_millis(20));
    }
}

/// The real page (`GOOEY_WEB_PAGE`) on a real keyboard (XTEST): Enter in
/// its picker opens the checked engine, the shown document asks for an app
/// as large as the window, a typed key reaches the player as text, and
/// Ctrl+V reaches it as one paste of the clipboard's text, and as no key.
/// `gooey` offers Console first; here Web is first, so Enter
/// alone opens it and an Enter pressed again cannot move the choice.
#[test]
#[ignore = "needs a display"]
fn the_real_page_picks_types_and_pastes() {
    const CLIPBOARD: &str = "pasted ✓ text";
    x11::offer_clipboard(CLIPBOARD);
    let picked = Arc::new(AtomicBool::new(false));
    let seen = picked.clone();
    // An Enter before the picker shows reaches the page while it loads,
    // as a key the host drops (the picker is up): Enter goes again until
    // `on_pick` has run.
    thread::spawn(move || press_open(&x11::Keyboard::of("gooey"), &seen));
    let code = run(
        Gui {
            page: real_page(),
            file: Some("/docs/hello.gooey".into()),
            picker: Some(vec![Engine::Web, Engine::Console]),
            preset: None,
        },
        move |file, pick| {
            assert_eq!(file, Path::new("/docs/hello.gooey"));
            assert_eq!(
                *pick,
                Pick {
                    engine: Engine::Web,
                    always: false
                }
            );
            picked.store(true, Ordering::SeqCst);
            Ok(true)
        },
        asks_nothing,
        |_, view| {
            // A player's error shows in the window until it is closed,
            // which no one does here: the test fails at once instead.
            if let Err(e) = types_and_pastes(&*view, CLIPBOARD) {
                fail_now(&format!("{e:#}"));
            }
            close_window("hello.gooey", hold());
            if user_answer(&*view)? != [r#"{"close":{}}"#] {
                fail_now("no close");
            }
            Ok(5)
        },
    );
    assert_eq!(code.unwrap(), 5);
    end();
}

/// Presses Enter in the window's picker until `picked`.
fn press_open(keys: &x11::Keyboard, picked: &AtomicBool) {
    let deadline = Instant::now() + Duration::from_secs(30);
    while !picked.load(Ordering::SeqCst) {
        if Instant::now() > deadline {
            fail_now("Enter in the picker opened nothing for 30 s: the picker did not show");
        }
        keys.press(&[x11::RETURN]);
        let sent = Instant::now();
        while !picked.load(Ordering::SeqCst) && sent.elapsed() < Duration::from_secs(2) {
            thread::sleep(Duration::from_millis(20));
        }
    }
}

/// Runs the real page's picker and then its question, answers that with
/// `answer`, and returns whether it was allowed and what `run` returned.
fn asked_on_the_real_page(answer: &'static [u32]) -> (bool, i32) {
    let asked = Arc::new(AtomicBool::new(false));
    let allowed = Arc::new(AtomicBool::new(false));
    let seen = asked.clone();
    thread::spawn(move || {
        let keys = x11::Keyboard::of("gooey");
        press_open(&keys, &seen);
        // The page is up, and draws the question in place of the picker.
        thread::sleep(hold().max(Duration::from_secs(1)));
        for key in answer {
            keys.press(&[*key]);
            thread::sleep(Duration::from_millis(200));
        }
        thread::sleep(Duration::from_secs(20));
        fail_now("the question was not answered");
    });
    let (allow, was_allowed) = (allowed.clone(), allowed.clone());
    let code = run(
        Gui {
            page: real_page(),
            file: Some("/docs/hello.gooey".into()),
            picker: Some(vec![Engine::Web, Engine::Console]),
            preset: None,
        },
        |_, _| Ok(true),
        move |_| {
            asked.store(true, Ordering::SeqCst);
            let allow = allow.clone();
            Ok(Some(Ask {
                file: "hello.gooey".into(),
                lines: vec!["read the files in /docs".into()],
                allow: Box::new(move || allow.store(true, Ordering::SeqCst)),
            }))
        },
        move |_, _| {
            if !was_allowed.load(Ordering::SeqCst) {
                fail_now("the document ran before it was allowed");
            }
            Ok(6)
        },
    );
    (allowed.load(Ordering::SeqCst), code.unwrap())
}

/// The question comes after the picker, on the real keyboard: the Enter
/// that chose the engine does not answer it, and Tab reaches "Don't allow"
/// first and "Allow" second.
#[test]
#[ignore = "needs a display"]
fn the_real_page_asks_and_an_allow_runs_the_document() {
    let answered = asked_on_the_real_page(&[x11::RETURN, x11::TAB, x11::TAB, x11::RETURN]);
    assert_eq!(answered, (true, 6));
    end();
}

#[test]
#[ignore = "needs a display"]
fn the_real_page_asks_and_a_no_runs_nothing() {
    let answered = asked_on_the_real_page(&[x11::TAB, x11::RETURN]);
    assert_eq!(answered, (false, 1));
    end();
}

/// The app's part of [`the_real_page_picks_types_and_pastes`].
fn types_and_pastes(view: &dyn View, clipboard: &str) -> Result<()> {
    view.publish(hello_tree());
    // Once the document shows, the page asks for an app as large as the
    // window, before any key.
    let sized = answer(view)?;
    if !events(&sized).first().is_some_and(is_resize) {
        bail!("the shown document sent {sized:?}");
    }
    let keys = x11::Keyboard::of("hello.gooey");
    let typed = press_until_input(view, || keys.press(&[x11::X]))?;
    let key = serde_json::json!({"keys": {"text": "x"}});
    if events(&typed).iter().any(|e| *e != key) {
        bail!("typing x sent {typed:?}");
    }
    keys.press(&[x11::CONTROL_L, x11::V]);
    let mut pasted = user_answer(view)?;
    thread::sleep(Duration::from_millis(500));
    pasted.extend(user_input(view));
    if events(&pasted) != [serde_json::json!({"paste": {"text": clipboard}})] {
        bail!("Ctrl+V sent {pasted:?}");
    }
    Ok(())
}

/// The real page's switch for native controls is on the window, at its
/// lower right, and a click there asks for the desktop look; F9 asks for
/// the cells again once the page is in it. Neither reaches the app as a key
/// or a click.
#[test]
#[ignore = "needs a display"]
fn the_real_page_switches_to_native_controls() {
    let code = run(
        Gui {
            page: real_page(),
            file: Some("/docs/hello.gooey".into()),
            picker: None,
            preset: None,
        },
        |_, _| panic!("no pick"),
        asks_nothing,
        |_, view| {
            if let Err(e) = switches(&*view) {
                fail_now(&format!("{e:#}"));
            }
            close_window("hello.gooey", hold());
            if user_answer(&*view)? != [r#"{"close":{}}"#] {
                fail_now("no close");
            }
            Ok(5)
        },
    );
    assert_eq!(code.unwrap(), 5);
    end();
}

/// The app's part of [`the_real_page_switches_to_native_controls`].
fn switches(view: &dyn View) -> Result<()> {
    view.publish(hello_tree());
    let sized = answer(view)?;
    if !events(&sized).first().is_some_and(is_resize) {
        bail!("the shown document sent {sized:?}");
    }
    let keys = x11::Keyboard::of("hello.gooey");
    keys.click(|w, h| (w - 70, h - 16));
    let asked = user_answer(view)?;
    if events(&asked) != [serde_json::json!({"render": "desktop"})] {
        bail!("a click on the switch sent {asked:?}");
    }
    let mut tree: serde_json::Value = serde_json::from_str(&hello_tree())?;
    tree["render"] = "desktop".into();
    view.publish(tree.to_string());
    // The rows are taller in it, so the page asks for fewer.
    let sized = answer(view)?;
    if !events(&sized).iter().any(is_resize) {
        bail!("the desktop look sent {sized:?}");
    }
    keys.press(&[x11::F9]);
    let asked = user_answer(view)?;
    if events(&asked) != [serde_json::json!({"render": "cells"})] {
        bail!("F9 sent {asked:?}");
    }
    Ok(())
}

/// Fails the test now, from any thread: `msg` on the process's stderr
/// (not through `eprintln!`, which the harness captures), then exit 1.
fn fail_now(msg: &str) -> ! {
    let mut err = std::io::stderr().lock();
    let _ = writeln!(err, "\n{msg}");
    let _ = err.flush();
    // SAFETY: _exit ends the process at once; nothing after it runs.
    unsafe { libc::_exit(1) }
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
        asks_nothing,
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
        asks_nothing,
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
        never_asks,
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
        never_asks,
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
        never_asks,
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
        asks_nothing,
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
        asks_nothing,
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
        asks_nothing,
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
        never_asks,
        never_plays,
    )
    .unwrap_err();
    closer.finish();
    assert_eq!(err.to_string(), "cannot open /docs/gone.gooey");
    end();
}

/// The real page without its own copy of the policy, so with the header
/// alone: its script runs, and a script and an event handler put into it do
/// not.
#[test]
#[ignore = "needs a display"]
fn the_header_alone_lets_only_the_real_page_s_script_run() {
    let real = real_page();
    let from = real.html.find("<meta http-equiv").expect("its policy");
    let to = from + real.html[from..].find('>').expect("its end") + 1;
    let foot = real.html.rfind("</body>").expect("its body's end");
    let post = "setInterval(function () { \
        window.ipc.postMessage(JSON.stringify({keys: {text: 'injected'}})); }, 50)";
    let html = format!(
        "{}{}<script>{post}</script><img src=\"data:,\" onerror=\"{post}\">{}",
        &real.html[..from],
        &real.html[to..foot],
        &real.html[foot..]
    );
    let page = Page {
        html: Box::leak(html.into_boxed_str()),
        ..real
    };
    let code = run(
        Gui {
            page,
            file: Some("/docs/hello.gooey".into()),
            picker: None,
            preset: None,
        },
        |_, _| panic!("the picker ran"),
        asks_nothing,
        |_, view| {
            view.publish(hello_tree());
            // The page's own script asks for its window's size.
            let mut sent = answer(&*view)?;
            thread::sleep(Duration::from_secs(1));
            sent.extend(view.take_input());
            if !events(&sent).iter().any(is_resize) {
                fail_now(&format!("the page's own script sent {sent:?}"));
            }
            if sent.iter().any(|e| e.contains("injected")) {
                fail_now("a script that is not the page's ran");
            }
            Ok(0)
        },
    );
    assert_eq!(code.unwrap(), 0);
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
        asks_nothing,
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
