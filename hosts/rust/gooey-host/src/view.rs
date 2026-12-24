//! `gooey:host/view` (`hosts/wit/world.wit`): a view of the running app
//! other than its own console, such as the Web engine's window. The
//! player publishes its tree to the view and takes the view's input
//! events from it, both as `gooey.view.v0` JSON
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surface 2).

use std::sync::Arc;

use crate::player::gooey::host::view::Host;

/// A view of the running app: the host side of `gooey:host/view`.
pub trait View: Send + Sync {
    /// Takes a `gooey.view.v0` tree message.
    fn publish(&self, tree: String);
    /// The input events that arrived since the last call, oldest first.
    /// Never blocks.
    fn take_input(&self) -> Vec<String>;
}

/// The state `gooey:host/view` needs.
pub struct ViewHost {
    /// `Some` attaches a view. `None` is a console run: `attached` is
    /// false, `publish` does nothing and `take-input` returns no events.
    pub view: Option<Arc<dyn View>>,
}

impl Host for ViewHost {
    fn attached(&mut self) -> bool {
        self.view.is_some()
    }

    fn publish(&mut self, tree: String) {
        if let Some(view) = &self.view {
            view.publish(tree);
        }
    }

    fn take_input(&mut self) -> Vec<String> {
        match &self.view {
            Some(view) => view.take_input(),
            None => Vec::new(),
        }
    }
}

#[cfg(test)]
mod tests {
    use std::collections::VecDeque;
    use std::sync::Mutex;

    use super::*;

    /// A view that records what is published and hands out queued input.
    #[derive(Default)]
    struct Queue {
        published: Mutex<Vec<String>>,
        input: Mutex<VecDeque<String>>,
    }

    impl View for Queue {
        fn publish(&self, tree: String) {
            self.published.lock().unwrap().push(tree);
        }
        fn take_input(&self) -> Vec<String> {
            self.input.lock().unwrap().drain(..).collect()
        }
    }

    #[test]
    fn take_input_drains_in_order() {
        let queue = Arc::new(Queue::default());
        let mut host = ViewHost {
            view: Some(queue.clone()),
        };
        assert!(host.attached());
        queue
            .input
            .lock()
            .unwrap()
            .extend([r#"{"keys":{"text":"a"}}"#.into(), r#"{"close":{}}"#.into()]);
        assert_eq!(
            host.take_input(),
            [r#"{"keys":{"text":"a"}}"#, r#"{"close":{}}"#]
        );
        assert!(host.take_input().is_empty(), "a second call drains nothing");
        host.publish(r#"{"v":0}"#.into());
        assert_eq!(*queue.published.lock().unwrap(), [r#"{"v":0}"#]);
    }

    #[test]
    fn no_view_is_detached_and_empty() {
        let mut host = ViewHost { view: None };
        assert!(!host.attached());
        host.publish(r#"{"v":0}"#.into());
        assert!(host.take_input().is_empty());
    }
}
