//! The HTTP way in to a [`Node`]: `POST /functions/PACKAGE/FUNCTION` with the
//! arguments as a JSON array runs the function, and `GET /functions` lists
//! what there is (`docs/functions.md`).
//!
//! It is for programs on this machine. Nothing here says who a caller is, so
//! [`listen`] takes only a loopback address. A browser on this machine is
//! told apart from a program: a page of any site can send requests to
//! 127.0.0.1, and must not get to run a function that way ([`from_here`]).

use std::convert::Infallible;
use std::io;
use std::net::{IpAddr, Ipv4Addr, SocketAddr, TcpListener};
use std::sync::Arc;
use std::time::Duration;

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use bytes::Bytes;
use http::header::{ALLOW, CONTENT_TYPE, HOST, HeaderName, ORIGIN, RETRY_AFTER};
use http::{HeaderMap, HeaderValue, Method, Request, Response, StatusCode};
use http_body_util::{BodyExt, Full, Limited};
use hyper::body::Incoming;
use hyper::service::service_fn;
use hyper_util::rt::{TokioIo, TokioTimer};
use hyper_util::server::graceful::GracefulShutdown;
use serde_json::json;
use serde_json::value::RawValue;
use tokio::sync::Semaphore;

use crate::packs::node::{Call, Done, Failed, Instance, Node, Offered, STACK};
use crate::player::gooey::host::packs::{CallError, CallFailure, Value};
use crate::player::gooey::pack::types::{Color, Kind};
use crate::telemetry::{self, Span};

/// Who a request comes from, as the grant policy is asked: `http=pack:ID`
/// lets the programs of this machine call the package `ID`.
pub const CALLER: &str = "http";

/// The header that gives a call less than [`TIME`], in milliseconds, or more.
pub const TIMEOUT: HeaderName = HeaderName::from_static("gooey-timeout-ms");
/// The header that says whether the instance that answered was `warm` or was
/// `started`.
pub const INSTANCE: HeaderName = HeaderName::from_static("gooey-instance");
const SERVER_TIMING: HeaderName = HeaderName::from_static("server-timing");

/// Where a function is, as a trace names it.
const ROUTE: &str = "/functions/{package}/{function}";

/// What a call has when its request does not say.
const TIME: Duration = Duration::from_secs(30);
/// How long past its time a call has to end by itself, before the request is
/// answered without it.
const GRACE: Duration = Duration::from_secs(2);
/// The largest request body.
const BODY: usize = 4 << 20;
/// How long a client may take to send its headers, and then its body.
const SENDING: Duration = Duration::from_secs(10);
/// Connections at once.
const CONNECTIONS: usize = 512;
/// Calls that have a thread at once, those that wait for their turn included.
/// The node's own limits come first, so this one is for calls that are stuck.
const THREADS: usize = 512;
/// How long the calls that run have to end when the server stops.
const STOPPING: Duration = Duration::from_secs(5);

/// Listens on `address`, which must be this machine's own.
pub fn listen(address: SocketAddr) -> Result<TcpListener, String> {
    if !address.ip().is_loopback() {
        return Err(format!(
            "{address} can be reached from other machines, and nothing here says who a caller is \
             yet; use a loopback address, such as 127.0.0.1:{}",
            address.port()
        ));
    }
    TcpListener::bind(address).map_err(|e| format!("{address}: {e}"))
}

/// Answers the requests that come to `listener` with `node`, until `stop`
/// ends, and then those that are running.
pub fn serve(
    node: Arc<Node>,
    listener: TcpListener,
    stop: impl Future<Output = ()>,
) -> io::Result<()> {
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .thread_name("gooey-function")
        .thread_stack_size(STACK)
        .max_blocking_threads(THREADS)
        .build()?;
    listener.set_nonblocking(true)?;
    let served = runtime.block_on(async {
        let listener = tokio::net::TcpListener::from_std(listener)?;
        accept(node, listener, stop).await;
        Ok(())
    });
    // One that is stuck past its time does not keep the program here.
    runtime.shutdown_timeout(Duration::from_millis(100));
    served
}

/// Ends when this process is asked to stop: ctrl+c, or SIGTERM on Unix. A
/// part of the `stop` of [`serve`], which has the runtime this needs: from
/// this call on, and not from the first wait, a signal ends the process no
/// more.
pub fn asked_to_stop() -> io::Result<impl Future<Output = ()>> {
    #[cfg(unix)]
    {
        use tokio::signal::unix::{SignalKind, signal};
        let mut interrupted = signal(SignalKind::interrupt())?;
        let mut terminated = signal(SignalKind::terminate())?;
        Ok(async move {
            tokio::select! {
                _ = interrupted.recv() => {}
                _ = terminated.recv() => {}
            }
        })
    }
    #[cfg(windows)]
    {
        let mut interrupted = tokio::signal::windows::ctrl_c()?;
        Ok(async move {
            interrupted.recv().await;
        })
    }
}

async fn accept(
    node: Arc<Node>,
    listener: tokio::net::TcpListener,
    stop: impl Future<Output = ()>,
) {
    let door = Arc::new(Door {
        node,
        threads: Arc::new(Semaphore::new(THREADS)),
    });
    let connections = Arc::new(Semaphore::new(CONNECTIONS));
    let open = GracefulShutdown::new();
    let mut stop = std::pin::pin!(stop);
    loop {
        // The place first: past the most, new connections wait outside.
        let place = tokio::select! {
            place = connections.clone().acquire_owned() => place.expect("it is never closed"),
            () = &mut stop => break,
        };
        let stream = tokio::select! {
            accepted = listener.accept() => match accepted {
                Ok((stream, _)) => stream,
                Err(_) => {
                    // Out of files, most likely: some come back when a
                    // connection ends.
                    tokio::time::sleep(Duration::from_millis(50)).await;
                    continue;
                }
            },
            () = &mut stop => break,
        };
        let _ = stream.set_nodelay(true);
        let door = door.clone();
        let service = service_fn(move |request| {
            let door = door.clone();
            async move { Ok::<_, Infallible>(door.answer(request).await) }
        });
        let connection = hyper::server::conn::http1::Builder::new()
            .timer(TokioTimer::new())
            .header_read_timeout(SENDING)
            .serve_connection(TokioIo::new(stream), service);
        let connection = open.watch(connection);
        tokio::spawn(async move {
            // A client that went away is not an error of ours.
            let _ = connection.await;
            drop(place);
        });
    }
    let _ = tokio::time::timeout(STOPPING, open.shutdown()).await;
}

struct Door {
    node: Arc<Node>,
    threads: Arc<Semaphore>,
}

type Reply = Response<Full<Bytes>>;

impl Door {
    async fn answer(&self, request: Request<Incoming>) -> Reply {
        let path = request.uri().path().to_owned();
        if let Err(why) = from_here(request.headers()) {
            return problem(StatusCode::FORBIDDEN, "refused", &why);
        }
        let Some(rest) = path.strip_prefix("/functions") else {
            return problem(
                StatusCode::NOT_FOUND,
                "unknown",
                "the functions are at /functions",
            );
        };
        let method = request.method().clone();
        let only = |allowed: &'static str| {
            let mut reply = problem(
                StatusCode::METHOD_NOT_ALLOWED,
                "wrong method",
                &format!("{path} takes {allowed}"),
            );
            let headers = reply.headers_mut();
            headers.insert(ALLOW, HeaderValue::from_static(allowed));
            reply
        };
        if matches!(rest, "" | "/") {
            return match method {
                Method::GET => self.list(),
                _ => only("GET"),
            };
        }
        if method != Method::POST {
            return only("POST");
        }
        let telemetry = self.node.telemetry();
        let caller = telemetry.caller(request.headers());
        let kind = opentelemetry::trace::SpanKind::Server;
        // Renamed when the function is known: a caller's words name no span.
        let span = telemetry.span(&caller, kind, format!("POST {ROUTE}"), Vec::new());
        span.is("http.request.method", "POST");
        span.is("http.route", ROUTE);
        span.is("url.scheme", "http");
        span.is("faas.trigger", "http");
        let reply = match self.call(rest, request, &span).await {
            Ok(done) => {
                if let Some(instance) = done.instance {
                    span.is("faas.coldstart", instance == Instance::Started);
                }
                if let Some(fuel) = done.fuel {
                    span.is("gooey.fuel", i64::try_from(fuel).unwrap_or(i64::MAX));
                }
                if let Err(e) = &done.answer {
                    let what = telemetry::outcome(e);
                    // A server's span has not failed when its caller did.
                    if telemetry::by_caller(e) {
                        span.is("error.type", what);
                    } else {
                        span.failed(what);
                    }
                }
                reply(done)
            }
            Err(refused) => {
                span.is("error.type", "not_called");
                refused
            }
        };
        let status = i64::from(reply.status().as_u16());
        span.is("http.response.status_code", status);
        reply
    }

    /// What there is, and what each package is doing.
    fn list(&self) -> Reply {
        let doing = self.node.doing();
        let packages: Vec<_> = (self.node.offers().zip(doing))
            .map(|(offer, doing)| {
                let functions: Vec<_> = (offer.functions.iter())
                    .map(|f| {
                        let signature = offer.signatures.iter().find(|s| s.name == f.name);
                        json!({
                            "name": f.name,
                            "takes": signature.map(|s| {
                                s.parameters.iter().map(|k| spelled(*k)).collect::<Vec<_>>()
                            }),
                            "gives": signature.map(|s| spelled(s.returns)),
                        })
                    })
                    .collect();
                json!({
                    "package": offer.id,
                    "digest": offer.digest,
                    "functions": functions,
                    "instances": { "warm": doing.warm, "busy": doing.busy },
                    "waiting": doing.waiting,
                    "paused": doing.paused,
                })
            })
            .collect();
        json_reply(StatusCode::OK, &json!({ "packages": packages }))
    }

    /// Runs the call that `request` is for. The error is its answer when it
    /// is none.
    async fn call(
        &self,
        path: &str,
        request: Request<Incoming>,
        span: &Span,
    ) -> Result<Done, Reply> {
        let bad = |detail: &str| problem(StatusCode::BAD_REQUEST, "bad request", detail);
        // An Id has slashes in it, as they are or as %2F; a function's name
        // has none.
        let names = path.strip_prefix('/').and_then(|p| p.rsplit_once('/'));
        let names = names.and_then(|(package, function)| Some((decoded(package)?, function)));
        let Some((package, function)) = names.filter(|(p, f)| !p.is_empty() && !f.is_empty())
        else {
            return Err(problem(
                StatusCode::NOT_FOUND,
                "unknown",
                "a function is at /functions/PACKAGE/FUNCTION",
            ));
        };
        let headers = request.headers();
        let time = match headers.get(TIMEOUT) {
            None => TIME,
            Some(ms) => (ms.to_str().ok())
                .and_then(|ms| ms.parse().ok())
                .filter(|ms| *ms > 0)
                .map(Duration::from_millis)
                .ok_or_else(|| bad("Gooey-Timeout-Ms is a number of milliseconds"))?,
        };
        let is_json = is_json(headers);
        let body = tokio::time::timeout(SENDING, Limited::new(request.into_body(), BODY).collect());
        let body = match body.await {
            Ok(Ok(body)) => body.to_bytes(),
            Ok(Err(e)) if e.is::<http_body_util::LengthLimitError>() => {
                return Err(problem(
                    StatusCode::PAYLOAD_TOO_LARGE,
                    "too large",
                    &format!("a request may have {BODY} bytes"),
                ));
            }
            Ok(Err(_)) => return Err(bad("the body did not arrive whole")),
            Err(_) => {
                return Err(problem(
                    StatusCode::REQUEST_TIMEOUT,
                    "too slow",
                    "the body did not arrive in time",
                ));
            }
        };
        if !body.is_empty() && !is_json {
            return Err(problem(
                StatusCode::UNSUPPORTED_MEDIA_TYPE,
                "not JSON",
                "the arguments are a JSON array, sent as Content-Type: application/json",
            ));
        }
        let args = match self.node.offer(&package) {
            Some(offer) => {
                if offer.functions.iter().any(|f| f.name == function) {
                    let name = format!("{package}/{function}");
                    span.name(name.clone());
                    span.is("faas.name", name);
                    span.is("gooey.package", package.clone());
                    span.is("gooey.package.digest", offer.digest.clone());
                }
                arguments(offer, function, &body).map_err(|e| bad(&e))?
            }
            // The node says what is not there.
            None => Vec::new(),
        };
        let call = Call {
            caller: CALLER.into(),
            package,
            function: function.into(),
            args,
            time,
            within: span.context().clone(),
        };
        let Ok(thread) = self.threads.clone().try_acquire_owned() else {
            let done = Failed::Busy("too many calls are running".into());
            return Err(failed(&done));
        };
        let node = self.node.clone();
        let running = tokio::task::spawn_blocking(move || {
            let _thread = thread;
            node.call(call)
        });
        // The call has its own deadline; this one is for a thread that is
        // stuck where the deadline cannot reach it.
        match tokio::time::timeout(time + GRACE, running).await {
            Ok(Ok(done)) => Ok(done),
            Ok(Err(_)) => Err(problem(
                StatusCode::INTERNAL_SERVER_ERROR,
                "failed",
                "gooey failed while it ran the function",
            )),
            Err(_) => Err(failed(&Failed::Ran(CallFailure::TimedOut))),
        }
    }
}

/// Refuses what a browser sends for a page: a page of another site has an
/// `Origin`, and one whose own name was pointed at this machine has that name
/// in `Host`.
fn from_here(headers: &HeaderMap) -> Result<(), String> {
    if headers.contains_key(ORIGIN) {
        return Err("a page in a browser cannot call functions here".into());
    }
    let host = headers.get(HOST).and_then(|h| h.to_str().ok());
    let host = host.and_then(|h| h.parse::<http::uri::Authority>().ok());
    let Some(host) = host else {
        return Err("the request does not say which host it is for".into());
    };
    let name = host.host();
    let address = name.trim_start_matches('[').trim_end_matches(']');
    let here = name.eq_ignore_ascii_case("localhost")
        || address.parse::<IpAddr>().is_ok_and(|ip| ip.is_loopback());
    if here {
        Ok(())
    } else {
        Err(format!(
            "this is {}, and the request is for {name:?}",
            Ipv4Addr::LOCALHOST
        ))
    }
}

fn is_json(headers: &HeaderMap) -> bool {
    let kind = headers.get(CONTENT_TYPE).and_then(|t| t.to_str().ok());
    let essence = kind.and_then(|t| t.split(';').next()).unwrap_or_default();
    essence.trim().eq_ignore_ascii_case("application/json")
}

/// `text` with its `%XX` read. `None` when what is left is not text.
fn decoded(text: &str) -> Option<String> {
    let mut out = Vec::with_capacity(text.len());
    let mut bytes = text.bytes();
    while let Some(b) = bytes.next() {
        out.push(match b {
            b'%' => {
                let mut digit = || char::from(bytes.next()?).to_digit(16);
                u8::try_from(digit()? << 4 | digit()?).ok()?
            }
            b => b,
        });
    }
    String::from_utf8(out).ok()
}

/// The arguments in `body`, each as the kind the function takes there: text
/// for one whose package says nothing of it, as in a page.
fn arguments(offer: &Offered, function: &str, body: &[u8]) -> Result<Vec<Value>, String> {
    if body.is_empty() {
        return Ok(Vec::new());
    }
    let args: Vec<&RawValue> = serde_json::from_slice(body)
        .map_err(|e| format!("the arguments are not a JSON array: {e}"))?;
    let signature = offer.signatures.iter().find(|s| s.name == function);
    let takes = signature.map_or(&[][..], |s| &s.parameters[..]);
    let kind = |i: usize| takes.get(i).or(takes.last()).copied();
    (args.iter().enumerate())
        .map(|(i, arg)| {
            let kind = kind(i).unwrap_or(Kind::Text);
            value(arg.get(), kind)
                .ok_or_else(|| format!("{function} argument {} takes {}", i + 1, wanted(kind)))
        })
        .collect()
}

/// One argument, written in JSON, as a value of `kind`.
fn value(json: &str, kind: Kind) -> Option<Value> {
    use serde_json::Value as Json;
    if let Kind::Json = kind {
        return Some(Value::Json(json.into()));
    }
    let read: Json = serde_json::from_str(json).ok()?;
    Some(match (kind, read) {
        (Kind::Text, Json::String(s)) => Value::Text(s),
        // As a page shows them in a text; a number as it was written.
        (Kind::Text, Json::Number(_) | Json::Bool(_)) => Value::Text(json.into()),
        (Kind::Int, Json::Number(n)) => Value::Int(n.as_i64()?),
        // For a client whose numbers end at 2^53.
        (Kind::Int, Json::String(s)) => Value::Int(s.parse().ok()?),
        (Kind::Boolean, Json::Bool(b)) => Value::Boolean(b),
        (Kind::Float, Json::Number(n)) => Value::Float(n.as_f64()?),
        (Kind::Duration, Json::Number(n)) => Value::Duration(n.as_i64()?),
        (Kind::Color, Json::Null) => Value::Color(Color {
            set: false,
            red: 0,
            green: 0,
            blue: 0,
        }),
        (Kind::Color, Json::String(s)) => Value::Color(color(&s)?),
        (Kind::Image, Json::String(s)) => Value::Image(STANDARD.decode(s).ok()?),
        _ => return None,
    })
}

/// `#rrggbb`.
fn color(text: &str) -> Option<Color> {
    let hex = text.strip_prefix('#')?;
    let digits = hex.len() == 6 && hex.bytes().all(|b| b.is_ascii_hexdigit());
    let part = |at: usize| u8::from_str_radix(&hex[at..at + 2], 16).ok();
    digits.then_some(())?;
    Some(Color {
        set: true,
        red: part(0)?,
        green: part(2)?,
        blue: part(4)?,
    })
}

fn spelled(kind: Kind) -> &'static str {
    match kind {
        Kind::Text => "text",
        Kind::Int => "int",
        Kind::Boolean => "boolean",
        Kind::Float => "float",
        Kind::Duration => "duration",
        Kind::Color => "color",
        Kind::Json => "json",
        Kind::Image => "image",
    }
}

fn wanted(kind: Kind) -> &'static str {
    match kind {
        Kind::Text => "a text",
        Kind::Int => "a whole number",
        Kind::Boolean => "true or false",
        Kind::Float => "a number",
        Kind::Duration => "a duration, as a whole number of nanoseconds",
        Kind::Color => "a color, as \"#rrggbb\" or null",
        Kind::Json => "JSON",
        Kind::Image => "an image, as the base64 of its file",
    }
}

/// The answer of a call that had its turn, or did not get one.
fn reply(done: Done) -> Reply {
    let mut reply = match &done.answer {
        Ok(value) => result(value),
        Err(why) => failed(why),
    };
    let headers = reply.headers_mut();
    if let Some(instance) = done.instance {
        headers.insert(
            INSTANCE,
            HeaderValue::from_static(match instance {
                Instance::Warm => "warm",
                Instance::Started => "started",
            }),
        );
    }
    // Browsers and curl show it as it is: milliseconds.
    let ms = |d: Duration| d.as_secs_f64() * 1000.0;
    let timing = format!(
        "wait;dur={:.3}, start;dur={:.3}, run;dur={:.3}",
        ms(done.waited),
        ms(done.started),
        ms(done.ran)
    );
    headers.insert(
        SERVER_TIMING,
        HeaderValue::from_str(&timing).expect("it is ASCII"),
    );
    reply
}

/// A result as JSON, and an image as its file.
fn result(value: &Value) -> Reply {
    let json = match value {
        Value::Text(s) => json!(s),
        Value::Int(n) | Value::Duration(n) => json!(n),
        Value::Boolean(b) => json!(b),
        Value::Float(f) => json!(f),
        Value::Color(c) if !c.set => json!(null),
        Value::Color(c) => json!(format!("#{:02x}{:02x}{:02x}", c.red, c.green, c.blue)),
        // Passed on as it is, once it is known to be what it says.
        Value::Json(doc) => match serde_json::from_str::<&RawValue>(doc) {
            Ok(doc) => return typed(StatusCode::OK, "application/json", doc.get().to_owned()),
            Err(e) => {
                return problem(
                    StatusCode::BAD_GATEWAY,
                    "failed",
                    &format!("the function's JSON is not JSON: {e}"),
                );
            }
        },
        Value::Image(file) => return typed(StatusCode::OK, image_type(file), file.clone()),
    };
    json_reply(StatusCode::OK, &json)
}

/// The formats a pack may give (`pack.wit`), by how their files begin.
fn image_type(file: &[u8]) -> &'static str {
    match file {
        [0x89, b'P', b'N', b'G', ..] => "image/png",
        [0xff, 0xd8, 0xff, ..] => "image/jpeg",
        [b'G', b'I', b'F', b'8', ..] => "image/gif",
        [b'B', b'M', ..] => "image/bmp",
        [0, 0, 1, 0, ..] => "image/x-icon",
        _ => "application/octet-stream",
    }
}

fn failed(why: &Failed) -> Reply {
    use CallFailure as F;
    let wait = |reply: Reply, seconds: u64| {
        let mut reply = reply;
        (reply.headers_mut()).insert(RETRY_AFTER, HeaderValue::from(seconds.max(1)));
        reply
    };
    let broke = |detail: &str| problem(StatusCode::BAD_GATEWAY, "failed", detail);
    match why {
        Failed::Unknown(m) | Failed::Ran(F::Pack(CallError::UnknownFunction(m))) => {
            problem(StatusCode::NOT_FOUND, "unknown", m)
        }
        Failed::Refused(m) => problem(StatusCode::FORBIDDEN, "refused", m),
        Failed::Busy(m) | Failed::Ran(F::Busy(m)) => {
            wait(problem(StatusCode::SERVICE_UNAVAILABLE, "busy", m), 1)
        }
        Failed::Paused(left) => {
            let seconds = left.as_secs() + 1;
            let detail = format!("the package failed too often; try again in {seconds} s");
            let reply = problem(StatusCode::SERVICE_UNAVAILABLE, "paused", &detail);
            wait(reply, seconds)
        }
        Failed::Waited => problem(
            StatusCode::GATEWAY_TIMEOUT,
            "timed out",
            "the call's time was over before its turn came",
        ),
        Failed::Ran(F::TimedOut) => problem(
            StatusCode::GATEWAY_TIMEOUT,
            "timed out",
            "the function did not answer in the call's time",
        ),
        Failed::Ran(F::Pack(CallError::BadArguments(m))) => {
            problem(StatusCode::BAD_REQUEST, "bad arguments", m)
        }
        // The function ran, and this is what it says.
        Failed::Ran(F::Pack(CallError::Failed(m))) => {
            problem(StatusCode::UNPROCESSABLE_ENTITY, "failed", m)
        }
        Failed::Ran(F::Trapped(m)) => broke(m),
        Failed::Ran(F::OutOfFuel) => broke("the function used all the fuel a call may have"),
        Failed::Ran(F::OutOfMemory) => broke("the function used all the memory it may have"),
        Failed::Ran(F::ResultTooLarge(m) | F::Disabled(m) | F::NotLoaded(m)) => broke(m),
    }
}

/// An error, as RFC 9457 writes one.
fn problem(status: StatusCode, title: &str, detail: &str) -> Reply {
    let body = json!({ "title": title, "status": status.as_u16(), "detail": detail });
    typed(status, "application/problem+json", format!("{body}\n"))
}

fn json_reply(status: StatusCode, body: &serde_json::Value) -> Reply {
    typed(status, "application/json", format!("{body}\n"))
}

fn typed(status: StatusCode, kind: &'static str, body: impl Into<Bytes>) -> Reply {
    let mut reply = Response::new(Full::new(body.into()));
    *reply.status_mut() = status;
    let headers = reply.headers_mut();
    headers.insert(CONTENT_TYPE, HeaderValue::from_static(kind));
    headers.insert(
        http::header::X_CONTENT_TYPE_OPTIONS,
        HeaderValue::from_static("nosniff"),
    );
    reply
}

#[cfg(test)]
mod tests {
    use super::*;

    fn headers(of: &[(HeaderName, &str)]) -> HeaderMap {
        let pairs = of.iter().map(|(n, v)| (n.clone(), v.parse().unwrap()));
        pairs.collect()
    }

    #[test]
    fn only_a_program_here_gets_in() {
        for host in [
            "127.0.0.1:7373",
            "localhost",
            "LocalHost:1",
            "[::1]:80",
            "127.9.9.9",
        ] {
            assert_eq!(from_here(&headers(&[(HOST, host)])), Ok(()), "{host}");
        }
        for host in [
            "evil.example:7373",
            "10.0.0.1",
            "127.0.0.1.evil.example",
            "0.0.0.0",
            "",
        ] {
            assert!(from_here(&headers(&[(HOST, host)])).is_err(), "{host}");
        }
        assert!(from_here(&HeaderMap::new()).is_err());
        for origin in ["https://evil.example", "null", "http://127.0.0.1:7373"] {
            let sent = headers(&[(HOST, "127.0.0.1"), (ORIGIN, origin)]);
            assert!(from_here(&sent).is_err(), "{origin}");
        }
    }

    #[test]
    fn only_this_machine_is_listened_to() {
        for address in ["0.0.0.0:0", "192.168.1.2:80", "[::]:0"] {
            let error = listen(address.parse().unwrap()).unwrap_err();
            assert!(error.contains("other machines"), "{error}");
        }
        listen("127.0.0.1:0".parse().unwrap()).unwrap();
    }

    #[test]
    fn a_path_is_decoded_once() {
        assert_eq!(decoded("gooey.dev/a%2Fb").unwrap(), "gooey.dev/a/b");
        assert_eq!(decoded("%2525").unwrap(), "%25");
        for bad in ["%", "%4", "%zz", "%ff"] {
            assert_eq!(decoded(bad), None, "{bad}");
        }
    }

    #[test]
    fn an_argument_is_read_as_the_kind_it_is_for() {
        let shown = |json: &str, kind| value(json, kind).map(|v| format!("{v:?}"));
        let is = |v: Value| Some(format!("{v:?}"));
        assert_eq!(shown(r#""a\n""#, Kind::Text), is(Value::Text("a\n".into())));
        // As it was written: 1.10 is no 1.1 to a price.
        assert_eq!(shown("1.10", Kind::Text), is(Value::Text("1.10".into())));
        assert_eq!(shown("true", Kind::Text), is(Value::Text("true".into())));
        assert_eq!(shown("-7", Kind::Int), is(Value::Int(-7)));
        let most = i64::MAX.to_string();
        assert_eq!(
            shown(&format!("\"{most}\""), Kind::Int),
            is(Value::Int(i64::MAX))
        );
        assert_eq!(shown("2", Kind::Float), is(Value::Float(2.0)));
        let doc = r#"{"a": 12345678901234567890.5}"#;
        assert_eq!(shown(doc, Kind::Json), is(Value::Json(doc.into())));
        let red = Color {
            set: true,
            red: 255,
            green: 0,
            blue: 1,
        };
        assert_eq!(shown(r##""#fF0001""##, Kind::Color), is(Value::Color(red)));
        assert_eq!(
            shown(r#""aGk=""#, Kind::Image),
            is(Value::Image(b"hi".into()))
        );
        for (json, kind) in [
            ("{}", Kind::Text),
            ("null", Kind::Text),
            ("1.5", Kind::Int),
            ("9223372036854775808", Kind::Int),
            (r#""1""#, Kind::Float),
            ("1", Kind::Boolean),
            (r##""#ff00""##, Kind::Color),
            (r##""#ff00é""##, Kind::Color),
            (r#""?""#, Kind::Image),
        ] {
            assert_eq!(shown(json, kind), None, "{json} as {kind:?}");
        }
    }
}
