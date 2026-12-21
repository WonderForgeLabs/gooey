//! A terminal reader the host can pause.
//!
//! Wasmtime's own stdin keeps a read pending on a helper thread. While a
//! child process has the terminal, that read would take the child's
//! keystrokes. This reader waits with `poll` and reads only what is ready,
//! and only while it is not paused, so pausing it leaves the terminal to
//! the child.

use std::io;
use std::pin::Pin;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::task::{Context, Poll};
use std::time::Duration;

use tokio::io::{AsyncRead, ReadBuf};
use tokio::sync::mpsc;
use wasmtime_wasi::cli::AsyncStdinStream;

/// How long the reader waits for input before it checks the pause flag.
const POLL_MS: libc::c_int = 20;

/// Pauses and resumes the reader started by [`start`].
#[derive(Clone)]
pub struct Input {
    paused: Arc<AtomicBool>,
}

impl Input {
    pub fn pause(&self) {
        self.paused.store(true, Ordering::SeqCst);
    }

    pub fn resume(&self) {
        self.paused.store(false, Ordering::SeqCst);
    }
}

/// Starts reading this process's stdin on a thread and returns its
/// control and the stream to give the module.
pub fn start() -> (Input, AsyncStdinStream) {
    let paused = Arc::new(AtomicBool::new(false));
    let (tx, rx) = mpsc::channel::<Vec<u8>>(64);
    let flag = paused.clone();
    std::thread::spawn(move || read_loop(&flag, &tx));
    let stream = AsyncStdinStream::new(ChannelReader {
        rx,
        pending: Vec::new(),
        pos: 0,
    });
    (Input { paused }, stream)
}

fn read_loop(paused: &AtomicBool, tx: &mpsc::Sender<Vec<u8>>) {
    let mut buf = [0u8; 4096];
    loop {
        if paused.load(Ordering::SeqCst) {
            std::thread::sleep(Duration::from_millis(POLL_MS as u64));
            continue;
        }
        let mut pfd = libc::pollfd {
            fd: libc::STDIN_FILENO,
            events: libc::POLLIN,
            revents: 0,
        };
        // SAFETY: one valid pollfd, count 1.
        let n = unsafe { libc::poll(&mut pfd, 1, POLL_MS) };
        if n < 0 {
            if io::Error::last_os_error().kind() == io::ErrorKind::Interrupted {
                continue;
            }
            return;
        }
        if n == 0 || paused.load(Ordering::SeqCst) {
            continue;
        }
        // SAFETY: buf is valid for buf.len() bytes.
        let r = unsafe { libc::read(libc::STDIN_FILENO, buf.as_mut_ptr().cast(), buf.len()) };
        if r <= 0 {
            return; // end of input or an error: the module reads end of file
        }
        if tx.blocking_send(buf[..r as usize].to_vec()).is_err() {
            return;
        }
    }
}

/// The channel's chunks as one byte stream; the end of the channel is the
/// end of the stream.
struct ChannelReader {
    rx: mpsc::Receiver<Vec<u8>>,
    pending: Vec<u8>,
    pos: usize,
}

impl AsyncRead for ChannelReader {
    fn poll_read(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        out: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        if self.pos == self.pending.len() {
            match self.rx.poll_recv(cx) {
                Poll::Ready(Some(chunk)) => {
                    self.pending = chunk;
                    self.pos = 0;
                }
                Poll::Ready(None) => return Poll::Ready(Ok(())),
                Poll::Pending => return Poll::Pending,
            }
        }
        let n = out.remaining().min(self.pending.len() - self.pos);
        let start = self.pos;
        out.put_slice(&self.pending[start..start + n]);
        self.pos += n;
        Poll::Ready(Ok(()))
    }
}
