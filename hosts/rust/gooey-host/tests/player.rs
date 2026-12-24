use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::mpsc;
use std::time::{Duration, Instant};

use gooey_host::player::gooey::host::process::{Host, RunError};
use gooey_host::player_config;
use gooey_host::process::ProcessHost;
use gooey_host::{Grant, Handoff, PackPolicy, PlayerOptions, run_player, run_precompiled_player};
use sha2::{Digest, Sha256};

/// The player component that `hosts/player/build.sh` builds, or `None`
/// (with a note) when `GOOEY_PLAYER_WASM` does not name one. Under CI
/// (`CI` set) an unset variable fails instead, so CI never skips a test.
fn player() -> Option<Vec<u8>> {
    let Ok(path) = std::env::var("GOOEY_PLAYER_WASM") else {
        assert!(
            std::env::var_os("CI").is_none(),
            "GOOEY_PLAYER_WASM is unset, and CI must run the player tests"
        );
        eprintln!("skipped: GOOEY_PLAYER_WASM is unset; build hosts/player/build.sh and set it");
        return None;
    };
    Some(std::fs::read(&path).unwrap_or_else(|e| panic!("reading {path}: {e}")))
}

fn samples() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("../../player/samples")
}

/// A new empty directory under the system's temp directory.
fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("gooey-host-{name}-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

fn check(dir: PathBuf, file: &str) -> PlayerOptions {
    PlayerOptions {
        net: gooey_host::NetPolicy::default(),
        args: vec!["player".into(), "--check".into(), format!("/{file}")],
        env: Vec::new(),
        dir,
        processes: None,
        console_size: None,
        packs: PackPolicy::default(),
        view: None,
        stdin: None,
        stdout: None,
        stderr: None,
    }
}

#[test]
fn check_of_the_sample_exits_zero() {
    let Some(wasm) = player() else { return };
    assert_eq!(
        run_player(&wasm, check(samples(), "hello.gooey")).unwrap(),
        0
    );
}

#[test]
fn check_of_a_broken_document_exits_one() {
    let Some(wasm) = player() else { return };
    let dir = temp_dir("broken");
    std::fs::write(dir.join("bad.gooey"), "<Gooey><Nope/></Gooey>").unwrap();
    let code = run_player(&wasm, check(dir.clone(), "bad.gooey")).unwrap();
    std::fs::remove_dir_all(&dir).unwrap();
    assert_eq!(code, 1);
}

/// The triple of the system `os` on this machine's architecture.
#[cfg(target_os = "linux")]
fn triple(os: &str) -> String {
    format!("{}-{os}", std::env::consts::ARCH)
}

/// What [`run_precompiled_player`] says of `precompiled`, which it must
/// refuse.
fn refusal(precompiled: &[u8]) -> String {
    // SAFETY: the tests below compile it here, or it is no native code.
    let result = unsafe { run_precompiled_player(precompiled, check(samples(), "hello.gooey")) };
    format!("{:#}", result.expect_err("the player ran"))
}

#[cfg(target_os = "linux")]
#[test]
fn a_precompiled_player_runs() {
    let Some(wasm) = player() else { return };
    let native = player_config::precompile(&wasm, &triple("unknown-linux-gnu")).unwrap();
    // SAFETY: compiled above.
    let code = unsafe { run_precompiled_player(&native, check(samples(), "hello.gooey")) };
    assert_eq!(code.unwrap(), 0);
}

/// `(component)` exports no `wasi:cli/run`, so one that loads fails later,
/// with another error. That makes "loading the precompiled player" in the
/// tests below the load's own refusal.
const EMPTY: &str = "(component)";

#[cfg(target_os = "linux")]
#[test]
fn a_component_compiled_for_this_system_loads() {
    let wasm = wat::parse_str(EMPTY).unwrap();
    let native = player_config::precompile(&wasm, &triple("unknown-linux-gnu")).unwrap();
    let e = refusal(&native);
    assert!(!e.contains("loading the precompiled player"), "{e}");
}

#[cfg(target_os = "linux")]
#[test]
fn a_player_compiled_for_another_system_is_refused() {
    let wasm = wat::parse_str(EMPTY).unwrap();
    let native = player_config::precompile(&wasm, &triple("pc-windows-msvc")).unwrap();
    let e = refusal(&native);
    assert!(e.contains("loading the precompiled player"), "{e}");
}

#[test]
fn a_player_compiled_with_another_configuration_is_refused() {
    let wasm = wat::parse_str(EMPTY).unwrap();
    let engine = wasmtime::Engine::new(player_config::config().consume_fuel(true)).unwrap();
    let e = refusal(&engine.precompile_component(&wasm).unwrap());
    assert!(e.contains("loading the precompiled player"), "{e}");
}

#[test]
fn a_player_that_is_not_compiled_is_refused() {
    let wasm = wat::parse_str(EMPTY).unwrap();
    for bytes in [&wasm[..], &[]] {
        let e = refusal(bytes);
        assert!(e.contains("loading the precompiled player"), "{e}");
    }
}

/// The machine that builds gooey may have a newer processor than the one
/// that runs it. With no target, wasmtime would use every feature of the
/// building machine's, and a machine without one would refuse the player.
#[cfg(all(target_arch = "x86_64", target_os = "linux"))]
#[test]
fn a_precompiled_player_does_not_depend_on_this_processor() {
    if !std::arch::is_x86_feature_detected!("sse4.2") {
        eprintln!("skipped: this processor has nothing past the baseline to leave out");
        return;
    }
    let wasm = wat::parse_str(EMPTY).unwrap();
    let portable = player_config::precompile(&wasm, &triple("unknown-linux-gnu")).unwrap();
    let native = wasmtime::Engine::new(&player_config::config())
        .and_then(|engine| engine.precompile_component(&wasm))
        .unwrap();
    assert!(portable != native, "compiled for this machine's processor");
}

/// How long a key test waits for the player's first frame, which comes
/// after wasmtime compiles the player component: under the parallel suite
/// that took more than two minutes (`parity.rs` `run_page`, measured
/// 2026-12-22). A wait that ends sooner sends the keys before the page is
/// up and judges a run that has not started.
#[cfg(unix)]
const STARTUP: std::time::Duration = std::time::Duration::from_secs(600);
/// How long a key test waits for a key's effect once the page is up.
#[cfg(unix)]
const ACTED: std::time::Duration = std::time::Duration::from_secs(60);

/// Keys the test sends to the player, as a stdin stream; the end of the
/// channel is the end of input.
#[cfg(unix)]
struct Keys(tokio::sync::mpsc::UnboundedReceiver<Vec<u8>>);

#[cfg(unix)]
impl tokio::io::AsyncRead for Keys {
    fn poll_read(
        mut self: std::pin::Pin<&mut Self>,
        cx: &mut std::task::Context<'_>,
        out: &mut tokio::io::ReadBuf<'_>,
    ) -> std::task::Poll<std::io::Result<()>> {
        self.0.poll_recv(cx).map(|key| {
            if let Some(key) = key {
                out.put_slice(&key); // each key is a few bytes
            }
            Ok(())
        })
    }
}

/// The hello sample runs as a console app with no view attached: its
/// first frame reaches the screen and ctrl+c ends it with 0, as before
/// `gooey:host/view` existed.
#[cfg(unix)] // Keys needs tokio, a unix-only dependency
#[test]
fn a_console_run_has_no_view() {
    use std::time::{Duration, Instant};
    use wasmtime_wasi::p2::pipe::MemoryOutputPipe;

    let Some(wasm) = player() else { return };
    let screen = MemoryOutputPipe::new(1 << 20);
    let (keys, rx) = tokio::sync::mpsc::unbounded_channel();
    let shown = |s: &str| String::from_utf8_lossy(&screen.contents()).contains(s);
    let opts = PlayerOptions {
        net: gooey_host::NetPolicy::default(),
        args: vec!["player".into(), "/hello.gooey".into()],
        env: vec![
            ("COLUMNS".into(), "120".into()),
            ("LINES".into(), "40".into()),
        ],
        dir: samples(),
        processes: None,
        console_size: None,
        view: None,
        packs: PackPolicy::default(),
        stdin: Some(wasmtime_wasi::cli::AsyncStdinStream::new(Keys(rx))),
        stdout: Some(Box::new(screen.clone())),
        stderr: None,
    };
    let code = std::thread::scope(|s| {
        // The thread owns `keys`, so its end is the end of input too.
        s.spawn(move || {
            let end = Instant::now() + FIRST_TREE;
            while !shown("hello, WORLD") && Instant::now() < end {
                std::thread::sleep(Duration::from_millis(20));
            }
            let _ = keys.send(b"\x03".to_vec()); // ctrl+c quits
        });
        run_player(&wasm, opts).unwrap()
    });
    assert_eq!(code, 0);
    assert!(
        shown("hello, WORLD"),
        "the first frame never reached the screen:\n{}",
        String::from_utf8_lossy(&screen.contents())
    );
}

/// A document's fs:Read result reaches the screen. In the component the
/// read waits in Go's network poller, so this fails if anything keeps
/// the poller from running. A goroutine that is always runnable does
/// that: the scheduler never idles into the poller.
#[cfg(unix)] // Keys needs tokio, a unix-only dependency
#[test]
fn a_click_that_reads_a_file_shows_the_file() {
    use std::time::{Duration, Instant};
    use wasmtime_wasi::p2::pipe::MemoryOutputPipe;

    let Some(wasm) = player() else { return };
    let dir = temp_dir("fsread");
    std::fs::write(
        dir.join("read.gooey"),
        r#"<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:x="wonderforge.io/gooey/x"
       xmlns:fs="gooey.dev/handlers/fs">
  <x:Property Name="Notes" Type="string" Default="unread"/>
  <VStack>
    <Button Content="read" Click="{{fs:Read `notes.txt` | into .Notes}}"/>
    <Text>{{.Notes}}</Text>
  </VStack>
</Gooey>"#,
    )
    .unwrap();
    std::fs::write(dir.join("notes.txt"), "notes-were-read").unwrap();

    let screen = MemoryOutputPipe::new(1 << 20);
    let (keys, rx) = tokio::sync::mpsc::unbounded_channel();
    let shown = |s: &str| String::from_utf8_lossy(&screen.contents()).contains(s);
    let exited = std::sync::atomic::AtomicBool::new(false);
    let wait_for = |s: &str, d: Duration| {
        let end = Instant::now() + d;
        while !shown(s) && !exited.load(Ordering::SeqCst) && Instant::now() < end {
            std::thread::sleep(Duration::from_millis(20));
        }
    };
    let opts = PlayerOptions {
        net: gooey_host::NetPolicy::default(),
        args: vec!["player".into(), "/read.gooey".into()],
        env: vec![
            ("COLUMNS".into(), "40".into()),
            ("LINES".into(), "5".into()),
        ],
        dir: dir.clone(),
        processes: None,
        console_size: None,
        packs: PackPolicy::default(),
        view: None,
        stdin: Some(wasmtime_wasi::cli::AsyncStdinStream::new(Keys(rx))),
        stdout: Some(Box::new(screen.clone())),
        stderr: None,
    };
    let code = std::thread::scope(|s| {
        // The thread owns `keys`, so its end is the end of input too.
        s.spawn(move || {
            wait_for("unread", STARTUP); // the first frame: the button has focus
            keys.send(b" ".to_vec()).unwrap();
            wait_for("notes-were-read", ACTED);
            keys.send(b"\x03".to_vec()).unwrap(); // ctrl+c quits
        });
        let code = run_player(&wasm, opts).unwrap();
        exited.store(true, Ordering::SeqCst);
        code
    });
    std::fs::remove_dir_all(&dir).unwrap();
    assert_eq!(code, 0);
    assert!(
        shown("notes-were-read"),
        "the read never reached the screen:\n{}",
        String::from_utf8_lossy(&screen.contents())
    );
}

/// A document that declares `net` loads, and a `net:Get` fails when it is
/// called: the player has no network, so the namespace's error result
/// reaches the screen (`docs/specs/2026-12-21-gooey-runner-design.md`
/// §4.1).
#[cfg(unix)] // Keys needs tokio, a unix-only dependency
#[test]
fn a_click_that_fetches_shows_the_net_error() {
    use std::time::{Duration, Instant};
    use wasmtime_wasi::p2::pipe::MemoryOutputPipe;

    let Some(wasm) = player() else { return };
    let dir = temp_dir("netget");
    std::fs::write(
        dir.join("fetch.gooey"),
        r#"<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:x="wonderforge.io/gooey/x"
       xmlns:net="gooey.dev/handlers/net">
  <x:Property Name="Body" Type="string" Default="unfetched"/>
  <VStack>
    <Button Content="fetch" Click="{{net:Get `http://127.0.0.1:1/` | into .Body}}"/>
    <Text>{{.Body}}</Text>
  </VStack>
</Gooey>"#,
    )
    .unwrap();

    let screen = MemoryOutputPipe::new(1 << 20);
    let err = MemoryOutputPipe::new(1 << 16);
    let (keys, rx) = tokio::sync::mpsc::unbounded_channel();
    let shown = |s: &str| String::from_utf8_lossy(&screen.contents()).contains(s);
    let exited = std::sync::atomic::AtomicBool::new(false);
    let wait_for = |s: &str, d: Duration| {
        let end = Instant::now() + d;
        while !shown(s) && !exited.load(Ordering::SeqCst) && Instant::now() < end {
            std::thread::sleep(Duration::from_millis(20));
        }
    };
    let opts = PlayerOptions {
        net: gooey_host::NetPolicy::default(),
        args: vec!["player".into(), "/fetch.gooey".into()],
        env: vec![
            ("COLUMNS".into(), "120".into()),
            ("LINES".into(), "5".into()),
        ],
        dir: dir.clone(),
        processes: None,
        console_size: None,
        packs: PackPolicy::default(),
        view: None,
        stdin: Some(wasmtime_wasi::cli::AsyncStdinStream::new(Keys(rx))),
        stdout: Some(Box::new(screen.clone())),
        stderr: Some(Box::new(err.clone())),
    };
    let code = std::thread::scope(|s| {
        // The thread owns `keys`, so its end is the end of input too: a
        // document that fails to load still ends the test.
        s.spawn(move || {
            wait_for("unfetched", STARTUP);
            let _ = keys.send(b" ".to_vec()); // the player may be gone
            wait_for("ERROR:", ACTED);
            let _ = keys.send(b"\x03".to_vec());
        });
        let code = run_player(&wasm, opts).unwrap();
        exited.store(true, Ordering::SeqCst);
        code
    });
    std::fs::remove_dir_all(&dir).unwrap();
    let stderr = String::from_utf8_lossy(&err.contents()).into_owned();
    assert_eq!(code, 0, "stderr: {stderr}");
    assert!(
        shown("ERROR:"),
        "the net error never reached the screen:\n{}",
        String::from_utf8_lossy(&screen.contents())
    );
}

struct Counting(AtomicUsize, AtomicUsize);

impl Handoff for Counting {
    fn before(&self) {
        self.0.fetch_add(1, Ordering::SeqCst);
    }
    fn after(&self) {
        self.1.fetch_add(1, Ordering::SeqCst);
    }
}

fn argv(args: &[&str]) -> Vec<String> {
    args.iter().map(|a| a.to_string()).collect()
}

#[test]
fn process_run_is_refused_without_a_grant() {
    let mut host = ProcessHost {
        root: std::env::temp_dir(),
        processes: None,
    };
    let got = host.run("/".into(), argv(&["true"]));
    assert!(matches!(got, Err(RunError::Refused)), "{got:?}");
}

#[cfg(unix)] // runs `true` and `false`
#[test]
fn process_run_returns_the_childs_exit_code_and_hands_the_terminal_back() {
    let h = Arc::new(Counting(AtomicUsize::new(0), AtomicUsize::new(0)));
    let mut host = ProcessHost {
        root: std::env::temp_dir(),
        processes: Some(h.clone()),
    };
    assert!(matches!(host.run("/".into(), argv(&["true"])), Ok(0)));
    assert!(matches!(host.run("/".into(), argv(&["false"])), Ok(1)));
    assert_eq!(h.0.load(Ordering::SeqCst), 2);
    assert_eq!(h.1.load(Ordering::SeqCst), 2);
}

#[test]
fn process_run_refuses_a_bad_request_without_a_handoff() {
    let h = Arc::new(Counting(AtomicUsize::new(0), AtomicUsize::new(0)));
    let mut host = ProcessHost {
        root: std::env::temp_dir(),
        processes: Some(h.clone()),
    };
    for (dir, args) in [
        ("/../", argv(&["true"])),
        ("relative", argv(&["true"])),
        ("/", vec![]),
        ("/", argv(&[""])),
    ] {
        let got = host.run(dir.into(), args.clone());
        assert!(
            matches!(got, Err(RunError::BadRequest(_))),
            "{dir:?} {args:?}: {got:?}"
        );
    }
    assert_eq!(h.0.load(Ordering::SeqCst), 0, "no child, no handoff");
}

#[test]
fn process_run_names_a_program_that_cannot_start() {
    let h = Arc::new(Counting(AtomicUsize::new(0), AtomicUsize::new(0)));
    let mut host = ProcessHost {
        root: std::env::temp_dir(),
        processes: Some(h.clone()),
    };
    let got = host.run("/".into(), argv(&["gooey-host-no-such-program"]));
    assert!(matches!(got, Err(RunError::NotStarted(_))), "{got:?}");
    assert_eq!(h.1.load(Ordering::SeqCst), 1, "the terminal comes back");
}

#[test]
fn a_run_of_a_broken_document_puts_the_error_in_the_captured_stderr() {
    let Some(wasm) = player() else { return };
    let dir = temp_dir("run-broken");
    std::fs::write(dir.join("bad.gooey"), "<Gooey><Nope/></Gooey>").unwrap();
    let err = gooey_host::MemoryOutputPipe::new(1 << 16);
    let mut opts = check(dir.clone(), "bad.gooey");
    opts.args = vec!["player".into(), "/bad.gooey".into()];
    opts.stderr = Some(Box::new(err.clone()));
    let code = run_player(&wasm, opts).unwrap();
    std::fs::remove_dir_all(&dir).unwrap();
    assert_eq!(code, 1);
    let text = String::from_utf8_lossy(&err.contents()).into_owned();
    assert!(text.contains("gooey:"), "captured stderr: {text:?}");
}

/// A view for the player's view mode: it keeps every published tree and
/// hands out the queued input events.
#[derive(Default)]
struct TestView {
    trees: std::sync::Mutex<Vec<String>>,
    input: std::sync::Mutex<Vec<String>>,
}

impl gooey_host::View for TestView {
    fn publish(&self, tree: String) {
        self.trees.lock().unwrap().push(tree);
    }
    fn take_input(&self) -> Vec<String> {
        std::mem::take(&mut *self.input.lock().unwrap())
    }
}

impl TestView {
    fn send(&self, event: &str) {
        self.input.lock().unwrap().push(event.into());
    }

    /// Waits up to `limit` for a published tree that `ok` accepts, and
    /// returns it parsed.
    fn wait_for(
        &self,
        limit: Duration,
        ok: impl Fn(&serde_json::Value) -> bool,
    ) -> Option<serde_json::Value> {
        let end = Instant::now() + limit;
        while Instant::now() < end {
            for tree in self.trees.lock().unwrap().iter() {
                let tree: serde_json::Value = serde_json::from_str(tree)
                    .unwrap_or_else(|e| panic!("a published tree does not parse: {e}\n{tree}"));
                if ok(&tree) {
                    return Some(tree);
                }
            }
            std::thread::sleep(Duration::from_millis(20));
        }
        None
    }
}

/// The wait for the first tree or frame. It includes compiling the
/// player component, which takes most of a minute on a loaded machine.
const FIRST_TREE: Duration = Duration::from_secs(180);
/// The wait for a tree or frame after the first.
const LATER_TREE: Duration = Duration::from_secs(60);
/// How long a test waits for the player to end after a close. The window
/// host waits 2 s and then returns without the player (spec Surface 4):
/// that is the host's bound, not the player's. This one leaves room for a
/// loaded machine and checks only that a close ends the player.
const CLOSE_BOUND: Duration = Duration::from_secs(10);

/// Whether `node` or a node under it has the label `label`.
fn has_label(node: &serde_json::Value, label: &str) -> bool {
    node["label"] == label
        || node["children"]
            .as_array()
            .is_some_and(|c| c.iter().any(|n| has_label(n, label)))
}

/// Runs the hello sample in view mode. See [`view_mode_of`].
fn view_mode(wasm: Vec<u8>, view: Arc<TestView>) -> mpsc::Receiver<i32> {
    let packs = PackPolicy::default();
    view_mode_of(wasm, view, samples(), "hello.gooey", packs, None)
}

/// Runs `file` in `dir` in view mode, as `gooey --engine web` runs it
/// (Surface 1 and 4 of `docs/specs/2026-12-21-gooey-web-engine.md`): a
/// view attached, exactly the fixed environment, a stdout that keeps
/// nothing and a stdin that never yields, on a thread of its own. The
/// receiver gets the exit code. Nothing but a close ends a player whose
/// document loads, so a test bounds its wait with [`closed`] instead of
/// joining the thread.
fn view_mode_of(
    wasm: Vec<u8>,
    view: Arc<TestView>,
    dir: PathBuf,
    file: &str,
    packs: PackPolicy,
    stderr: Option<Box<dyn wasmtime_wasi::cli::StdoutStream + Sync>>,
) -> mpsc::Receiver<i32> {
    let opts = PlayerOptions {
        net: gooey_host::NetPolicy::default(),
        args: vec!["player".into(), "--view".into(), format!("/{file}")],
        env: vec![
            ("COLUMNS".into(), "120".into()),
            ("LINES".into(), "40".into()),
            ("TERM".into(), "xterm-256color".into()),
            ("COLORTERM".into(), "truecolor".into()),
        ],
        dir,
        processes: None,
        console_size: None,
        view: Some(view),
        packs,
        stdin: Some(gooey_host::terminal::no_input()),
        stdout: Some(gooey_host::terminal::no_output()),
        stderr,
    };
    let (tx, rx) = mpsc::channel();
    std::thread::spawn(move || {
        let _ = tx.send(run_player(&wasm, opts).unwrap());
    });
    rx
}

/// Sends a close and returns the player's exit code. It panics unless the
/// player ends within [`CLOSE_BOUND`].
fn closed(view: &TestView, player: &mpsc::Receiver<i32>) -> i32 {
    view.send(r#"{"close":{}}"#);
    player
        .recv_timeout(CLOSE_BOUND)
        .unwrap_or_else(|e| panic!("the player did not end within {CLOSE_BOUND:?} of a close: {e}"))
}

/// The player in view mode publishes a `gooey.view.v0` tree message that
/// names the sample's button, and a close event ends it with 0.
#[test]
fn view_mode_publishes_the_tree() {
    let Some(wasm) = player() else { return };
    let view = Arc::new(TestView::default());
    let player = view_mode(wasm, view.clone());
    let tree = view.wait_for(FIRST_TREE, |t| has_label(&t["root"], "read notes.txt"));
    let code = closed(&view, &player);
    let tree = tree.unwrap_or_else(|| {
        panic!(
            "no published tree names the button: {:?}",
            view.trees.lock().unwrap()
        )
    });
    assert_eq!(code, 0);
    assert_eq!(tree["v"], 0);
    assert_eq!(tree["rev"], 1);
    assert_eq!(tree["cols"], 120);
    assert_eq!(tree["rows"], 40);
    assert_eq!(tree["title"], "hello.gooey");
}

/// A `keys` event from the view types into the focused TextBox, and the
/// heading bound to it changes in a later published tree.
#[test]
fn view_mode_takes_keys() {
    let Some(wasm) = player() else { return };
    let view = Arc::new(TestView::default());
    let player = view_mode(wasm, view.clone());
    let typed = view
        .wait_for(FIRST_TREE, |t| has_label(&t["root"], "hello, WORLD"))
        .and_then(|_| {
            view.send(r#"{"keys":{"text":"X"}}"#);
            view.wait_for(LATER_TREE, |t| has_label(&t["root"], "hello, XWORLD"))
        });
    let code = closed(&view, &player);
    assert!(
        typed.is_some(),
        "the heading never changed: {:?}",
        view.trees.lock().unwrap().last()
    );
    assert_eq!(code, 0);
}

/// A document that fails to load in view mode ends the player with 1 and
/// the reason on its stderr, and publishes nothing.
#[test]
fn view_mode_load_failure_exits_one() {
    let Some(wasm) = player() else { return };
    let dir = temp_dir("view-broken");
    std::fs::write(dir.join("bad.gooey"), "<Gooey><Nope/></Gooey>").unwrap();
    let err = gooey_host::MemoryOutputPipe::new(1 << 16);
    let view = Arc::new(TestView::default());
    let player = view_mode_of(
        wasm,
        view.clone(),
        dir.clone(),
        "bad.gooey",
        PackPolicy::default(),
        Some(Box::new(err.clone())),
    );
    let code = player
        .recv_timeout(FIRST_TREE)
        .unwrap_or_else(|e| panic!("the player did not end: {e}"));
    std::fs::remove_dir_all(&dir).unwrap();
    let text = String::from_utf8_lossy(&err.contents()).into_owned();
    assert_eq!(code, 1, "stderr: {text}");
    assert!(text.contains("Nope"), "stderr names no reason: {text:?}");
    assert!(view.trees.lock().unwrap().is_empty());
}

/// The middle of the button labelled `label`, in cells.
fn button(node: &serde_json::Value, label: &str) -> Option<(i64, i64)> {
    if node["role"] == "button" && node["label"] == label {
        let b = &node["bounds"];
        let at = |start: &str, size: &str| Some(b[start].as_i64()? + b[size].as_i64()? / 2);
        return Some((at("x", "w")?, at("y", "h")?));
    }
    let children = node["children"].as_array()?;
    children.iter().find_map(|n| button(n, label))
}

/// The demo's page of packs that reach outside it (`hosts/demo`), as the
/// window runs it: each button is clicked where it is drawn, and its pack's
/// result is in the tree the window draws.
#[cfg(unix)]
#[test]
fn the_reach_demo_works_in_a_window() {
    use std::io::{Read, Write};
    let Some(wasm) = player() else { return };
    let Some(built) = std::env::var_os("GOOEY_PACKS_DIR").map(PathBuf::from) else {
        assert!(std::env::var_os("CI").is_none(), "GOOEY_PACKS_DIR is unset");
        eprintln!("skipped: GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it");
        return;
    };
    let site = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let url = format!("http://{}", site.local_addr().unwrap());
    std::thread::spawn(move || {
        for stream in site.incoming() {
            let mut stream = stream.unwrap();
            let _ = stream.read(&mut [0; 4096]);
            let _ =
                stream.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 14\r\n\r\nfrom the site\n");
        }
    });
    let dir = temp_dir("view-reach");
    let source = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../demo/reach.gooey");
    let mut page = std::fs::read_to_string(source).unwrap();
    page = page.replace("@URL@", &url);
    for pack in ["str", "env", "fs", "net", "exec"] {
        let bytes = std::fs::read(built.join(format!("{pack}.wasm"))).unwrap();
        let digest: String = Sha256::digest(&bytes)
            .iter()
            .map(|b| format!("{b:02x}"))
            .collect();
        page = page.replace(
            &format!("@{}@", pack.to_uppercase()),
            &format!("sha256:{digest}"),
        );
        std::fs::write(dir.join(format!("{pack}.wasm")), bytes).unwrap();
    }
    std::fs::write(dir.join("reach.gooey"), page).unwrap();
    let grants = [
        "env=env:USER,USERNAME".to_owned(),
        format!("fs=fs:{}", dir.display()),
        format!("net=net:{url}"),
        "exec=exec:who=echo it ran".into(),
        "exec=exec:slow=echo slowly".into(),
    ];
    let packs = PackPolicy {
        grants: grants
            .map(|g| Grant::parse(&format!("gooey.dev/packs/{g}")).unwrap())
            .into(),
        ..PackPolicy::default()
    };
    let view = Arc::new(TestView::default());
    let player = view_mode_of(wasm, view.clone(), dir.clone(), "reach.gooey", packs, None);
    let shows = |limit, text: &str| view.wait_for(limit, |t| t["root"].to_string().contains(text));
    let first = shows(FIRST_TREE, "TYPE HERE WHILE A COMMAND RUNS");
    let mut missing = Vec::new();
    for (label, result) in [
        ("list", "exec.wasm  "), // a row of the folder
        ("get", "from the site"),
        ("who", "it ran"),
        ("slow", "slowly"),
    ] {
        let at = first.as_ref().and_then(|t| button(&t["root"], label));
        let (x, y) = at.unwrap_or_else(|| panic!("no button {label}: {first:?}"));
        view.send(&format!(r#"{{"click":{{"x":{x},"y":{y}}}}}"#));
        if shows(LATER_TREE, result).is_none() {
            missing.push(label);
        }
    }
    let code = closed(&view, &player);
    std::fs::remove_dir_all(&dir).unwrap();
    assert!(
        missing.is_empty(),
        "nothing came of {missing:?}: {:?}",
        view.trees.lock().unwrap().last()
    );
    assert_eq!(code, 0);
}
