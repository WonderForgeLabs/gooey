//! The `View` the player gets: its trees go to the page, and the page's
//! input events wait in a queue until the player takes them.

use std::collections::VecDeque;
use std::sync::{Mutex, PoisonError};

use gooey_host::View;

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

    /// Queues an input event for the player.
    pub(crate) fn push(&self, event: String) {
        self.input
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .push_back(event);
    }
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
