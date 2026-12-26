//! Event calls: a pack's function run from a click, which may wait for a
//! file, a server or a program (packs spec §7.5). Each runs on a thread of
//! its own, so the page goes on, and its answer is taken later.

use std::collections::BTreeMap;
use std::sync::mpsc::{self, Receiver, Sender};
use std::time::{Duration, Instant};

/// Room for `PackLimits::chain` packs that call each other, each with
/// wasmtime's 512 KiB for its own code and the host's calls between. A
/// thread that runs out of stack ends the program.
pub(crate) const STACK: usize = 8 << 20;

/// The calls that are running, and the answers not taken yet. `T` is an
/// answer.
pub(crate) struct Events<T> {
    /// The next call's number.
    next: u64,
    running: BTreeMap<u64, Running>,
    send: Sender<(u64, T)>,
    receive: Receiver<(u64, T)>,
}

struct Running {
    id: String,
    /// What to say of it when it is answered.
    request: String,
    /// When it has run too long, whatever its thread is stuck in.
    due: Instant,
    /// It was answered at `due`. Its thread has not ended, so it still
    /// counts as running.
    given_up: bool,
}

/// One call's end.
pub(crate) struct Done<T> {
    pub call: u64,
    pub id: String,
    pub request: String,
    /// `None` when it did not answer in its time.
    pub answer: Option<T>,
}

impl<T: Send + 'static> Events<T> {
    pub fn new() -> Events<T> {
        let (send, receive) = mpsc::channel();
        Events {
            next: 1,
            running: BTreeMap::new(),
            send,
            receive,
        }
    }

    /// How many of `id`'s calls have a thread.
    pub fn running(&self, id: &str) -> usize {
        self.running.values().filter(|r| r.id == id).count()
    }

    /// Runs `work` on a thread of its own and returns the call's number.
    pub fn start(
        &mut self,
        id: String,
        request: String,
        time: Duration,
        work: impl FnOnce() -> T + Send + 'static,
    ) -> std::io::Result<u64> {
        let call = self.next;
        let send = self.send.clone();
        std::thread::Builder::new()
            .name("gooey-pack-event".into())
            .stack_size(STACK)
            .spawn(move || {
                let answer = work();
                // No one is left to take it when the host is gone.
                let _ = send.send((call, answer));
            })?;
        self.next += 1;
        self.running.insert(
            call,
            Running {
                id,
                request,
                due: Instant::now() + time,
                given_up: false,
            },
        );
        Ok(call)
    }

    /// The calls that ended since it was last asked. It does not wait.
    pub fn finished(&mut self) -> Vec<Done<T>> {
        let mut done = Vec::new();
        while let Ok((call, answer)) = self.receive.try_recv() {
            if let Some(r) = self.running.remove(&call)
                && !r.given_up
            {
                done.push(Done {
                    call,
                    id: r.id,
                    request: r.request,
                    answer: Some(answer),
                });
            }
        }
        let now = Instant::now();
        for (call, r) in &mut self.running {
            if !r.given_up && now >= r.due {
                r.given_up = true;
                done.push(Done {
                    call: *call,
                    id: r.id.clone(),
                    request: std::mem::take(&mut r.request),
                    answer: None,
                });
            }
        }
        done
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn wait(events: &mut Events<u8>) -> Vec<Done<u8>> {
        for _ in 0..500 {
            let done = events.finished();
            if !done.is_empty() {
                return done;
            }
            std::thread::sleep(Duration::from_millis(10));
        }
        panic!("no call ended");
    }

    #[test]
    fn a_call_is_answered_once_whatever_its_order() {
        let mut events = Events::new();
        let (go, gone) = mpsc::channel::<()>();
        let day = Duration::from_secs(86_400);
        let slow = events.start("a".into(), "slow".into(), day, move || {
            gone.recv().unwrap();
            1
        });
        let quick = events.start("a".into(), "quick".into(), day, || 2);
        let done = wait(&mut events);
        assert_eq!((done[0].call, done[0].answer), (quick.unwrap(), Some(2)));
        assert_eq!(done[0].request, "quick");
        assert_eq!((events.running("a"), events.running("b")), (1, 0));
        go.send(()).unwrap();
        let done = wait(&mut events);
        assert_eq!((done[0].call, done[0].answer), (slow.unwrap(), Some(1)));
        assert!(events.finished().is_empty());
        assert_eq!(events.running("a"), 0);
    }

    /// A call stuck past its time is answered then, once, and holds its
    /// place until its thread ends.
    #[test]
    fn a_call_past_its_time_is_given_up() {
        let mut events = Events::new();
        let (go, gone) = mpsc::channel::<()>();
        let work = move || {
            gone.recv().unwrap();
            1
        };
        let call = events.start("a".into(), "stuck".into(), Duration::ZERO, work);
        let done = wait(&mut events);
        assert_eq!((done[0].call, done[0].answer), (call.unwrap(), None));
        assert!(events.finished().is_empty());
        assert_eq!(events.running("a"), 1);
        go.send(()).unwrap();
        while events.running("a") == 1 {
            assert!(events.finished().is_empty(), "answered twice");
        }
    }
}
