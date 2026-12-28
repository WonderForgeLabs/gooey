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

/// What a call has when its request does not say. More than
/// [`NodeLimits::patience`](crate::packs::node::NodeLimits::patience), or a
/// function that hangs never pauses its package.
const TIME: Duration = Duration::from_secs(30);
/// What a call has when its request asks for more: the node gives none more
/// than `PackLimits::event_time`.
const LONGEST: Duration = Duration::from_secs(60);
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
    let runtime = runtime(THREADS)?;
    listener.set_nonblocking(true)?;
    let programs = Programs(node.clone());
    let served = runtime.block_on(async {
        let listener = tokio::net::TcpListener::from_std(listener)?;
        accept(node, listener, stop, THREADS).await;
        Ok(())
    });
    // A call that still runs holds the node, and this process ends without it.
    drop(programs);
    runtime.shutdown_timeout(Duration::from_millis(100));
    served
}

/// One with a thread for each of so many `calls`, and as many again: what a
/// pack does with files runs on a second one while its call waits for it on
/// the first. If calls could hold them all, none of them would ever end.
fn runtime(calls: usize) -> io::Result<tokio::runtime::Runtime> {
    tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .thread_name("gooey-function")
        .thread_stack_size(STACK)
        .max_blocking_threads(2 * calls)
        .build()
}

/// Ends the programs of a node's packs when it drops, however that comes.
struct Programs(Arc<Node>);

impl Drop for Programs {
    fn drop(&mut self) {
        self.0.end_programs();
    }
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
    threads: usize,
) {
    let door = Arc::new(Door {
        node,
        threads: Arc::new(Semaphore::new(threads)),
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
    // The connections first, which can still bring a call. Then the calls that
    // no connection waits for: a client that goes away does not stop its own.
    let ended = async {
        open.shutdown().await;
        let _ = door.threads.acquire_many(threads as u32).await;
    };
    let _ = tokio::time::timeout(STOPPING, ended).await;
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
                match refused.status() {
                    StatusCode::GATEWAY_TIMEOUT => span.failed("timed_out"),
                    s if s.is_server_error() => span.failed(telemetry::CRASHED),
                    _ => span.is("error.type", "not_called"),
                }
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
        let names =
            names.and_then(|(package, function)| Some((decoded(package)?, decoded(function)?)));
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
                .map(|ms| Duration::from_millis(ms).min(LONGEST))
                .ok_or_else(|| bad("Gooey-Timeout-Ms is a number of milliseconds"))?,
        };
        let kind = headers.get(CONTENT_TYPE).map(is_json);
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
        // One with neither has no arguments. A browser's form has a type.
        if kind == Some(false) || (kind.is_none() && !body.is_empty()) {
            return Err(problem(
                StatusCode::UNSUPPORTED_MEDIA_TYPE,
                "not JSON",
                "the arguments are a JSON array, sent as Content-Type: application/json",
            ));
        }
        let args = match self.node.offer(&package) {
            Some(offer) if offer.functions.iter().any(|f| f.name == function) => {
                let name = format!("{package}/{function}");
                span.name(name.clone());
                span.is("faas.name", name);
                span.is("gooey.package", package.clone());
                span.is("gooey.package.digest", offer.digest.clone());
                match arguments(offer, &function, &body) {
                    Ok(args) => args,
                    Err(e) => {
                        // Who may not call it is told that, and not what it
                        // takes.
                        let bad = Failed::Ran(CallFailure::Pack(CallError::BadArguments(e)));
                        let why = self.node.refuses(CALLER, &package).unwrap_or(bad);
                        return Ok(self.node.turn_away(&package, &function, why));
                    }
                }
            }
            // The node says what is not there.
            _ => Vec::new(),
        };
        let call = Call {
            caller: CALLER.into(),
            package,
            function,
            args,
            time,
            within: span.context().clone(),
        };
        let Ok(thread) = self.threads.clone().try_acquire_owned() else {
            let busy = Failed::Busy("too many calls are running".into());
            return Ok(self.node.turn_away(&call.package, &call.function, busy));
        };
        let node = self.node.clone();
        // Until a thread has the call: the first ones start theirs.
        let handed = (self.node.telemetry()).part(span.context(), "hand over", Vec::new);
        let running = tokio::task::spawn_blocking(move || {
            drop(handed);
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
            // The node counts it when its thread comes back.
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

fn is_json(kind: &HeaderValue) -> bool {
    let essence = kind
        .to_str()
        .ok()
        .and_then(|t| t.split(';').next())
        .unwrap_or_default();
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
        Value::Float(f) if !f.is_finite() => {
            return problem(
                StatusCode::BAD_GATEWAY,
                "failed",
                &format!("the function's result is {f}, which JSON does not have"),
            );
        }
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
#[path = "../tests/support/mini.rs"]
#[allow(dead_code)]
mod mini;

#[cfg(test)]
mod tests {
    use std::io::{Read, Write};
    use std::net::TcpStream;
    use std::sync::atomic::{AtomicBool, AtomicU32, Ordering};

    use opentelemetry::trace::SpanKind;

    use super::*;
    use crate::packs::node::{Deployed, Keep, NodeLimits};
    use crate::packs::{PackHost, PackPolicy, PackTrace};
    use crate::telemetry::{Kept, Telemetry};

    struct Folder(std::path::PathBuf);

    impl Drop for Folder {
        fn drop(&mut self) {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }

    /// Serves the pack `acme:w` with that many threads for calls, and hands
    /// `test` what calls a function and gives the status, and what was sent.
    fn served(
        threads: usize,
        trace: Option<PackTrace>,
        test: impl FnOnce(&dyn Fn(&str, &str) -> String, Kept, SocketAddr),
    ) {
        static NEXT: AtomicU32 = AtomicU32::new(0);
        let n = NEXT.fetch_add(1, Ordering::Relaxed);
        let dir = std::env::temp_dir().join(format!("gooey-door-{}-{n}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let _folder = Folder(dir.clone());
        let wasm = mini::pack("w", &[]).wasm();
        std::fs::write(dir.join("w.wasm"), &wasm).unwrap();
        let (telemetry, kept) = Telemetry::kept();
        let policy = PackPolicy {
            grants: vec![crate::Grant::parse("http=pack:acme:w").unwrap()],
            telemetry,
            trace,
            ..PackPolicy::default()
        };
        let packages = vec![Deployed {
            id: "acme:w".into(),
            source: "w.wasm".into(),
            digest: mini::digest(&wasm),
            keep: Keep::default(),
        }];
        let host = PackHost::new(dir, policy).unwrap();
        let node = Arc::new(Node::new(host, packages, NodeLimits::default()).unwrap());
        let listener = listen("127.0.0.1:0".parse().unwrap()).unwrap();
        let address = listener.local_addr().unwrap();
        listener.set_nonblocking(true).unwrap();
        let (stop, stopped) = tokio::sync::oneshot::channel::<()>();
        let serving = std::thread::spawn(move || {
            let runtime = runtime(threads.max(1)).unwrap();
            runtime.block_on(async {
                let listener = tokio::net::TcpListener::from_std(listener).unwrap();
                let stop = async { drop(stopped.await) };
                accept(node, listener, stop, threads).await;
            });
            // As the process does, which waits for nothing more.
            runtime.shutdown_background();
        });
        let send = |function: &str, body: &str| {
            let mut stream = asked(address, function, body);
            let mut answer = String::new();
            stream.read_to_string(&mut answer).unwrap();
            answer[9..12].to_owned()
        };
        test(&send, kept, address);
        drop(stop);
        serving.join().unwrap();
    }

    /// A connection on which `function` was called.
    fn asked(address: SocketAddr, function: &str, body: &str) -> TcpStream {
        let mut stream = TcpStream::connect(address).unwrap();
        let length = body.len();
        write!(
            stream,
            "POST /functions/acme:w/{function} HTTP/1.1\r\nHost: localhost\r\n\
             Connection: close\r\nContent-Type: application/json\r\n\
             Content-Length: {length}\r\n\r\n{body}"
        )
        .unwrap();
        stream
    }

    /// `error.type` of each request's span, and whether the span failed.
    fn said(kept: &Kept) -> Vec<(Option<String>, bool)> {
        let spans = kept.spans.get_finished_spans().unwrap();
        (spans.iter().filter(|s| s.span_kind == SpanKind::Server))
            .map(|s| {
                let mut why = s
                    .attributes
                    .iter()
                    .filter(|a| a.key.as_str() == "error.type");
                let failed = matches!(s.status, opentelemetry::trace::Status::Error { .. });
                (why.next().map(|a| a.value.to_string()), failed)
            })
            .collect()
    }

    fn counted(of: &[&str]) -> (Vec<String>, u64) {
        (of.iter().map(|s| s.to_string()).collect(), 1)
    }

    /// A call that is turned away before the node has it is in the metrics
    /// and the traces too.
    #[test]
    fn what_never_gets_to_the_node_is_counted() {
        // There is a thread for no call.
        served(0, None, |send, kept, _| {
            assert_eq!(send("F", "[1]"), "503");
            assert_eq!(send("F", "{}"), "400");
            assert_eq!(send("made-up", "[1]"), "503");
            assert_eq!(
                kept.counted("gooey.function.refused"),
                [
                    counted(&["acme:w/F", "bad_arguments"]),
                    counted(&["acme:w/F", "busy"]),
                    // Its name is the caller's own.
                    counted(&["busy"]),
                ]
            );
            let why = |s: &str, failed: bool| (Some(s.to_owned()), failed);
            assert_eq!(
                said(&kept),
                [
                    why("busy", true),
                    why("bad_arguments", false),
                    why("busy", true)
                ]
            );
        });
    }

    /// The server lets a call end when it stops, also one whose client went
    /// away.
    #[test]
    fn a_call_ends_before_the_server_does() {
        for stays in [true, false] {
            let (began, runs) = std::sync::mpsc::channel();
            let ended = Arc::new(AtomicBool::new(false));
            let now = ended.clone();
            let trace = PackTrace::new(move |event| match event.op {
                "grant" => {
                    let _ = began.send(());
                    std::thread::sleep(Duration::from_millis(500));
                }
                "function" => now.store(true, Ordering::Relaxed),
                _ => {}
            });
            let mut client = None;
            served(1, Some(trace), |_, _, address| {
                client = Some(asked(address, "F", "[1]"));
                runs.recv().unwrap();
                if !stays {
                    client = None;
                }
                // The server has to see that it is gone.
                std::thread::sleep(Duration::from_millis(100));
            });
            assert!(ended.load(Ordering::Relaxed), "the client stays: {stays}");
        }
    }

    /// Calls that hold every thread they can have still get one for a file.
    #[test]
    fn a_call_gets_a_thread_for_a_file_however_many_run() {
        const CALLS: usize = 4;
        let runtime = runtime(CALLS).unwrap();
        let all = Arc::new(std::sync::Barrier::new(CALLS));
        let calls = [(); CALLS].map(|()| {
            let all = all.clone();
            runtime.spawn_blocking(move || {
                all.wait();
                // As wasmtime-wasi does it.
                let file = tokio::task::spawn_blocking(|| ());
                tokio::runtime::Handle::current()
                    .block_on(async { tokio::time::timeout(SENDING, file).await })
                    .is_ok()
            })
        });
        for call in calls {
            assert!(runtime.block_on(call).unwrap(), "it got no thread");
        }
    }

    #[test]
    fn a_result_that_json_does_not_have_is_no_answer() {
        assert_eq!(result(&Value::Float(-0.5)).status(), StatusCode::OK);
        for f in [f64::NAN, f64::INFINITY, f64::NEG_INFINITY] {
            let status = result(&Value::Float(f)).status();
            assert_eq!(status, StatusCode::BAD_GATEWAY, "{f}");
        }
    }

    /// A panic of gooey in a call is counted, with a word of its own and as
    /// nothing else, and the next call is answered.
    #[test]
    fn a_call_in_which_gooey_fails_is_counted() {
        // The first and the last that a trace is told of a call.
        for at in ["grant", "function"] {
            let fails = Arc::new(AtomicBool::new(false));
            let now = fails.clone();
            let trace = PackTrace::new(move |event| {
                let fails = event.op == at && now.swap(false, Ordering::Relaxed);
                assert!(!fails, "gooey fails, for the test");
            });
            served(1, Some(trace), |send, kept, _| {
                fails.store(true, Ordering::Relaxed);
                assert_eq!(send("F", "[1]"), "500", "{at}");
                let crashed = [counted(&["acme:w/F", "crashed"])];
                assert_eq!(kept.counted("faas.errors"), crashed, "{at}");
                assert_eq!(said(&kept), [(Some("crashed".to_owned()), true)], "{at}");
                assert_eq!(send("F", "[1]"), "200", "{at}");
                let answered = [counted(&["acme:w/F"])];
                assert_eq!(kept.counted("faas.invocations"), answered, "{at}");
                assert_eq!(kept.counted("faas.errors"), crashed, "{at}");
            });
        }
    }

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
