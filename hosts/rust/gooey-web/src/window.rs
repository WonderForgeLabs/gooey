//! The event loop: one window and one webview, which show the picker and
//! then the running app.

use std::borrow::Cow;
use std::panic::{self, AssertUnwindSafe};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use gooey_host::View;
use tao::dpi::LogicalSize;
use tao::event::{Event, WindowEvent};
use tao::event_loop::{ControlFlow, EventLoop, EventLoopBuilder, EventLoopProxy};
use tao::platform::run_return::EventLoopExtRunReturn;
use tao::window::{Window, WindowBuilder};
use wasmtime::{Result, format_err};
use wry::http::header::CONTENT_TYPE;
use wry::http::{Request, Response, StatusCode};
use wry::{NewWindowResponse, PageLoadEvent, WebView, WebViewBuilder};

use crate::ipc::{self, Ipc};
use crate::script;
use crate::view::PageView;
use crate::{Engine, Gui, Pick};

/// How long `file: None` waits for the OS to hand a document over.
const OPEN_WAIT: Duration = Duration::from_secs(5);
/// How long a closed window waits for the player to end.
const CLOSE_WAIT: Duration = Duration::from_secs(2);
/// The input event a closed window sends the player.
const CLOSE: &str = r#"{"close":{}}"#;

/// The custom protocol's name, and the page's address under it. WebView2
/// takes no scheme of its own, so wry serves the same handler under
/// `http://gooey.app/` on Windows.
const SCHEME: &str = "gooey";
#[cfg(windows)]
const PAGE_URL: &str = "http://gooey.app/";
#[cfg(not(windows))]
const PAGE_URL: &str = "gooey://app/";

/// What reaches the event loop from the webview and the player thread.
enum Msg {
    /// The page started (false) or finished (true) loading.
    Loaded(bool),
    /// A message from the page.
    Ipc(String),
    /// A tree the player published.
    Tree(String),
    /// The player ended.
    Played(Result<i32>),
    /// A stage's deadline may have passed. tao's GTK loop does not wake
    /// for `ControlFlow::WaitUntil` (tao 0.38.0
    /// `platform_impl/linux/event_loop.rs` `run_return` blocks in
    /// `gtk::main_iteration_do` with no timer), so a thread sends this.
    Alarm,
}

enum Stage {
    /// No document yet: the OS has until then to hand one over.
    Waiting(Instant),
    /// The picker is up for this document.
    Picking(PathBuf),
    /// The player runs.
    Playing,
    /// The window was closed; the player has until then to end.
    Closing(Instant),
    /// The player failed; the page shows why until the window closes.
    Failed(String),
}

/// What happens once the document is known.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum First {
    /// `on_pick` with this pick at once, as if the picker had answered.
    Decide(Pick),
    /// The picker.
    Picker,
    /// The app.
    Play,
}

/// A preset wins over the picker.
fn first(preset: Option<Pick>, picker: bool) -> First {
    match (preset, picker) {
        (Some(pick), _) => First::Decide(pick),
        (None, true) => First::Picker,
        (None, false) => First::Play,
    }
}

pub(crate) fn run<F, P>(gui: Gui, on_pick: F, play: P) -> Result<i32>
where
    F: FnMut(&Path, &Pick) -> Result<bool> + 'static,
    P: Fn(&Path, Arc<dyn View>) -> Result<i32> + Send + Sync + 'static,
{
    let mut event_loop = event_loop()?;
    let proxy = event_loop.create_proxy();
    let window = WindowBuilder::new()
        .with_title("gooey")
        .with_inner_size(LogicalSize::new(1000.0, 720.0))
        .with_visible(false)
        .build(&event_loop)
        .map_err(|e| format_err!("could not open a window: {e}"))?;
    let webview = webview(&window, gui.page, proxy.clone())?;

    let publish = Mutex::new(proxy.clone());
    let view = Arc::new(PageView::new(move |tree| {
        let proxy = publish.lock().unwrap_or_else(PoisonError::into_inner);
        // Fails only once the loop has ended, when no one looks.
        let _ = proxy.send_event(Msg::Tree(tree));
    }));
    let mut host = Host {
        window: &window,
        webview: &webview,
        proxy,
        view,
        engines: gui.picker.clone().unwrap_or_default(),
        first: first(gui.preset, gui.picker.is_some()),
        on_pick,
        play: Some(play),
        stage: Stage::Waiting(Instant::now() + OPEN_WAIT),
        loaded: false,
        tree: None,
    };
    let mut outcome = match gui.file {
        Some(file) => host.open(file),
        None => {
            host.alarm(OPEN_WAIT);
            None
        }
    };
    if outcome.is_none() {
        event_loop.run_return(|event, _, control_flow| {
            if let Some(end) = host.event(event) {
                outcome = Some(end);
                *control_flow = ControlFlow::Exit;
            } else {
                *control_flow = ControlFlow::Wait;
            }
        });
    }
    outcome.unwrap_or_else(|| Err(format_err!("the desktop's display went away")))
}

/// The loop, on whichever thread calls `run`.
fn event_loop() -> Result<EventLoop<Msg>> {
    let mut builder = EventLoopBuilder::<Msg>::with_user_event();
    #[cfg(any(
        target_os = "linux",
        target_os = "dragonfly",
        target_os = "freebsd",
        target_os = "netbsd",
        target_os = "openbsd",
    ))]
    {
        use tao::platform::unix::EventLoopBuilderExtUnix;
        // GTK needs one thread, not the main one; tests run on others.
        builder.with_any_thread(true);
        // tao panics when GTK cannot reach the display that DISPLAY or
        // WAYLAND_DISPLAY names. That is the no-desktop error, so the
        // panic's own report is held back (no other thread runs yet).
        let report = panic::take_hook();
        panic::set_hook(Box::new(|_| {}));
        let built = panic::catch_unwind(AssertUnwindSafe(|| builder.build()));
        panic::set_hook(report);
        built.map_err(|_| format_err!(crate::display::NO_DESKTOP))
    }
    #[cfg(not(any(
        target_os = "linux",
        target_os = "dragonfly",
        target_os = "freebsd",
        target_os = "netbsd",
        target_os = "openbsd",
    )))]
    Ok(builder.build())
}

fn webview(window: &Window, page: &'static str, proxy: EventLoopProxy<Msg>) -> Result<WebView> {
    let ipc = proxy.clone();
    let builder = WebViewBuilder::new()
        .with_custom_protocol(SCHEME.into(), move |_, request| serve(page, &request))
        .with_url(PAGE_URL)
        // The page reaches nothing but itself.
        .with_navigation_handler(|url| url.starts_with(PAGE_URL))
        .with_new_window_req_handler(|_, _| NewWindowResponse::Deny)
        .with_ipc_handler(move |request: Request<String>| {
            let _ = ipc.send_event(Msg::Ipc(request.into_body()));
        })
        .with_on_page_load_handler(move |event, _| {
            let finished = matches!(event, PageLoadEvent::Finished);
            let _ = proxy.send_event(Msg::Loaded(finished));
        });
    #[cfg(any(
        target_os = "linux",
        target_os = "dragonfly",
        target_os = "freebsd",
        target_os = "netbsd",
        target_os = "openbsd",
    ))]
    let webview = {
        use tao::platform::unix::WindowExtUnix;
        use wry::WebViewBuilderExtUnix;
        // build_gtk works on Wayland too; build works on X11 only.
        let vbox = window
            .default_vbox()
            .ok_or_else(|| format_err!("tao's window has no GTK box"))?;
        builder.build_gtk(vbox)
    };
    #[cfg(not(any(
        target_os = "linux",
        target_os = "dragonfly",
        target_os = "freebsd",
        target_os = "netbsd",
        target_os = "openbsd",
    )))]
    let webview = builder.build(window);
    webview.map_err(|e| format_err!("could not start the web view: {e}"))
}

/// The custom protocol: the page at the root, nothing anywhere else.
fn serve(page: &'static str, request: &Request<Vec<u8>>) -> Response<Cow<'static, [u8]>> {
    let response = match request.uri().path() {
        "" | "/" => Response::builder()
            .header(CONTENT_TYPE, "text/html; charset=utf-8")
            .body(Cow::Borrowed(page.as_bytes())),
        _ => Response::builder()
            .status(StatusCode::NOT_FOUND)
            .body(Cow::Borrowed(&[][..])),
    };
    response.expect("a status and a static header always build")
}

struct Host<'w, F, P> {
    window: &'w Window,
    webview: &'w WebView,
    proxy: EventLoopProxy<Msg>,
    view: Arc<PageView>,
    engines: Vec<Engine>,
    /// What happens once the document is known.
    first: First,
    on_pick: F,
    /// Taken when the player starts.
    play: Option<P>,
    stage: Stage,
    /// Whether the page has loaded; scripts run only then.
    loaded: bool,
    /// The newest tree's script, run again if the page reloads.
    tree: Option<String>,
}

/// Each step returns `Some` with the loop's result when the loop ends.
type End = Option<Result<i32>>;

impl<F, P> Host<'_, F, P>
where
    F: FnMut(&Path, &Pick) -> Result<bool>,
    P: Fn(&Path, Arc<dyn View>) -> Result<i32> + Send + Sync + 'static,
{
    fn event(&mut self, event: Event<'_, Msg>) -> End {
        match event {
            Event::NewEvents(_) => self.deadline(),
            Event::Opened { urls } => match self.stage {
                Stage::Waiting(_) => match urls.iter().find_map(|url| url.to_file_path().ok()) {
                    Some(file) => self.open(file),
                    None => None,
                },
                // A second document while one is up: this window shows one.
                _ => None,
            },
            Event::WindowEvent {
                event: WindowEvent::CloseRequested,
                ..
            } => self.close(),
            Event::UserEvent(msg) => self.message(msg),
            _ => None,
        }
    }

    /// Wakes the loop with `Msg::Alarm` once `wait` has passed.
    fn alarm(&self, wait: Duration) {
        let at = Instant::now() + wait;
        let proxy = self.proxy.clone();
        // Without the thread a deadline passes only at the next event;
        // the stage still ends then.
        let _ = thread::Builder::new()
            .name("gooey-alarm".into())
            .spawn(move || {
                thread::sleep(at.saturating_duration_since(Instant::now()));
                let _ = proxy.send_event(Msg::Alarm);
            });
    }

    /// The document is known: the picker, the preset pick, or the app.
    fn open(&mut self, file: PathBuf) -> End {
        match self.first {
            First::Decide(pick) => self.decide(file, pick),
            First::Picker => {
                self.stage = Stage::Picking(file);
                self.window.set_visible(true);
                self.replay();
                None
            }
            First::Play => self.start(file),
        }
    }

    /// `on_pick` for this pick: the window, or the end.
    fn decide(&mut self, file: PathBuf, pick: Pick) -> End {
        match (self.on_pick)(&file, &pick) {
            Ok(true) => self.start(file),
            Ok(false) => Some(Ok(0)),
            Err(e) => Some(Err(e)),
        }
    }

    fn start(&mut self, file: PathBuf) -> End {
        let Some(play) = self.play.take() else {
            return Some(Err(format_err!("the player started twice")));
        };
        let view: Arc<dyn View> = self.view.clone();
        let done = Mutex::new(self.proxy.clone());
        let title = script::shown_name(&file);
        let spawned = thread::Builder::new()
            .name("gooey-player".into())
            .spawn(move || {
                let result = panic::catch_unwind(AssertUnwindSafe(|| play(&file, view)))
                    .unwrap_or_else(|_| Err(format_err!("the player panicked")));
                let done = done.lock().unwrap_or_else(PoisonError::into_inner);
                let _ = done.send_event(Msg::Played(result));
            });
        if let Err(e) = spawned {
            return Some(Err(format_err!("could not start the player's thread: {e}")));
        }
        self.stage = Stage::Playing;
        self.window.set_title(&title);
        self.window.set_visible(true);
        None
    }

    fn deadline(&mut self) -> End {
        let now = Instant::now();
        match self.stage {
            Stage::Waiting(at) if now >= at => Some(Err(format_err!(
                "no document arrived within {} seconds; to open one, run `gooey FILE.gooey`",
                OPEN_WAIT.as_secs()
            ))),
            Stage::Closing(at) if now >= at => {
                eprintln!(
                    "gooey: the app did not end within {} seconds of its window closing",
                    CLOSE_WAIT.as_secs()
                );
                Some(Ok(0))
            }
            _ => None,
        }
    }

    fn close(&mut self) -> End {
        match self.stage {
            Stage::Waiting(_) | Stage::Picking(_) | Stage::Failed(_) => Some(Ok(1)),
            Stage::Playing => {
                self.view.push(CLOSE.into());
                self.window.set_visible(false);
                self.stage = Stage::Closing(Instant::now() + CLOSE_WAIT);
                self.alarm(CLOSE_WAIT);
                None
            }
            Stage::Closing(_) => None,
        }
    }

    fn message(&mut self, msg: Msg) -> End {
        match msg {
            Msg::Loaded(finished) => {
                self.loaded = finished;
                if finished {
                    self.replay();
                }
                None
            }
            Msg::Ipc(text) => self.ipc(ipc::parse(&text)),
            Msg::Tree(tree) => {
                if let Stage::Playing = self.stage {
                    match script::tree(&tree) {
                        Ok(script) => {
                            self.eval(&script);
                            self.tree = Some(script);
                        }
                        Err(e) => eprintln!("gooey: a tree that is not JSON was dropped: {e}"),
                    }
                }
                None
            }
            Msg::Alarm => self.deadline(),
            Msg::Played(Ok(code)) => Some(Ok(code)),
            Msg::Played(Err(e)) => {
                let message = format!("{e:#}");
                eprintln!("gooey: {message}");
                if let Stage::Closing(_) = self.stage {
                    return Some(Ok(1));
                }
                self.stage = Stage::Failed(message);
                self.window.set_visible(true);
                self.replay();
                None
            }
        }
    }

    fn ipc(&mut self, ipc: Ipc) -> End {
        match (ipc, &self.stage) {
            (Ipc::Pick(pick), Stage::Picking(file)) if self.engines.contains(&pick.engine) => {
                let file = file.clone();
                self.decide(file, pick)
            }
            (Ipc::Cancel, Stage::Picking(_)) => Some(Ok(1)),
            (Ipc::Input(event), Stage::Playing) => {
                self.view.push(event);
                None
            }
            _ => None,
        }
    }

    /// Shows the stage on a page that has just loaded.
    fn replay(&self) {
        match &self.stage {
            Stage::Waiting(_) => {}
            Stage::Picking(file) => self.eval(&script::picker(file, &self.engines)),
            Stage::Playing | Stage::Closing(_) => {
                if let Some(tree) = &self.tree {
                    self.eval(tree);
                }
            }
            Stage::Failed(message) => self.eval(&script::error(message)),
        }
    }

    fn eval(&self, script: &str) {
        if !self.loaded {
            return;
        }
        if let Err(e) = self.webview.evaluate_script(script) {
            eprintln!("gooey: the page did not take a script: {e}");
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn get(path: &str) -> Response<Cow<'static, [u8]>> {
        let request = Request::builder()
            .uri(format!("{PAGE_URL}{}", path.trim_start_matches('/')))
            .body(Vec::new())
            .unwrap();
        serve("<!DOCTYPE html><p>page", &request)
    }

    #[test]
    fn a_preset_skips_the_picker() {
        let web = Pick {
            engine: Engine::Web,
            always: false,
        };
        let console = Pick {
            engine: Engine::Console,
            always: true,
        };
        assert_eq!(first(Some(web), true), First::Decide(web));
        assert_eq!(first(Some(console), false), First::Decide(console));
        assert_eq!(first(None, true), First::Picker);
        assert_eq!(first(None, false), First::Play);
    }

    #[test]
    fn the_page_is_served_at_the_root_only() {
        let page = get("/");
        assert_eq!(page.status(), StatusCode::OK);
        assert_eq!(page.headers()[CONTENT_TYPE], "text/html; charset=utf-8");
        assert_eq!(&page.body()[..], b"<!DOCTYPE html><p>page");
        for path in ["/favicon.ico", "/x/y.js"] {
            assert_eq!(get(path).status(), StatusCode::NOT_FOUND, "{path}");
        }
    }
}
