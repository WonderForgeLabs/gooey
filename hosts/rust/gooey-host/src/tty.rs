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
    std::thread::spawn(move || read_loop(&flag, &tx, wait_stdin, read_stdin));
    let stream = AsyncStdinStream::new(ChannelReader {
        rx,
        pending: Vec::new(),
        pos: 0,
    });
    (Input { paused }, stream)
}

/// Waits at most [`POLL_MS`] for stdin to have input; `Ok(false)` when
/// the time ran out.
fn wait_stdin() -> io::Result<bool> {
    let mut pfd = libc::pollfd {
        fd: libc::STDIN_FILENO,
        events: libc::POLLIN,
        revents: 0,
    };
    // SAFETY: one valid pollfd, count 1.
    match unsafe { libc::poll(&mut pfd, 1, POLL_MS) } {
        n if n < 0 => Err(io::Error::last_os_error()),
        n => Ok(n > 0),
    }
}

/// One `read` of stdin into `buf`.
fn read_stdin(buf: &mut [u8]) -> io::Result<usize> {
    // SAFETY: buf is valid for buf.len() bytes.
    let r = unsafe { libc::read(libc::STDIN_FILENO, buf.as_mut_ptr().cast(), buf.len()) };
    if r < 0 {
        Err(io::Error::last_os_error())
    } else {
        Ok(r as usize)
    }
}

/// Sends what `read` gives to `tx` while not paused, after `wait` says
/// input is ready.
fn read_loop(
    paused: &AtomicBool,
    tx: &mpsc::Sender<Vec<u8>>,
    mut wait: impl FnMut() -> io::Result<bool>,
    mut read: impl FnMut(&mut [u8]) -> io::Result<usize>,
) {
    let mut buf = [0u8; 4096];
    loop {
        if paused.load(Ordering::SeqCst) {
            std::thread::sleep(Duration::from_millis(POLL_MS as u64));
            continue;
        }
        match wait() {
            Ok(true) => {}
            Ok(false) => continue,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(_) => return,
        }
        if paused.load(Ordering::SeqCst) {
            continue;
        }
        // EINTR: a signal came first. EAGAIN: a child left the terminal
        // non-blocking and the input is gone; `wait` blocks until more.
        let n = match read(&mut buf) {
            Ok(0) => return, // the module reads end of file
            Ok(n) => n,
            Err(e)
                if matches!(
                    e.kind(),
                    io::ErrorKind::Interrupted | io::ErrorKind::WouldBlock
                ) =>
            {
                continue;
            }
            Err(_) => return,
        };
        if tx.blocking_send(buf[..n].to_vec()).is_err() {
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

#[cfg(test)]
mod tests {
    use super::*;

    /// A read interrupted by a signal (`EINTR`), or one on a descriptor a
    /// child left non-blocking that finds nothing (`EAGAIN`), is tried
    /// again: only a read of 0 bytes, or another error, ends the input.
    #[test]
    fn a_transient_read_error_does_not_end_the_input() {
        let paused = AtomicBool::new(false);
        let (tx, mut rx) = mpsc::channel(8);
        let mut reads = vec![
            Err::<Vec<u8>, io::Error>(io::ErrorKind::Interrupted.into()),
            Err(io::ErrorKind::WouldBlock.into()),
            Ok(b"ab".to_vec()),
            Ok(Vec::new()),
        ]
        .into_iter();
        read_loop(
            &paused,
            &tx,
            || Ok(true),
            |buf| {
                let chunk: Vec<u8> = reads.next().expect("read after the end of input")?;
                buf[..chunk.len()].copy_from_slice(&chunk);
                Ok(chunk.len())
            },
        );
        drop(tx);
        let mut got = Vec::new();
        while let Ok(chunk) = rx.try_recv() {
            got.push(chunk);
        }
        assert_eq!(got, vec![b"ab".to_vec()]);
    }
}
