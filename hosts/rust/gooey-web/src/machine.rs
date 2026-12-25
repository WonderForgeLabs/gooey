//! What `run` does, without a window (`docs/specs/2026-12-21-gooey-web-engine.md`,
//! Surface 4, `gooey-web`). Each input is one event the loop meets; each
//! returns `Some` with `run`'s result when the loop ends, and leaves the
//! window's work as [`Effect`]s for the loop to carry out.

use std::mem;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use wasmtime::{Error, Result};

use crate::ipc::{self, Ipc};
use crate::script;
use crate::view::PageView;
use crate::{Ask, Engine, Pick, Usage};

/// How long `file: None` waits for the OS to hand a document over.
pub(crate) const DOCUMENT_WAIT: Duration = Duration::from_secs(5);
/// How long a closed app window waits for the player.
pub(crate) const CLOSE_WAIT: Duration = Duration::from_secs(2);
/// The message when no document arrived.
pub(crate) const NO_DOCUMENT: &str =
    "Open a .gooey file to run it, or run `gooey FILE.gooey` from a terminal.";
/// The input event a closed app window sends the player.
const CLOSE: &str = r#"{"close":{}}"#;

/// What the loop does for the machine.
#[derive(Debug, PartialEq, Eq)]
pub(crate) enum Effect {
    /// Show the window (it opens hidden).
    Show,
    /// Hide the window.
    Hide,
    /// Set the window's title.
    Title(String),
    /// Run this script in the page.
    Eval(String),
    /// Ask `ask` on its own thread what this document wants.
    Ask(PathBuf),
    /// Start the player on its own thread for this document.
    Play(PathBuf),
    /// Send [`Machine::alarm`] with this deadline once the time has passed.
    Alarm(Deadline, Duration),
    /// Load the page again, fresh: it shows "Loading…" until a message.
    Reload,
    /// Start `current_exe() --picker <file>` as a new process.
    Launch(PathBuf),
}

/// The deadlines, each with its own timer.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Deadline {
    /// The wait for the document (`file: None`).
    Document,
    /// The wait for the player after its window closed.
    Close,
}

/// What happens once the document is known.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum First {
    /// `on_pick` with this pick at once (the preset).
    Decide(Pick),
    /// The picker.
    Picker,
    /// The app.
    Play,
}

enum Stage {
    /// No document yet.
    Waiting,
    /// No document came; the window says so until it closes.
    NoDocument,
    /// The picker is up for this document.
    Picking(PathBuf),
    /// `ask` is finding out what this document wants; the page is loading.
    Reading(PathBuf),
    /// The question is up: this document runs once it is allowed what it
    /// asks for, which the box records.
    Asking(PathBuf, Box<dyn FnOnce() + Send>),
    /// The player runs.
    Playing,
    /// The app window was closed; the player has until the alarm.
    Closing,
    /// The player failed, or the document asks for something it cannot
    /// have; the window shows why until it closes.
    PlayFailed,
    /// `on_pick` failed; the window shows why, and closing it returns this.
    PickFailed(Error),
    /// The loop has ended.
    Ended,
}

/// `Some`: the loop ends with this result.
pub(crate) type End = Option<Result<i32>>;

pub(crate) struct Machine<F> {
    on_pick: F,
    first: First,
    engines: Vec<Engine>,
    view: Arc<PageView>,
    stage: Stage,
    /// This run's own document, once known.
    own: Option<PathBuf>,
    /// Whether the page has finished loading; scripts run only then.
    loaded: bool,
    /// The script that shows the current state, sent again after a load.
    shown: Option<String>,
    visible: bool,
    effects: Vec<Effect>,
}

impl<F> Machine<F>
where
    F: FnMut(&Path, &Pick) -> Result<bool>,
{
    pub(crate) fn new(
        picker: Option<Vec<Engine>>,
        preset: Option<Pick>,
        on_pick: F,
        view: Arc<PageView>,
    ) -> Self {
        let first = match (preset, &picker) {
            (Some(pick), _) => First::Decide(pick),
            (None, Some(_)) => First::Picker,
            (None, None) => First::Play,
        };
        Self {
            on_pick,
            first,
            engines: picker.unwrap_or_default(),
            view,
            stage: Stage::Waiting,
            own: None,
            loaded: false,
            shown: None,
            visible: false,
            effects: Vec::new(),
        }
    }

    /// The effects since the last call, in order.
    pub(crate) fn effects(&mut self) -> Vec<Effect> {
        mem::take(&mut self.effects)
    }

    /// The loop starts, with the document if it is known.
    pub(crate) fn start(&mut self, file: Option<PathBuf>) -> End {
        match file {
            Some(file) => self.open(file),
            None => {
                self.effects
                    .push(Effect::Alarm(Deadline::Document, DOCUMENT_WAIT));
                None
            }
        }
    }

    /// The OS handed documents over (macOS's `Event::Opened`). While the
    /// run waits, the first is its own; every other document gets a
    /// process of its own.
    pub(crate) fn opened(&mut self, files: Vec<PathBuf>) -> End {
        let mut files = files.into_iter();
        let own = match self.stage {
            Stage::Waiting => files.next(),
            _ => None,
        };
        for file in files {
            if self.own.as_ref() != Some(&file) && own.as_ref() != Some(&file) {
                self.effects.push(Effect::Launch(file));
            }
        }
        own.and_then(|own| self.open(own))
    }

    /// The window's close button.
    pub(crate) fn close(&mut self) -> End {
        match mem::replace(&mut self.stage, Stage::Ended) {
            Stage::NoDocument => Some(Err(Usage(NO_DOCUMENT.into()).into())),
            Stage::Waiting
            | Stage::Picking(_)
            | Stage::Reading(_)
            | Stage::Asking(..)
            | Stage::PlayFailed => Some(Ok(1)),
            Stage::PickFailed(e) => Some(Err(e)),
            Stage::Playing => {
                self.view.push(CLOSE.into());
                self.effects.push(Effect::Hide);
                self.effects
                    .push(Effect::Alarm(Deadline::Close, CLOSE_WAIT));
                self.stage = Stage::Closing;
                None
            }
            stage @ (Stage::Closing | Stage::Ended) => {
                self.stage = stage;
                None
            }
        }
    }

    /// The page started (false) or finished (true) loading.
    pub(crate) fn loaded(&mut self, finished: bool) {
        self.loaded = finished;
        if let (true, Some(script)) = (finished, &self.shown) {
            self.effects.push(Effect::Eval(script.clone()));
        }
    }

    /// A message from the page, already checked to come from it.
    pub(crate) fn ipc(&mut self, text: &str) -> End {
        match (ipc::parse(text), &self.stage) {
            (Ipc::Pick(pick), Stage::Picking(file)) if self.engines.contains(&pick.engine) => {
                let file = file.clone();
                self.decide(file, pick)
            }
            (Ipc::Allow, Stage::Asking(..)) => {
                if let Stage::Asking(file, allow) = mem::replace(&mut self.stage, Stage::Ended) {
                    allow();
                    self.load(&file);
                    self.play(file);
                }
                None
            }
            (Ipc::Cancel, Stage::Picking(_) | Stage::Asking(..)) => self.end(Ok(1)),
            (Ipc::Input(event), Stage::Playing) => {
                self.view.push(event);
                None
            }
            _ => None,
        }
    }

    /// `ask` has answered: the document runs, or its question shows first.
    pub(crate) fn asked(&mut self, result: Result<Option<Ask>>) {
        let file = match &self.stage {
            Stage::Reading(file) => file.clone(),
            _ => return,
        };
        match result {
            Ok(None) => self.play(file),
            Ok(Some(ask)) => {
                self.stage = Stage::Asking(file, ask.allow);
                self.show(script::ask(&ask.file, &ask.lines));
            }
            Err(e) => {
                self.stage = Stage::PlayFailed;
                self.fail(&e);
            }
        }
    }

    /// A tree the player published.
    pub(crate) fn tree(&mut self, text: &str) {
        if let Stage::Playing = self.stage
            && let Some(script) = script::tree(text)
        {
            self.show(script);
        }
    }

    /// The player ended.
    pub(crate) fn played(&mut self, result: Result<i32>) -> End {
        match (result, &self.stage) {
            (Ok(code), Stage::Playing | Stage::Closing) => self.end(Ok(code)),
            (Err(_), Stage::Closing) => self.end(Ok(1)),
            (Err(e), Stage::Playing) => {
                self.stage = Stage::PlayFailed;
                self.fail(&e);
                None
            }
            _ => None,
        }
    }

    /// A deadline's time has passed.
    pub(crate) fn alarm(&mut self, deadline: Deadline) -> End {
        match (deadline, &self.stage) {
            (Deadline::Document, Stage::Waiting) => {
                self.stage = Stage::NoDocument;
                self.reveal();
                self.show(script::error(NO_DOCUMENT));
                None
            }
            (Deadline::Close, Stage::Closing) => self.end(Ok(0)),
            _ => None,
        }
    }

    /// The document is known: the preset's `on_pick`, the picker, or
    /// [`Machine::admit`].
    fn open(&mut self, file: PathBuf) -> End {
        self.own = Some(file.clone());
        match self.first {
            First::Decide(pick) => self.decide(file, pick),
            First::Picker => {
                let script = script::picker(&file, &self.engines);
                self.stage = Stage::Picking(file);
                self.reveal();
                self.show(script);
                None
            }
            First::Play => self.admit(file),
        }
    }

    /// `on_pick` for this pick: the app, the end, or its error shown.
    fn decide(&mut self, file: PathBuf, pick: Pick) -> End {
        match (self.on_pick)(&file, &pick) {
            Ok(true) => self.admit(file),
            Ok(false) => self.end(Ok(0)),
            Err(e) => {
                self.fail(&e);
                self.stage = Stage::PickFailed(e);
                None
            }
        }
    }

    /// The app window for the document, which first finds out what it wants.
    fn admit(&mut self, file: PathBuf) -> End {
        self.load(&file);
        self.effects.push(Effect::Ask(file.clone()));
        self.stage = Stage::Reading(file);
        None
    }

    /// The window as it is before the first tree: the page's "Loading…". A
    /// page that shows the picker or the question is loaded afresh.
    fn load(&mut self, file: &Path) {
        if self.shown.take().is_some() {
            self.loaded = false;
            self.effects.push(Effect::Reload);
        }
        self.effects.push(Effect::Title(script::base_name(file)));
        self.reveal();
    }

    fn play(&mut self, file: PathBuf) {
        self.stage = Stage::Playing;
        self.effects.push(Effect::Play(file));
    }

    /// Shows `error` in place of the app or the picker.
    fn fail(&mut self, error: &Error) {
        self.reveal();
        self.show(script::error(&format!("{error:#}")));
    }

    /// Opens the window, once.
    fn reveal(&mut self) {
        if !self.visible {
            self.visible = true;
            self.effects.push(Effect::Show);
        }
    }

    /// Makes `script` the current state, and runs it if the page is up.
    fn show(&mut self, script: String) {
        if self.loaded {
            self.effects.push(Effect::Eval(script.clone()));
        }
        self.shown = Some(script);
    }

    fn end(&mut self, result: Result<i32>) -> End {
        self.stage = Stage::Ended;
        Some(result)
    }
}

#[cfg(test)]
mod tests {
    use std::cell::RefCell;
    use std::rc::Rc;
    use std::sync::atomic::{AtomicU32, Ordering};

    use gooey_host::View;
    use wasmtime::format_err;

    use super::*;

    const WEB: Pick = Pick {
        engine: Engine::Web,
        always: true,
    };
    const CONSOLE: Pick = Pick {
        engine: Engine::Console,
        always: false,
    };
    const TREE: &str = r#"{"v":0,"rev":1,"root":{"id":"r","role":"text"}}"#;

    type Picks = Rc<RefCell<Vec<(PathBuf, Pick)>>>;
    type OnPick = Box<dyn FnMut(&Path, &Pick) -> Result<bool>>;

    /// A machine whose `on_pick` records its calls and answers `answer`.
    fn machine(
        picker: Option<Vec<Engine>>,
        preset: Option<Pick>,
        answer: impl Fn() -> Result<bool> + 'static,
    ) -> (Machine<OnPick>, Picks, Arc<PageView>) {
        let picks: Picks = Rc::default();
        let seen = picks.clone();
        let view = Arc::new(PageView::new(|_| {}));
        let on_pick: OnPick = Box::new(move |file: &Path, pick: &Pick| {
            seen.borrow_mut().push((file.to_path_buf(), *pick));
            answer()
        });
        let m = Machine::new(picker, preset, on_pick, view.clone());
        (m, picks, view)
    }

    fn both() -> Option<Vec<Engine>> {
        Some(vec![Engine::Console, Engine::Web])
    }

    fn file() -> PathBuf {
        PathBuf::from("/docs/a b/hello.gooey")
    }

    fn evals(effects: &[Effect]) -> Vec<&str> {
        effects
            .iter()
            .filter_map(|e| match e {
                Effect::Eval(s) => Some(s.as_str()),
                _ => None,
            })
            .collect()
    }

    fn usage(end: End) -> Usage {
        let err = end.expect("the loop ends").expect_err("an Err");
        err.downcast_ref::<Usage>().expect("a Usage").clone()
    }

    /// `ask` finds that the document wants nothing.
    fn wants_nothing(m: &mut Machine<OnPick>) {
        m.asked(Ok(None));
    }

    /// The app runs, the page loaded.
    fn playing() -> (Machine<OnPick>, Arc<PageView>) {
        let (mut m, _, view) = machine(None, None, || Ok(true));
        assert!(m.start(Some(file())).is_none());
        wants_nothing(&mut m);
        m.loaded(true);
        m.effects();
        (m, view)
    }

    #[test]
    fn scripts_wait_for_the_load_and_follow_every_load() {
        let (mut m, _, _) = machine(both(), None, || Ok(true));
        assert!(m.start(Some(file())).is_none());
        let picker = script::picker(&file(), &[Engine::Console, Engine::Web]);
        let effects = m.effects();
        assert!(effects.contains(&Effect::Show), "{effects:?}");
        assert!(evals(&effects).is_empty(), "{effects:?}");
        m.loaded(true);
        assert_eq!(m.effects(), [Effect::Eval(picker.clone())]);
        // A reload: nothing while it loads, the state again once it has.
        m.loaded(false);
        assert!(m.effects().is_empty());
        m.loaded(true);
        assert_eq!(m.effects(), [Effect::Eval(picker)]);
    }

    #[test]
    fn the_newest_tree_is_sent_after_a_reload() {
        let (mut m, _) = playing();
        m.tree(TREE);
        let newer = r#"{"v":0,"rev":2,"root":{"id":"r","role":"text"}}"#;
        m.tree(newer);
        let effects = m.effects();
        assert_eq!(
            evals(&effects),
            [script::tree(TREE).unwrap(), script::tree(newer).unwrap()]
        );
        m.loaded(false);
        m.loaded(true);
        assert_eq!(m.effects(), [Effect::Eval(script::tree(newer).unwrap())]);
    }

    #[test]
    fn a_tree_that_is_not_json_is_dropped() {
        let (mut m, _) = playing();
        m.tree("not json");
        assert!(m.effects().is_empty());
    }

    /// The picker gives way to the page's "Loading…" until the first tree.
    #[test]
    fn a_pick_that_opens_the_app_reloads_the_page_until_the_first_tree() {
        let (mut m, _, _) = machine(both(), None, || Ok(true));
        m.start(Some(file()));
        m.loaded(true);
        m.effects();
        m.ipc(r#"{"pick":{"engine":"web","always":true}}"#);
        wants_nothing(&mut m);
        let effects = m.effects();
        assert_eq!(
            effects.iter().filter(|e| **e == Effect::Reload).count(),
            1,
            "{effects:?}"
        );
        // A tree before the fresh page has loaded waits for it.
        m.tree(TREE);
        assert!(evals(&m.effects()).is_empty());
        m.loaded(false);
        m.loaded(true);
        assert_eq!(m.effects(), [Effect::Eval(script::tree(TREE).unwrap())]);
    }

    #[test]
    fn a_preset_or_a_direct_open_does_not_reload() {
        let (mut m, _, _) = machine(both(), Some(WEB), || Ok(true));
        m.start(Some(file()));
        wants_nothing(&mut m);
        assert!(!m.effects().contains(&Effect::Reload));
        let (mut m, _, _) = machine(None, None, || Ok(true));
        m.start(Some(file()));
        wants_nothing(&mut m);
        assert!(!m.effects().contains(&Effect::Reload));
    }

    #[test]
    fn a_pick_calls_on_pick_and_true_opens_the_app() {
        let (mut m, picks, _) = machine(both(), None, || Ok(true));
        m.start(Some(file()));
        m.loaded(true);
        m.effects();
        assert!(
            m.ipc(r#"{"pick":{"engine":"web","always":true}}"#)
                .is_none()
        );
        assert_eq!(*picks.borrow(), [(file(), WEB)]);
        wants_nothing(&mut m);
        let effects = m.effects();
        assert!(effects.contains(&Effect::Play(file())), "{effects:?}");
        assert!(
            effects.contains(&Effect::Title("hello.gooey".into())),
            "{effects:?}"
        );
    }

    #[test]
    fn a_pick_that_launched_a_console_ends_with_0() {
        let (mut m, picks, _) = machine(both(), None, || Ok(false));
        m.start(Some(file()));
        let end = m.ipc(r#"{"pick":{"engine":"console","always":false}}"#);
        assert_eq!(end.unwrap().unwrap(), 0);
        assert_eq!(*picks.borrow(), [(file(), CONSOLE)]);
    }

    #[test]
    fn a_cancel_or_a_closed_picker_is_1() {
        let (mut m, _, _) = machine(both(), None, || Ok(true));
        m.start(Some(file()));
        assert_eq!(m.ipc(r#"{"cancel":{}}"#).unwrap().unwrap(), 1);
        let (mut m, picks, _) = machine(both(), None, || Ok(true));
        m.start(Some(file()));
        assert_eq!(m.close().unwrap().unwrap(), 1);
        assert!(picks.borrow().is_empty());
    }

    #[test]
    fn a_pick_of_an_engine_not_offered_is_ignored() {
        let (mut m, picks, _) = machine(Some(vec![Engine::Web]), None, || Ok(true));
        m.start(Some(file()));
        assert!(
            m.ipc(r#"{"pick":{"engine":"console","always":true}}"#)
                .is_none()
        );
        assert!(picks.borrow().is_empty());
    }

    #[test]
    fn messages_that_do_not_fit_the_stage_are_ignored() {
        // Input while the picker shows.
        let (mut m, _, view) = machine(both(), None, || Ok(true));
        m.start(Some(file()));
        assert!(m.ipc(r#"{"keys":{"text":"a"}}"#).is_none());
        assert!(view.take_input().is_empty());
        // A pick or a cancel while the app runs; a close from the page.
        let (mut m, view) = playing();
        assert!(m.ipc(r#"{"cancel":{}}"#).is_none());
        assert!(
            m.ipc(r#"{"pick":{"engine":"web","always":true}}"#)
                .is_none()
        );
        assert!(m.ipc(r#"{"close":{}}"#).is_none());
        assert!(view.take_input().is_empty());
        assert!(m.effects().is_empty());
        // Anything after an error.
        m.played(Err(format_err!("boom")));
        m.effects();
        assert!(m.ipc(r#"{"keys":{"text":"a"}}"#).is_none());
        assert!(view.take_input().is_empty());
        assert!(m.effects().is_empty());
    }

    #[test]
    fn input_while_the_app_runs_reaches_the_player_in_order() {
        let (mut m, view) = playing();
        m.ipc(r#"{"keys":{"text":"a"}}"#);
        m.ipc(r#"{"click":{"x":1,"y":2}}"#);
        assert_eq!(
            view.take_input(),
            [r#"{"keys":{"text":"a"}}"#, r#"{"click":{"x":1,"y":2}}"#]
        );
    }

    #[test]
    fn a_preset_calls_on_pick_at_once_and_shows_no_window_for_a_console() {
        let (mut m, picks, _) = machine(both(), Some(CONSOLE), || Ok(false));
        assert_eq!(m.start(Some(file())).unwrap().unwrap(), 0);
        assert_eq!(*picks.borrow(), [(file(), CONSOLE)]);
        let effects = m.effects();
        assert!(!effects.contains(&Effect::Show), "{effects:?}");
    }

    #[test]
    fn a_preset_that_opens_the_app_skips_the_picker() {
        let (mut m, picks, _) = machine(both(), Some(WEB), || Ok(true));
        assert!(m.start(Some(file())).is_none());
        m.loaded(true);
        assert_eq!(*picks.borrow(), [(file(), WEB)]);
        wants_nothing(&mut m);
        let effects = m.effects();
        assert!(effects.contains(&Effect::Play(file())), "{effects:?}");
        assert!(effects.contains(&Effect::Show), "{effects:?}");
        assert!(
            !evals(&effects).iter().any(|s| s.contains("picker")),
            "{effects:?}"
        );
    }

    #[test]
    fn an_on_pick_error_is_shown_and_returned_when_the_window_closes() {
        let (mut m, _, _) = machine(both(), Some(WEB), || Err(format_err!("cannot open x")));
        assert!(m.start(Some(file())).is_none());
        m.loaded(true);
        let effects = m.effects();
        assert!(effects.contains(&Effect::Show), "{effects:?}");
        assert_eq!(evals(&effects), [script::error("cannot open x")]);
        assert!(!effects.iter().any(|e| matches!(e, Effect::Play(_))));
        let err = m.close().unwrap().unwrap_err();
        assert_eq!(err.to_string(), "cannot open x");
        // The same after a pick in the picker.
        let (mut m, _, _) = machine(both(), None, || Err(format_err!("no")));
        m.start(Some(file()));
        assert!(
            m.ipc(r#"{"pick":{"engine":"web","always":false}}"#)
                .is_none()
        );
        assert_eq!(m.close().unwrap().unwrap_err().to_string(), "no");
    }

    #[test]
    fn every_play_error_is_shown_and_closing_is_1() {
        // Before the first tree.
        let (mut m, _) = playing();
        assert!(m.played(Err(format_err!("load failed"))).is_none());
        assert_eq!(evals(&m.effects()), [script::error("load failed")]);
        assert_eq!(m.close().unwrap().unwrap(), 1);
        // After it; a reload shows the error again, not the tree.
        let (mut m, _) = playing();
        m.tree(TREE);
        assert!(m.played(Err(format_err!("trap"))).is_none());
        assert_eq!(evals(&m.effects()).last(), Some(&&*script::error("trap")));
        m.loaded(false);
        m.loaded(true);
        assert_eq!(m.effects(), [Effect::Eval(script::error("trap"))]);
        assert_eq!(m.close().unwrap().unwrap(), 1);
    }

    #[test]
    fn the_app_ending_while_its_window_is_open_ends_with_its_code() {
        let (mut m, _) = playing();
        assert_eq!(m.played(Ok(3)).unwrap().unwrap(), 3);
    }

    #[test]
    fn closing_the_app_sends_close_and_waits_for_the_player() {
        let (mut m, view) = playing();
        assert!(m.close().is_none());
        assert_eq!(view.take_input(), [CLOSE]);
        let effects = m.effects();
        assert!(effects.contains(&Effect::Hide), "{effects:?}");
        assert!(
            effects.contains(&Effect::Alarm(Deadline::Close, CLOSE_WAIT)),
            "{effects:?}"
        );
        // A second close, and input, wait too.
        assert!(m.close().is_none());
        assert!(m.ipc(r#"{"keys":{"text":"a"}}"#).is_none());
        assert_eq!(m.played(Ok(5)).unwrap().unwrap(), 5);

        let (mut m, _) = playing();
        m.close();
        assert_eq!(m.played(Err(format_err!("x"))).unwrap().unwrap(), 1);

        let (mut m, _) = playing();
        m.close();
        assert_eq!(m.alarm(Deadline::Close).unwrap().unwrap(), 0);
    }

    #[test]
    fn a_late_or_foreign_alarm_is_ignored() {
        let (mut m, _) = playing();
        assert!(m.alarm(Deadline::Close).is_none());
        assert!(m.alarm(Deadline::Document).is_none());
    }

    #[test]
    fn no_document_in_time_is_shown_and_usage_on_close() {
        let (mut m, picks, _) = machine(both(), None, || Ok(true));
        assert!(m.start(None).is_none());
        let effects = m.effects();
        assert_eq!(
            effects,
            [Effect::Alarm(Deadline::Document, DOCUMENT_WAIT)],
            "no window yet"
        );
        m.loaded(true);
        assert!(m.alarm(Deadline::Document).is_none());
        let effects = m.effects();
        assert!(effects.contains(&Effect::Show), "{effects:?}");
        assert_eq!(evals(&effects), [script::error(NO_DOCUMENT)]);
        // A document now is not this run's: it gets a process of its own.
        assert!(m.opened(vec![file()]).is_none());
        assert_eq!(m.effects(), [Effect::Launch(file())]);
        assert_eq!(usage(m.close()).0, NO_DOCUMENT);
        assert!(picks.borrow().is_empty());
    }

    #[test]
    fn the_first_document_is_the_run_s_own_and_the_others_get_processes() {
        let other = PathBuf::from("/docs/other.gooey");
        let third = PathBuf::from("/docs/third.gooey");
        let (mut m, _, _) = machine(both(), None, || Ok(true));
        m.start(None);
        m.effects();
        m.loaded(true);
        assert!(m.opened(vec![file(), other.clone()]).is_none());
        let effects = m.effects();
        assert!(effects.contains(&Effect::Launch(other)), "{effects:?}");
        assert!(!effects.contains(&Effect::Launch(file())), "{effects:?}");
        assert!(effects.contains(&Effect::Eval(script::picker(
            &file(),
            &[Engine::Console, Engine::Web]
        ))));
        // The deadline no longer applies.
        assert!(m.alarm(Deadline::Document).is_none());
        // Later documents, in any stage; the run's own is not started again.
        m.opened(vec![third.clone(), file()]);
        assert_eq!(m.effects(), [Effect::Launch(third)]);
    }

    #[test]
    fn other_documents_get_processes_while_the_app_runs() {
        let (mut m, _) = playing();
        let other = PathBuf::from("/docs/other.gooey");
        m.opened(vec![other.clone(), file()]);
        assert_eq!(m.effects(), [Effect::Launch(other)]);
    }

    #[test]
    fn a_preset_waits_for_the_document_with_no_window() {
        let (mut m, picks, _) = machine(both(), Some(CONSOLE), || Ok(false));
        assert!(m.start(None).is_none());
        assert!(!m.effects().contains(&Effect::Show));
        assert_eq!(m.opened(vec![file()]).unwrap().unwrap(), 0);
        assert_eq!(*picks.borrow(), [(file(), CONSOLE)]);
        assert!(!m.effects().contains(&Effect::Show));
    }

    /// What a document wants, and how often it was allowed it.
    fn two_wants() -> (Ask, Arc<AtomicU32>) {
        let allowed: Arc<AtomicU32> = Arc::default();
        let count = allowed.clone();
        let ask = Ask {
            file: "hello.gooey".into(),
            lines: vec!["read this".into(), "run that".into()],
            allow: Box::new(move || {
                count.fetch_add(1, Ordering::SeqCst);
            }),
        };
        (ask, allowed)
    }

    /// The question of a document that wants two things is up.
    fn asking() -> (Machine<OnPick>, Arc<AtomicU32>) {
        let (mut m, _, _) = machine(None, None, || Ok(true));
        m.loaded(true);
        assert!(m.start(Some(file())).is_none());
        let (ask, allowed) = two_wants();
        m.asked(Ok(Some(ask)));
        (m, allowed)
    }

    const ALLOW: &str = r#"{"allow":{}}"#;

    #[test]
    fn a_document_that_wants_something_runs_once_it_is_allowed() {
        let (mut m, allowed) = asking();
        let question = script::ask("hello.gooey", &["read this".into(), "run that".into()]);
        let effects = m.effects();
        assert_eq!(evals(&effects), [question]);
        assert!(effects.contains(&Effect::Show), "{effects:?}");
        assert!(!effects.contains(&Effect::Play(file())), "{effects:?}");
        assert_eq!(allowed.load(Ordering::SeqCst), 0);
        assert!(m.ipc(ALLOW).is_none());
        assert_eq!(allowed.load(Ordering::SeqCst), 1);
        let effects = m.effects();
        assert!(effects.contains(&Effect::Reload), "{effects:?}");
        assert!(effects.contains(&Effect::Play(file())), "{effects:?}");
        // The app's page cannot answer again.
        assert!(m.ipc(ALLOW).is_none());
        assert_eq!(allowed.load(Ordering::SeqCst), 1);
    }

    #[test]
    fn a_no_or_a_closed_question_runs_nothing_and_is_1() {
        for close in [false, true] {
            let (mut m, allowed) = asking();
            // Not an answer to this question.
            assert!(m.ipc(r#"{"pick":{"engine":"web"}}"#).is_none());
            assert!(m.ipc(r#"{"keys":{"text":"y"}}"#).is_none());
            let end = if close {
                m.close()
            } else {
                m.ipc(r#"{"cancel":{}}"#)
            };
            assert_eq!(end.expect("the loop ends").unwrap(), 1);
            assert!(!m.effects().contains(&Effect::Play(file())));
            assert_eq!(allowed.load(Ordering::SeqCst), 0);
        }
    }

    /// Finding out what a document wants takes a run of the player, so the
    /// loop goes on meanwhile: the window is up, nothing of the document
    /// has started, and a close ends the run.
    #[test]
    fn the_loop_goes_on_while_the_document_is_read() {
        let (mut m, picks, view) = machine(both(), None, || Ok(true));
        m.loaded(true);
        m.start(Some(file()));
        m.effects();
        m.ipc(r#"{"pick":{"engine":"web","always":false}}"#);
        let effects = m.effects();
        assert!(effects.contains(&Effect::Ask(file())), "{effects:?}");
        assert!(effects.contains(&Effect::Reload), "{effects:?}");
        assert!(!effects.contains(&Effect::Play(file())), "{effects:?}");
        // The picker's page may still answer; there is nothing to allow.
        m.ipc(r#"{"pick":{"engine":"web","always":false}}"#);
        assert!(m.ipc(r#"{"cancel":{}}"#).is_none());
        assert!(m.ipc(ALLOW).is_none());
        assert!(m.ipc(r#"{"keys":{"text":"a"}}"#).is_none());
        assert!(m.effects().is_empty() && view.take_input().is_empty());
        assert_eq!(picks.borrow().len(), 1);
        // The question waits for the fresh page.
        let (ask, allowed) = two_wants();
        m.asked(Ok(Some(ask)));
        assert!(m.effects().is_empty());
        m.loaded(true);
        assert_eq!(evals(&m.effects()).len(), 1);
        m.ipc(ALLOW);
        assert_eq!(allowed.load(Ordering::SeqCst), 1);
        assert!(m.effects().contains(&Effect::Play(file())));

        let (mut m, _, _) = machine(None, None, || Ok(true));
        m.start(Some(file()));
        assert_eq!(m.close().expect("the loop ends").unwrap(), 1);
        m.effects();
        // An answer after the close starts nothing.
        m.asked(Ok(None));
        assert!(m.effects().is_empty());
    }

    #[test]
    fn a_document_that_asks_for_the_impossible_shows_why() {
        let (mut m, _, _) = machine(None, None, || Ok(true));
        m.loaded(true);
        assert!(m.start(Some(file())).is_none());
        m.asked(Err(format_err!("no such folder")));
        let effects = m.effects();
        assert_eq!(evals(&effects), [script::error("no such folder")]);
        assert!(!effects.contains(&Effect::Play(file())), "{effects:?}");
        assert_eq!(m.close().expect("the loop ends").unwrap(), 1);
    }
}
