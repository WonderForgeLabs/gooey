//! A test registry server for the pack registry's tests
//! (`docs/specs/2026-12-22-gooey-pack-registry.md`): fixed routes over
//! HTTP/1.1 on a local port, std and sha2 only, so `gooey`'s tests can
//! include this file too.
//!
//! Each connection gets its own thread and one reply, sent with
//! `Connection: close`. A path no route names is 404. Dropping the
//! [`TestRegistry`] stops the accept loop and closes the listener, so a
//! test may start another on the same address.

use std::io::{BufRead, BufReader, Read, Write};
use std::net::{SocketAddr, TcpListener, TcpStream};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread::{self, JoinHandle};
use std::time::Duration;

use sha2::{Digest, Sha256};

/// What a route answers.
#[derive(Clone, Debug)]
pub struct Reply {
    pub status: u16,
    /// Sent as given, after the status line. A `Content-Length` here
    /// replaces the one the server would write.
    pub headers: Vec<(String, String)>,
    pub body: Vec<u8>,
    /// How long the server waits before the status line.
    pub delay: Duration,
    /// Send the body with `Transfer-Encoding: chunked`, with no
    /// `Content-Length`.
    pub chunked: bool,
    /// Send only this many bytes of the body, then close.
    pub cut_after: Option<usize>,
    /// What the server answers instead when the request's `Authorization`
    /// is exactly the first member.
    pub authorized: Option<(String, Box<Reply>)>,
}

impl Reply {
    /// 200 with `body` and its `Content-Length`.
    pub fn ok(body: impl Into<Vec<u8>>) -> Reply {
        Reply {
            status: 200,
            headers: Vec::new(),
            body: body.into(),
            delay: Duration::ZERO,
            chunked: false,
            cut_after: None,
            authorized: None,
        }
    }

    /// `code` with an empty body.
    pub fn status(code: u16) -> Reply {
        Reply {
            status: code,
            ..Reply::ok(Vec::new())
        }
    }

    /// 307 to `location`.
    pub fn redirect(location: &str) -> Reply {
        Reply::status(307).header("Location", location)
    }

    pub fn header(mut self, name: &str, value: &str) -> Reply {
        self.headers.push((name.to_string(), value.to_string()));
        self
    }

    /// Waits `delay` before the status line.
    pub fn delayed(mut self, delay: Duration) -> Reply {
        self.delay = delay;
        self
    }

    /// No `Content-Length`: the body goes out chunked.
    pub fn chunked(mut self) -> Reply {
        self.chunked = true;
        self
    }

    /// The whole body's `Content-Length`, then `n` bytes of it, then the
    /// connection closes.
    pub fn cut_after(mut self, n: usize) -> Reply {
        self.cut_after = Some(n);
        self
    }

    /// Answers `reply` instead to a request that carries exactly this
    /// `Authorization`.
    pub fn authorized(mut self, authorization: &str, reply: Reply) -> Reply {
        self.authorized = Some((authorization.to_string(), Box::new(reply)));
        self
    }
}

/// One request the server read.
#[derive(Clone, Debug)]
pub struct Seen {
    pub method: String,
    /// The request target as sent.
    pub path: String,
    /// Each header, its name lowercased.
    pub headers: Vec<(String, String)>,
}

/// The running server.
pub struct TestRegistry {
    addr: SocketAddr,
    seen: Arc<Mutex<Vec<Seen>>>,
    stop: Arc<AtomicBool>,
    accept: Option<JoinHandle<()>>,
}

impl TestRegistry {
    /// Serves `routes` on `127.0.0.1` at a free port.
    pub fn start(routes: Vec<(String, Reply)>) -> TestRegistry {
        TestRegistry::start_on("127.0.0.1:0", routes).expect("starting the test registry")
    }

    /// Serves `routes` on `addr`. A route's path is the whole request
    /// target; the first route with it answers. An address that is not
    /// loopback is an `InvalidInput` error, so no test serves the network.
    pub fn start_on(addr: &str, routes: Vec<(String, Reply)>) -> std::io::Result<TestRegistry> {
        let listener = TcpListener::bind(addr)?;
        let addr = listener.local_addr()?;
        if !addr.ip().is_loopback() {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidInput,
                format!("the test registry listens on loopback only, not {addr}"),
            ));
        }
        listener.set_nonblocking(true)?;
        let seen = Arc::new(Mutex::new(Vec::new()));
        let stop = Arc::new(AtomicBool::new(false));
        let routes = Arc::new(routes);
        let accept = {
            let (seen, stop) = (seen.clone(), stop.clone());
            thread::spawn(move || accept_loop(listener, routes, seen, stop))
        };
        Ok(TestRegistry {
            addr,
            seen,
            stop,
            accept: Some(accept),
        })
    }

    pub fn port(&self) -> u16 {
        self.addr.port()
    }

    /// Every request read so far, in the order they were read.
    pub fn seen(&self) -> Vec<Seen> {
        self.seen.lock().unwrap().clone()
    }
}

impl Drop for TestRegistry {
    fn drop(&mut self) {
        self.stop.store(true, Ordering::SeqCst);
        if let Some(accept) = self.accept.take() {
            let _ = accept.join();
        }
    }
}

fn accept_loop(
    listener: TcpListener,
    routes: Arc<Vec<(String, Reply)>>,
    seen: Arc<Mutex<Vec<Seen>>>,
    stop: Arc<AtomicBool>,
) {
    while !stop.load(Ordering::SeqCst) {
        match listener.accept() {
            Ok((stream, _)) => {
                let (routes, seen) = (routes.clone(), seen.clone());
                thread::spawn(move || serve(stream, &routes, &seen));
            }
            Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => {
                thread::sleep(Duration::from_millis(5));
            }
            Err(_) => thread::sleep(Duration::from_millis(5)),
        }
    }
}

fn serve(stream: TcpStream, routes: &[(String, Reply)], seen: &Mutex<Vec<Seen>>) {
    // The accepted socket inherits the listener's non-blocking mode on
    // some platforms.
    let _ = stream.set_nonblocking(false);
    let _ = stream.set_read_timeout(Some(Duration::from_secs(10)));
    let Some(request) = read_request(&stream) else {
        return;
    };
    let not_found = Reply::status(404);
    let reply = routes
        .iter()
        .find(|(path, _)| *path == request.path)
        .map_or(&not_found, |(_, reply)| reply);
    let reply = match &reply.authorized {
        Some((want, instead))
            if request
                .headers
                .iter()
                .any(|(name, value)| name == "authorization" && value == want) =>
        {
            instead
        }
        _ => reply,
    };
    let head = request.method == "HEAD";
    seen.lock().unwrap().push(request);
    if !reply.delay.is_zero() {
        thread::sleep(reply.delay);
    }
    let _ = write_reply(&stream, reply, head);
    let _ = stream.shutdown(std::net::Shutdown::Both);
}

/// The request line and headers; a body, if the request declares one, is
/// read and dropped.
fn read_request(stream: &TcpStream) -> Option<Seen> {
    let mut reader = BufReader::new(stream);
    let mut line = String::new();
    reader.read_line(&mut line).ok()?;
    let mut parts = line.split_whitespace();
    let method = parts.next()?.to_string();
    let path = parts.next()?.to_string();
    let mut headers = Vec::new();
    loop {
        line.clear();
        if reader.read_line(&mut line).ok()? == 0 {
            return None;
        }
        let header = line.trim_end_matches(['\r', '\n']);
        if header.is_empty() {
            break;
        }
        let (name, value) = header.split_once(':')?;
        headers.push((name.trim().to_ascii_lowercase(), value.trim().to_string()));
    }
    let length = headers
        .iter()
        .find(|(name, _)| name == "content-length")
        .and_then(|(_, value)| value.parse::<u64>().ok())
        .unwrap_or(0);
    std::io::copy(&mut reader.take(length), &mut std::io::sink()).ok()?;
    Some(Seen {
        method,
        path,
        headers,
    })
}

fn write_reply(mut stream: &TcpStream, reply: &Reply, head: bool) -> std::io::Result<()> {
    let mut out = format!("HTTP/1.1 {} {}\r\n", reply.status, reason(reply.status));
    for (name, value) in &reply.headers {
        out.push_str(&format!("{name}: {value}\r\n"));
    }
    let has_length = reply
        .headers
        .iter()
        .any(|(name, _)| name.eq_ignore_ascii_case("content-length"));
    if reply.chunked {
        out.push_str("Transfer-Encoding: chunked\r\n");
    } else if !has_length {
        out.push_str(&format!("Content-Length: {}\r\n", reply.body.len()));
    }
    out.push_str("Connection: close\r\n\r\n");
    stream.write_all(out.as_bytes())?;
    if head {
        return stream.flush();
    }
    let body = match reply.cut_after {
        Some(n) => &reply.body[..n.min(reply.body.len())],
        None => &reply.body[..],
    };
    if reply.chunked {
        for chunk in body.chunks(16 << 10) {
            write!(stream, "{:x}\r\n", chunk.len())?;
            stream.write_all(chunk)?;
            stream.write_all(b"\r\n")?;
        }
        if reply.cut_after.is_none() {
            stream.write_all(b"0\r\n\r\n")?;
        }
    } else {
        stream.write_all(body)?;
    }
    stream.flush()
}

/// The reason phrase of the statuses the tests send; empty for others.
fn reason(status: u16) -> &'static str {
    match status {
        200 => "OK",
        301 => "Moved Permanently",
        302 => "Found",
        303 => "See Other",
        307 => "Temporary Redirect",
        308 => "Permanent Redirect",
        400 => "Bad Request",
        401 => "Unauthorized",
        403 => "Forbidden",
        404 => "Not Found",
        405 => "Method Not Allowed",
        429 => "Too Many Requests",
        500 => "Internal Server Error",
        502 => "Bad Gateway",
        503 => "Service Unavailable",
        _ => "",
    }
}

/// `sha256:` and the hex sha256 of `bytes`.
pub fn digest_of(bytes: &[u8]) -> String {
    let hash = Sha256::digest(bytes);
    let mut out = String::from("sha256:");
    for b in hash {
        out.push_str(&format!("{b:02x}"));
    }
    out
}

/// `/v2/<name>/blobs/<digest>`.
pub fn blob_path(name: &str, digest: &str) -> String {
    format!("/v2/{name}/blobs/{digest}")
}

/// `/v2/<name>/manifests/<reference>`, a tag or a digest.
pub fn manifest_path(name: &str, reference: &str) -> String {
    format!("/v2/{name}/manifests/{reference}")
}

/// An OCI image manifest with the empty config and one layer per
/// `(media type, digest, size)`, in order.
pub fn manifest(layers: &[(&str, &str, usize)]) -> Vec<u8> {
    const EMPTY: &str = "application/vnd.oci.empty.v1+json";
    let descriptor = |media: &str, digest: &str, size: usize| {
        format!(
            "{{\"mediaType\":{},\"digest\":{},\"size\":{size}}}",
            json_string(media),
            json_string(digest)
        )
    };
    let layers: Vec<String> = layers
        .iter()
        .map(|(media, digest, size)| descriptor(media, digest, *size))
        .collect();
    format!(
        "{{\"schemaVersion\":2,\"mediaType\":\"application/vnd.oci.image.manifest.v1+json\",\
         \"config\":{},\"layers\":[{}]}}",
        descriptor(EMPTY, &digest_of(b"{}"), 2),
        layers.join(",")
    )
    .into_bytes()
}

fn json_string(s: &str) -> String {
    let mut out = String::from("\"");
    for c in s.chars() {
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            c if (c as u32) < 0x20 => out.push_str(&format!("\\u{:04x}", c as u32)),
            c => out.push(c),
        }
    }
    out.push('"');
    out
}
