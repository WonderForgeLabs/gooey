//! The `View` the player gets: its trees go to the page, and the page's
//! input events wait in a queue until the player takes them.

use std::collections::VecDeque;
use std::sync::{Mutex, PoisonError};

use gooey_host::View;
use serde_json::Value;

/// How many events wait before a pointer move takes the place of the move
/// just before it. The player takes the queue about 33 times a second, so
/// a healthy app sees every move. One that is stuck gets the pointer's
/// last place, not a backlog that holds up the keys and clicks behind it.
const MOVES_KEPT: usize = 32;

/// The window's side of `gooey:host/view`.
pub(crate) struct PageView {
    input: Mutex<VecDeque<String>>,
    publish: Box<dyn Fn(String) + Send + Sync>,
}

impl PageView {
    /// `publish` takes each tree the player publishes, on the player's
    /// thread.
    pub(crate) fn new(publish: impl Fn(String) + Send + Sync + 'static) -> Self {
        Self {
            input: Mutex::new(VecDeque::new()),
            publish: Box::new(publish),
        }
    }

    /// Queues an input event for the player. Past [`MOVES_KEPT`] a move
    /// replaces a move that is the last in the queue, when both have the
    /// same button and modifiers. Nothing else is ever dropped.
    pub(crate) fn push(&self, event: String) {
        let mut input = self.input.lock().unwrap_or_else(PoisonError::into_inner);
        if input.len() >= MOVES_KEPT
            && let Some(last) = input.back_mut()
            && let Some(kind) = move_kind(&event)
            && move_kind(last) == Some(kind)
        {
            *last = event;
            return;
        }
        input.push_back(event);
    }
}

/// A `mouse` move without its place: its button and modifiers. `None` for
/// any other event.
fn move_kind(event: &str) -> Option<Value> {
    let mut event: Value = serde_json::from_str(event).ok()?;
    let mouse = event.get_mut("mouse")?.as_object_mut()?;
    if mouse.get("kind")? != "move" {
        return None;
    }
    mouse.remove("x");
    mouse.remove("y");
    Some(event)
}

impl View for PageView {
    fn publish(&self, tree: String) {
        (self.publish)(tree);
    }

    fn take_input(&self) -> Vec<String> {
        self.input
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .drain(..)
            .collect()
    }
}

#[cfg(test)]
mod tests {
    use std::sync::Arc;

    use super::*;

    #[test]
    fn input_queue_drains_in_order() {
        let view = PageView::new(|_| {});
        assert!(view.take_input().is_empty());
        view.push(r#"{"keys":{"text":"a"}}"#.into());
        view.push(r#"{"click":{"x":1,"y":2}}"#.into());
        view.push(r#"{"close":{}}"#.into());
        assert_eq!(
            view.take_input(),
            [
                r#"{"keys":{"text":"a"}}"#,
                r#"{"click":{"x":1,"y":2}}"#,
                r#"{"close":{}}"#
            ]
        );
        assert!(view.take_input().is_empty());
        view.push(r#"{"keys":{"text":"b"}}"#.into());
        assert_eq!(view.take_input(), [r#"{"keys":{"text":"b"}}"#]);
    }

    fn moved(x: usize, rest: &str) -> String {
        format!(r#"{{"mouse":{{"kind":"move","x":{x},"y":1{rest}}}}}"#)
    }

    /// A stuck player gets the pointer's last place; what the user did
    /// besides moving it is all there, in order.
    #[test]
    fn moves_do_not_pile_up() {
        let view = PageView::new(|_| {});
        for x in 0..1000 {
            view.push(moved(x, ""));
        }
        view.push(r#"{"keys":{"text":"a"}}"#.into());
        for x in 0..1000 {
            view.push(moved(x, r#","button":"left""#));
        }
        view.push(moved(5, ""));
        view.push(r#"{"click":{"x":1,"y":2}}"#.into());
        let got = view.take_input();
        assert_eq!(got.len(), MOVES_KEPT + 4);
        assert_eq!(
            got[MOVES_KEPT - 1..],
            [
                moved(999, ""),
                r#"{"keys":{"text":"a"}}"#.into(),
                moved(999, r#","button":"left""#),
                moved(5, ""),
                r#"{"click":{"x":1,"y":2}}"#.into(),
            ]
        );
    }

    /// A player that keeps up sees every move.
    #[test]
    fn a_short_queue_keeps_every_move() {
        let view = PageView::new(|_| {});
        let moves: Vec<String> = (0..MOVES_KEPT).map(|x| moved(x, "")).collect();
        for m in &moves {
            view.push(m.clone());
        }
        assert_eq!(view.take_input(), moves);
    }

    #[test]
    fn publish_hands_on_each_tree() {
        let seen = Arc::new(Mutex::new(Vec::new()));
        let sink = seen.clone();
        let view: Arc<dyn View> = Arc::new(PageView::new(move |tree| {
            sink.lock().unwrap().push(tree);
        }));
        view.publish(r#"{"rev":1}"#.into());
        view.publish(r#"{"rev":2}"#.into());
        assert_eq!(*seen.lock().unwrap(), [r#"{"rev":1}"#, r#"{"rev":2}"#]);
    }
}
