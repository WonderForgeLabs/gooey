//! The event loop: one window and one webview, driven by the [`Machine`].

use std::panic::{self, AssertUnwindSafe};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::{Arc, Mutex, PoisonError};
use std::thread;
use std::time::Duration;

use gooey_host::View;
use tao::dpi::LogicalSize;
use tao::event::{Event, WindowEvent};
use tao::event_loop::{
    ControlFlow, EventLoop, EventLoopBuilder, EventLoopProxy, EventLoopWindowTarget,
};
use tao::platform::run_return::EventLoopExtRunReturn;
use tao::window::{Window, WindowBuilder};
use wasmtime::{Result, format_err};
use wry::http::Request;
use wry::{NewWindowResponse, PageLoadEvent, WebContext, WebView, WebViewBuilder};

use crate::machine::{Deadline, Effect, Machine};
use crate::view::PageView;
use crate::{Ask, Gui, Pick, page};

/// What reaches the loop from the webview and the other threads.
enum Msg {
    /// The page started (false) or finished (true) loading.
    Loaded(bool),
    /// A message from the page, from the page's own origin.
    Ipc(String),
    /// A tree the player published.
    Tree(String),
    /// What the document wants.
    Asked(Result<Option<Ask>>),
    /// The player ended.
    Played(Result<i32>),
    /// A deadline's time has passed. The GTK loop ignores
    /// `ControlFlow::WaitUntil` (tao 0.38.0
    /// `platform_impl/linux/event_loop.rs` `run_return` blocks in
    /// `gtk::main_iteration_do` with no timer), so a timer thread sends
    /// this.
    Alarm(Deadline),
}

pub(crate) fn run<F, A, P>(gui: Gui, on_pick: F, ask: A, play: P) -> Result<i32>
where
    F: FnMut(&Path, &Pick) -> Result<bool> + 'static,
    A: Fn(&Path) -> Result<Option<Ask>> + Send + 'static,
    P: Fn(&Path, Arc<dyn View>) -> Result<i32> + Send + Sync + 'static,
{
    // First, before this starts any thread: the panic hook swap in
    // `event_loop` is safe only then.
    let mut event_loop = event_loop()?;
    let proxy = event_loop.create_proxy();
    #[cfg(target_os = "macos")]
    crate::menu::install();

    let publish = Mutex::new(proxy.clone());
    let view = Arc::new(PageView::new(move |tree| {
        let proxy = publish.lock().unwrap_or_else(PoisonError::into_inner);
        // Fails only once the loop has ended, when no one looks.
        let _ = proxy.send_event(Msg::Tree(tree));
    }));
    let mut machine = Machine::new(gui.picker, gui.preset, on_pick, view.clone());
    let mut window_loop = Loop {
        page: gui.page,
        proxy,
        view,
        ask: Some(ask),
        play: Some(play),
        title: "gooey".into(),
        webview: None,
        context: None,
        window: None,
    };

    let mut outcome = machine.start(gui.file);
    if let Err(e) = window_loop.carry_out(&event_loop, machine.effects()) {
        outcome = Some(Err(e));
    }
    if outcome.is_none() {
        event_loop.run_return(|event, target, control_flow| {
            let end = match event {
                Event::Opened { urls } => {
                    let files = urls.iter().filter_map(|u| u.to_file_path().ok());
                    machine.opened(files.collect())
                }
                Event::WindowEvent {
                    event: WindowEvent::CloseRequested,
                    ..
                } => machine.close(),
                Event::UserEvent(msg) => match msg {
                    Msg::Loaded(finished) => {
                        machine.loaded(finished);
                        None
                    }
                    Msg::Ipc(text) => machine.ipc(&text),
                    Msg::Tree(tree) => {
                        machine.tree(&tree);
                        None
                    }
                    Msg::Asked(result) => {
                        machine.asked(result);
                        None
                    }
                    Msg::Played(result) => machine.played(result),
                    Msg::Alarm(deadline) => machine.alarm(deadline),
                },
                _ => None,
            };
            let end = match window_loop.carry_out(target, machine.effects()) {
                Ok(()) => end,
                Err(e) => Some(Err(e)),
            };
            *control_flow = match end {
                Some(end) => {
                    outcome = Some(end);
                    ControlFlow::Exit
                }
                None => ControlFlow::Wait,
            };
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
        crate::display::check(|name| std::env::var_os(name))?;
        // GTK needs one thread, not the main one; tests run on others.
        builder.with_any_thread(true);
        // tao panics when GTK cannot reach the display ("Failed to
        // initialize gtk backend!"). That is the no-desktop error, so the
        // panic's report is held back for the call. The hook is the
        // process's: this is safe only while no other thread can panic,
        // and `run` calls this before it starts any (spec Surface 4).
        let report = panic::take_hook();
        panic::set_hook(Box::new(|_| {}));
        let built = panic::catch_unwind(AssertUnwindSafe(|| builder.build()));
        panic::set_hook(report);
        built.map_err(|_| crate::display::no_desktop())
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

/// WebView2 keeps its data in `%LOCALAPPDATA%\gooey\WebView2`; without a
/// folder it writes one beside `gooey.exe`.
#[cfg(windows)]
fn web_context() -> Result<WebContext> {
    let local = dirs::data_local_dir()
        .ok_or_else(|| format_err!("no local application data folder for the web view"))?;
    Ok(WebContext::new(Some(local.join("gooey").join("WebView2"))))
}

#[cfg(not(windows))]
fn web_context() -> Result<WebContext> {
    Ok(WebContext::new(None))
}

fn webview(
    window: &Window,
    html: &'static str,
    proxy: EventLoopProxy<Msg>,
    context: &mut WebContext,
) -> Result<WebView> {
    let ipc = proxy.clone();
    let builder = WebViewBuilder::new_with_web_context(context)
        .with_custom_protocol(page::SCHEME.into(), move |_, request| {
            page::serve(html, &request)
        })
        .with_url(page::URL)
        .with_navigation_handler(|url| page::is_on(&url, page::ORIGIN))
        .with_new_window_req_handler(|_, _| NewWindowResponse::Deny)
        .with_download_started_handler(|_, _| false)
        .with_devtools(cfg!(debug_assertions))
        .with_incognito(true)
        .with_ipc_handler(move |request: Request<String>| {
            if page::is_on(&request.uri().to_string(), page::ORIGIN) {
                let _ = ipc.send_event(Msg::Ipc(request.into_body()));
            }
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

/// Carries out the machine's effects. The window and its webview are
/// built on the first `Show` or `Play`, so a run that shows nothing (a
/// preset that started a console) starts no web engine.
struct Loop<A, P> {
    page: &'static str,
    proxy: EventLoopProxy<Msg>,
    view: Arc<PageView>,
    /// Taken when the document is known: a run has one.
    ask: Option<A>,
    /// Taken when the player starts.
    play: Option<P>,
    /// The title the window has, or gets when it is built.
    title: String,
    // In drop order: the webview before its context and its window.
    webview: Option<WebView>,
    context: Option<WebContext>,
    window: Option<Window>,
}

impl<A, P> Loop<A, P>
where
    A: Fn(&Path) -> Result<Option<Ask>> + Send + 'static,
    P: Fn(&Path, Arc<dyn View>) -> Result<i32> + Send + Sync + 'static,
{
    fn carry_out(
        &mut self,
        target: &EventLoopWindowTarget<Msg>,
        effects: Vec<Effect>,
    ) -> Result<()> {
        for effect in effects {
            match effect {
                Effect::Show => self.build(target)?.set_visible(true),
                Effect::Hide => {
                    if let Some(window) = &self.window {
                        window.set_visible(false);
                    }
                }
                Effect::Title(title) => {
                    if let Some(window) = &self.window {
                        window.set_title(&title);
                    }
                    self.title = title;
                }
                // A script the page does not take has nothing to report to.
                Effect::Eval(script) => {
                    if let Some(webview) = &self.webview {
                        let _ = webview.evaluate_script(&script);
                    }
                }
                Effect::Reload => {
                    if let Some(webview) = &self.webview {
                        let _ = webview.reload();
                    }
                }
                Effect::Ask(file) => {
                    if let Some(ask) = self.ask.take() {
                        self.work("gooey-ask", Msg::Asked, move || ask(&file));
                    }
                }
                Effect::Play(file) => {
                    self.build(target)?;
                    self.play(file);
                }
                Effect::Alarm(deadline, wait) => self.alarm(deadline, wait),
                Effect::Launch(file) => launch(&file),
            }
        }
        Ok(())
    }

    /// The window and its webview, built the first time.
    fn build(&mut self, target: &EventLoopWindowTarget<Msg>) -> Result<&Window> {
        if self.window.is_none() {
            let window = WindowBuilder::new()
                .with_title(&self.title)
                .with_inner_size(LogicalSize::new(1000.0, 720.0))
                .with_visible(false)
                .build(target)
                .map_err(|e| format_err!("could not open a window: {e}"))?;
            let mut context = web_context()?;
            let webview = webview(&window, self.page, self.proxy.clone(), &mut context)?;
            self.webview = Some(webview);
            self.context = Some(context);
            self.window = Some(window);
        }
        Ok(self.window.as_ref().expect("built above"))
    }

    fn play(&mut self, file: PathBuf) {
        let Some(play) = self.play.take() else {
            return;
        };
        let view: Arc<dyn View> = self.view.clone();
        self.work("gooey-player", Msg::Played, move || play(&file, view));
    }

    /// Runs `job`, which runs the player, on a thread of its own, and sends
    /// the loop its result.
    fn work<T: 'static>(
        &self,
        name: &str,
        msg: fn(Result<T>) -> Msg,
        job: impl FnOnce() -> Result<T> + Send + 'static,
    ) {
        let done = Mutex::new(self.proxy.clone());
        let spawned = thread::Builder::new().name(name.into()).spawn(move || {
            let result = panic::catch_unwind(AssertUnwindSafe(job))
                .unwrap_or_else(|_| Err(format_err!("the player panicked")));
            let done = done.lock().unwrap_or_else(PoisonError::into_inner);
            let _ = done.send_event(msg(result));
        });
        if let Err(e) = spawned {
            let failed = Err(format_err!("could not start the player's thread: {e}"));
            let _ = self.proxy.send_event(msg(failed));
        }
    }

    fn alarm(&self, deadline: Deadline, wait: Duration) {
        let proxy = self.proxy.clone();
        let spawned = thread::Builder::new()
            .name("gooey-alarm".into())
            .spawn(move || {
                thread::sleep(wait);
                let _ = proxy.send_event(Msg::Alarm(deadline));
            });
        if spawned.is_err() {
            // No thread to wait in: the time is up now rather than never.
            let _ = self.proxy.send_event(Msg::Alarm(deadline));
        }
    }
}

/// Another document for its own picker, in a process of its own (macOS).
fn launch(file: &Path) {
    if let Ok(exe) = std::env::current_exe() {
        // Nothing waits on it; a failure leaves this run as it was.
        let _ = Command::new(exe).arg("--picker").arg(file).spawn();
    }
}
