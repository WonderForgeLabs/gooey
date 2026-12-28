//! Traces and metrics of a node's functions, by OpenTelemetry's own SDK
//! (`docs/functions.md`, "Traces and metrics"). They go to the collector that
//! OpenTelemetry's standard `OTEL_*` variables name, as OTLP over HTTP, and
//! nowhere when they name none.
//!
//! The names are OpenTelemetry's for functions (`faas.*`) where it has one,
//! and begin with `gooey.` where it has none. No argument and no result is in
//! either: they can be anything a person typed.

use std::pin::Pin;
use std::sync::atomic::{AtomicU8, Ordering::Relaxed};
use std::sync::mpsc;
use std::sync::{Arc, Weak};
use std::time::{Duration, Instant};

use bytes::Bytes;
use http::{HeaderMap, Request, Response};
pub use opentelemetry::Context;
use opentelemetry::metrics::{Counter, Histogram, Meter, MeterProvider as _};
use opentelemetry::propagation::TextMapPropagator as _;
use opentelemetry::trace::{SpanKind, Status, TraceContextExt as _, Tracer as _, TracerProvider};
use opentelemetry::{KeyValue, Value};
use opentelemetry_http::{HeaderExtractor, HttpClient, HttpError};
use opentelemetry_otlp::{MetricExporter, SpanExporter, WithHttpConfig as _};
use opentelemetry_sdk::Resource;
use opentelemetry_sdk::metrics::SdkMeterProvider;
use opentelemetry_sdk::propagation::TraceContextPropagator;
use opentelemetry_sdk::trace::{SdkTracer, SdkTracerProvider};

use crate::packs::node::{Doing, Done, Failed, Instance};
use crate::player::gooey::host::packs::{CallError, CallFailure};

const SCOPE: &str = "gooey";
/// How long the last ones have to leave when the program ends.
const STOPPING: Duration = Duration::from_secs(5);
/// How long one export may take when `OTEL_EXPORTER_OTLP_TIMEOUT` does not say.
const EXPORT: Duration = Duration::from_secs(10);

/// Seconds: a warm call takes some hundred microseconds, and one with an
/// interpreter to start a second.
const SECONDS: [f64; 18] = [
    0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0,
    2.5, 5.0, 10.0, 30.0,
];

/// Where a node's traces and metrics go. The default is nowhere.
#[derive(Clone, Default)]
pub struct Telemetry(Option<Arc<Sending>>);

struct Sending {
    spans: Option<(SdkTracerProvider, SdkTracer)>,
    numbers: Option<(SdkMeterProvider, Numbers)>,
}

struct Numbers {
    meter: Meter,
    invocations: Counter<u64>,
    coldstarts: Counter<u64>,
    errors: Counter<u64>,
    timeouts: Counter<u64>,
    refused: Counter<u64>,
    ran: Histogram<f64>,
    started: Histogram<f64>,
    waited: Histogram<f64>,
}

impl std::fmt::Debug for Telemetry {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        let on = if self.is_on() { "on" } else { "off" };
        write!(f, "Telemetry({on})")
    }
}

impl Telemetry {
    /// As the process's variables say, which `get` reads and the SDK does
    /// too. `tell` gets a line when sending begins to fail.
    pub fn from_env(
        get: impl Fn(&str) -> Option<String>,
        tell: impl Fn(&str) + Send + Sync + 'static,
    ) -> Result<Telemetry, String> {
        let get = |name: &str| get(name).filter(|v| !v.trim().is_empty());
        let is = |name: &str, value: &str| get(name).is_some_and(|v| v.eq_ignore_ascii_case(value));
        if is("OTEL_SDK_DISABLED", "true") {
            return Ok(Telemetry::default());
        }
        let wanted = |signal: &str| {
            let own = format!("OTEL_EXPORTER_OTLP_{signal}_ENDPOINT");
            (get("OTEL_EXPORTER_OTLP_ENDPOINT").is_some() || get(&own).is_some())
                && !is(&format!("OTEL_{signal}_EXPORTER"), "none")
        };
        let (traces, metrics) = (wanted("TRACES"), wanted("METRICS"));
        if !traces && !metrics {
            return Ok(Telemetry::default());
        }
        for (signal, wanted) in [("TRACES", traces), ("METRICS", metrics)] {
            let own = format!("OTEL_EXPORTER_OTLP_{signal}_PROTOCOL");
            // The signal's own comes first.
            let set = [&own, "OTEL_EXPORTER_OTLP_PROTOCOL"].map(|name| Some((name, get(name)?)));
            let set = set.into_iter().flatten().next();
            if let Some((name, protocol)) = set.filter(|(_, p)| wanted && p != "http/protobuf") {
                return Err(format!(
                    "traces and metrics are sent as http/protobuf only, and \
                     {name} is {protocol}; a collector takes that on port 4318"
                ));
            }
        }
        let named = is_named(&get);
        let mut resource = Resource::builder()
            .with_attribute(KeyValue::new("service.version", env!("CARGO_PKG_VERSION")));
        if !named {
            resource = resource.with_service_name("gooey");
        }
        let resource = resource.build();
        let (tell, failing): (Tell, _) = (Arc::new(tell), Arc::default());
        let client = |signal, bit| {
            let timeout = timeout(&get, signal);
            Client::new(timeout, tell.clone(), (Arc::clone(&failing), bit))
        };
        let cannot = |e: opentelemetry_otlp::ExporterBuildError| e.to_string();

        let spans = if traces {
            let exporter = SpanExporter::builder().with_http();
            let exporter = exporter.with_http_client(client("TRACES", 1)?);
            let provider = SdkTracerProvider::builder()
                .with_resource(resource.clone())
                .with_batch_exporter(exporter.build().map_err(cannot)?)
                .build();
            let tracer = provider.tracer(SCOPE);
            Some((provider, tracer))
        } else {
            None
        };
        let numbers = if metrics {
            let exporter = MetricExporter::builder().with_http();
            let exporter = exporter.with_http_client(client("METRICS", 2)?);
            let provider = SdkMeterProvider::builder()
                .with_resource(resource)
                .with_periodic_exporter(exporter.build().map_err(cannot)?)
                .build();
            let numbers = Numbers::new(provider.meter(SCOPE));
            Some((provider, numbers))
        } else {
            None
        };
        Ok(Telemetry(Some(Arc::new(Sending { spans, numbers }))))
    }

    pub fn is_on(&self) -> bool {
        self.0.is_some()
    }

    /// Sends what is left, for at most five seconds. What comes after is not
    /// sent.
    pub fn stop(&self) {
        let Some(sending) = self.0.clone() else {
            return;
        };
        let (done, ended) = mpsc::channel();
        // One export can take longer than this may, and the spans' must not
        // take the numbers' time.
        let spans = |s: &Sending| {
            if let Some((provider, _)) = &s.spans {
                let _ = provider.shutdown_with_timeout(STOPPING);
            }
        };
        let numbers = |s: &Sending| {
            if let Some((provider, _)) = &s.numbers {
                let _ = provider.shutdown_with_timeout(STOPPING);
            }
        };
        for stop in [spans as fn(&Sending), numbers] {
            let (sending, done) = (sending.clone(), done.clone());
            let _ = std::thread::Builder::new().spawn(move || {
                stop(&sending);
                let _ = done.send(());
            });
        }
        drop(done);
        let until = Instant::now() + STOPPING;
        // The error is that both have ended, or that the time is over.
        while (ended.recv_timeout(until.saturating_duration_since(Instant::now()))).is_ok() {}
    }

    /// One that keeps what it would send.
    #[cfg(test)]
    pub(crate) fn kept() -> (Telemetry, Kept) {
        tests::kept()
    }

    /// The trace of a request's caller, as its `traceparent` says.
    pub(crate) fn caller(&self, headers: &HeaderMap) -> Context {
        match self.tracer() {
            Some(_) => TraceContextPropagator::new()
                .extract_with_context(&Context::new(), &HeaderExtractor(headers)),
            None => Context::new(),
        }
    }

    fn tracer(&self) -> Option<&SdkTracer> {
        Some(&self.0.as_ref()?.spans.as_ref()?.1)
    }

    /// Starts a span below `parent`.
    pub(crate) fn span(
        &self,
        parent: &Context,
        kind: SpanKind,
        name: impl Into<std::borrow::Cow<'static, str>>,
        attributes: Vec<KeyValue>,
    ) -> Span {
        match self.tracer() {
            Some(tracer) => {
                let span = tracer
                    .span_builder(name)
                    .with_kind(kind)
                    .with_attributes(attributes);
                Span(parent.with_span(tracer.build_with_context(span, parent)))
            }
            None => Span(Context::new()),
        }
    }

    /// A span for a part of a call. A call that is in no trace has none:
    /// its parts would each be a trace of their own.
    pub(crate) fn part(
        &self,
        of: &Context,
        name: &'static str,
        attributes: impl FnOnce() -> Vec<KeyValue>,
    ) -> Option<Span> {
        let in_trace = self.tracer().is_some() && of.span().span_context().is_valid();
        in_trace.then(|| self.span(of, SpanKind::Internal, name, attributes()))
    }

    /// A [`Telemetry::part`] that this thread works on until it drops.
    pub(crate) fn work(&self, of: &Context, name: &'static str) -> Option<Work> {
        let span = self.part(of, name, Vec::new)?;
        Some(Work {
            span,
            before: Used::now(),
        })
    }

    /// Counts a call of `function`, `PACKAGE/FUNCTION`, or `None` for one
    /// that is not here: a caller must not be able to make names of metrics.
    pub(crate) fn count(&self, function: Option<&str>, done: &Done) {
        if let Some(sending) = &self.0
            && let Some((_, numbers)) = &sending.numbers
        {
            numbers.count(function, done);
        }
    }

    /// Counts a call of `function`, as [`Telemetry::count`] has it, in which
    /// gooey itself failed.
    pub(crate) fn count_crash(&self, function: Option<&str>) {
        if let Some(sending) = &self.0
            && let Some((_, numbers)) = &sending.numbers
        {
            let name = function.map(|f| KeyValue::new("faas.name", f.to_owned()));
            let of = [KeyValue::new("error.type", CRASHED)].into_iter();
            numbers.errors.add(1, &of.chain(name).collect::<Vec<_>>());
        }
    }

    /// Has the metrics say what a node is doing, for as long as `node` is
    /// there.
    pub(crate) fn watch<N: Send + Sync + 'static>(
        &self,
        node: Weak<N>,
        doing: fn(&N) -> Vec<Doing>,
        memory: fn(&N) -> usize,
    ) {
        if let Some(sending) = &self.0
            && let Some((_, numbers)) = &sending.numbers
        {
            numbers.watch(node, doing, memory);
        }
    }
}

/// How long one export of `signal` may take.
fn timeout(get: &impl Fn(&str) -> Option<String>, signal: &str) -> Duration {
    let own = get(&format!("OTEL_EXPORTER_OTLP_{signal}_TIMEOUT"));
    let ms = own.or_else(|| get("OTEL_EXPORTER_OTLP_TIMEOUT"));
    let ms = ms.and_then(|ms| ms.trim().parse().ok());
    ms.map_or(EXPORT, Duration::from_millis)
}

/// Whether the variables give the service a name.
fn is_named(get: &impl Fn(&str) -> Option<String>) -> bool {
    let attributes = get("OTEL_RESOURCE_ATTRIBUTES").unwrap_or_default();
    let mut names = attributes.split(',').filter_map(|a| a.split_once('='));
    get("OTEL_SERVICE_NAME").is_some() || names.any(|(name, _)| name.trim() == "service.name")
}

/// The word for a call in which gooey itself failed, by a panic.
pub(crate) const CRASHED: &str = "crashed";

/// How a call ended, in one word. `None` is an answer.
pub(crate) fn outcome(failed: &Failed) -> &'static str {
    use CallFailure as F;
    match failed {
        Failed::Unknown(_) | Failed::Ran(F::Pack(CallError::UnknownFunction(_))) => "unknown",
        Failed::Refused(_) => "refused",
        Failed::Busy(_) | Failed::Ran(F::Busy(_)) => "busy",
        Failed::Paused(_) => "paused",
        Failed::Waited => "waited",
        Failed::Ran(F::TimedOut) => "timed_out",
        Failed::Ran(F::Pack(CallError::BadArguments(_))) => "bad_arguments",
        Failed::Ran(F::Pack(CallError::Failed(_))) => "failed",
        Failed::Ran(F::Trapped(_)) => "trapped",
        Failed::Ran(F::OutOfFuel) => "out_of_fuel",
        Failed::Ran(F::OutOfMemory) => "out_of_memory",
        Failed::Ran(F::ResultTooLarge(_)) => "result_too_large",
        Failed::Ran(F::Disabled(_) | F::NotLoaded(_)) => "not_loaded",
    }
}

/// Whether it is the caller that did something wrong.
pub(crate) fn by_caller(failed: &Failed) -> bool {
    matches!(outcome(failed), "unknown" | "refused" | "bad_arguments")
}

/// Whether the function itself failed.
fn broke(failed: &Failed) -> bool {
    matches!(failed, Failed::Ran(why) if !matches!(why, CallFailure::Busy(_))) && !by_caller(failed)
}

/// A span that ends when this drops, whoever still holds its context: an
/// instance that is kept warm does. With no telemetry it is none, and what is
/// said of it goes nowhere.
pub(crate) struct Span(Context);

impl Span {
    pub fn context(&self) -> &Context {
        &self.0
    }

    pub fn name(&self, name: String) {
        self.0.span().update_name(name);
    }

    pub fn is(&self, attribute: &'static str, value: impl Into<Value>) {
        (self.0.span()).set_attribute(KeyValue::new(attribute, value));
    }

    /// Marks it as failed.
    pub fn failed(&self, what: &'static str) {
        self.is("error.type", what);
        self.0.span().set_status(Status::error(""));
    }
}

impl Drop for Span {
    fn drop(&mut self) {
        self.0.span().end();
    }
}

/// A span that says what its thread used while it was open. Time without
/// processor time is time this thread did not run.
pub(crate) struct Work {
    span: Span,
    before: Option<Used>,
}

impl Work {
    pub fn context(&self) -> &Context {
        self.span.context()
    }

    pub fn failed(&self, what: &'static str) {
        self.span.failed(what);
    }
}

impl Drop for Work {
    fn drop(&mut self) {
        if let (Some(before), Some(now)) = (&self.before, Used::now()) {
            self.span.is("gooey.cpu_time_us", now.cpu - before.cpu);
            self.span
                .is("gooey.page_faults", now.faults - before.faults);
        }
    }
}

/// What this thread has used so far.
struct Used {
    /// Processor time, in microseconds.
    cpu: i64,
    /// Pages of memory it touched that were not there yet.
    faults: i64,
}

impl Used {
    #[cfg(target_os = "linux")]
    fn now() -> Option<Used> {
        let mut time = libc::timespec {
            tv_sec: 0,
            tv_nsec: 0,
        };
        // SAFETY: both only write to the struct they are given, which is
        // valid and as large as they take it to be; a `rusage` of zeros is
        // one.
        let usage = unsafe {
            let mut usage: libc::rusage = std::mem::zeroed();
            if libc::clock_gettime(libc::CLOCK_THREAD_CPUTIME_ID, &mut time) != 0
                || libc::getrusage(libc::RUSAGE_THREAD, &mut usage) != 0
            {
                return None;
            }
            usage
        };
        Some(Used {
            cpu: time.tv_sec * 1_000_000 + time.tv_nsec / 1_000,
            faults: usage.ru_minflt + usage.ru_majflt,
        })
    }

    /// Other systems count these for the whole process only.
    #[cfg(not(target_os = "linux"))]
    fn now() -> Option<Used> {
        None
    }
}

impl Numbers {
    fn new(meter: Meter) -> Numbers {
        let counter = |name: &'static str, unit: &'static str, of: &'static str| {
            meter
                .u64_counter(name)
                .with_unit(unit)
                .with_description(of)
                .build()
        };
        let seconds = |name: &'static str, of: &'static str| {
            (meter.f64_histogram(name))
                .with_unit("s")
                .with_boundaries(SECONDS.into())
                .with_description(of)
                .build()
        };
        Numbers {
            invocations: counter(
                "faas.invocations",
                "{invocation}",
                "Number of successful invocations",
            ),
            coldstarts: counter(
                "faas.coldstarts",
                "{coldstart}",
                "Number of calls that started an instance",
            ),
            errors: counter(
                "faas.errors",
                "{error}",
                "Number of calls in which the function failed",
            ),
            timeouts: counter(
                "faas.timeouts",
                "{timeout}",
                "Number of calls whose time was over while the function ran",
            ),
            refused: counter(
                "gooey.function.refused",
                "{call}",
                "Number of calls that did not run, by why",
            ),
            ran: seconds("faas.invoke_duration", "Time inside the function"),
            started: seconds("faas.init_duration", "Time to start an instance"),
            waited: seconds(
                "gooey.function.wait_duration",
                "Time a call waited for its turn",
            ),
            meter,
        }
    }

    fn count(&self, function: Option<&str>, done: &Done) {
        let mut of = Vec::with_capacity(2);
        if let Some(function) = function {
            of.push(KeyValue::new("faas.name", function.to_owned()));
        }
        let with = |name: &'static str, value: &'static str| {
            let mut of = of.clone();
            of.push(KeyValue::new(name, value));
            of
        };
        if let Some(instance) = done.instance {
            self.waited.record(done.waited.as_secs_f64(), &of);
            if instance == Instance::Started {
                self.coldstarts.add(1, &of);
                self.started.record(done.started.as_secs_f64(), &of);
            }
            // One that did not start never ran.
            if !done.ran.is_zero() {
                self.ran.record(done.ran.as_secs_f64(), &of);
            }
        }
        match &done.answer {
            Ok(_) => self.invocations.add(1, &of),
            Err(Failed::Ran(CallFailure::TimedOut)) => self.timeouts.add(1, &of),
            Err(e) if broke(e) => self.errors.add(1, &with("error.type", outcome(e))),
            Err(e) => self.refused.add(1, &with("gooey.reason", outcome(e))),
        }
    }

    fn watch<N: Send + Sync + 'static>(
        &self,
        node: Weak<N>,
        doing: fn(&N) -> Vec<Doing>,
        memory: fn(&N) -> usize,
    ) {
        let package = |id: &str| KeyValue::new("gooey.package", id.to_owned());
        let of = node.clone();
        (self.meter)
            .i64_observable_up_down_counter("gooey.function.instances")
            .with_unit("{instance}")
            .with_description("Instances that are there, by package and what they do")
            .with_callback(move |observer| {
                for d in of.upgrade().map(|n| doing(&n)).unwrap_or_default() {
                    for (state, n) in [("idle", d.warm), ("busy", d.busy)] {
                        let of = [package(&d.id), KeyValue::new("gooey.state", state)];
                        observer.observe(count(n), &of);
                    }
                }
            })
            .build();
        let of = node.clone();
        (self.meter)
            .i64_observable_up_down_counter("gooey.function.waiting")
            .with_unit("{call}")
            .with_description("Calls that wait for their turn, by package")
            .with_callback(move |observer| {
                for d in of.upgrade().map(|n| doing(&n)).unwrap_or_default() {
                    observer.observe(count(d.waiting), &[package(&d.id)]);
                }
            })
            .build();
        (self.meter)
            .i64_observable_up_down_counter("gooey.node.memory")
            .with_unit("By")
            .with_description("Memory of all instances")
            .with_callback(move |observer| {
                if let Some(node) = node.upgrade() {
                    observer.observe(count(memory(&node)), &[]);
                }
            })
            .build();
    }
}

fn count(n: usize) -> i64 {
    i64::try_from(n).unwrap_or(i64::MAX)
}

type Tell = Arc<dyn Fn(&str) + Send + Sync>;

/// Sends the exports with the host's own TLS, and says when that begins to
/// fail: the SDK tells no one.
#[derive(Clone)]
struct Client {
    client: reqwest::blocking::Client,
    /// The signals that fail, a bit for each, and which one this sends. The
    /// first is told of, and none while another fails.
    failing: (Arc<AtomicU8>, u8),
    tell: Tell,
}

impl std::fmt::Debug for Client {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("Client")
    }
}

impl Client {
    fn new(timeout: Duration, tell: Tell, failing: (Arc<AtomicU8>, u8)) -> Result<Client, String> {
        let tls = crate::remote::tls_config().map_err(|e| e.to_string())?;
        let client = reqwest::blocking::Client::builder()
            .tls_backend_preconfigured(tls)
            .redirect(reqwest::redirect::Policy::none())
            .timeout(timeout)
            .build();
        Ok(Client {
            client: client.map_err(|e| e.to_string())?,
            failing,
            tell,
        })
    }

    fn told(&self, sent: &Result<Response<Bytes>, HttpError>) {
        let why = match sent {
            Ok(answer) if answer.status().is_success() => None,
            Ok(answer) => Some(format!("the collector answered {}", answer.status())),
            // Its text has the address, which can hold a password.
            Err(e) => match e.downcast_ref::<reqwest::Error>() {
                Some(e) if e.is_timeout() => Some("the collector did not answer in time".into()),
                Some(e) if e.is_connect() => Some("the collector cannot be reached".into()),
                _ => Some("the request failed".into()),
            },
        };
        let (failing, own) = &self.failing;
        let was = match why {
            Some(_) => failing.fetch_or(*own, Relaxed),
            None => failing.fetch_and(!own, Relaxed),
        };
        if let Some(why) = why.filter(|_| was == 0) {
            (self.tell)(&format!("traces and metrics are not sent: {why}"));
        }
    }
}

impl HttpClient for Client {
    // What `async_trait`, which declares it, makes of an `async fn`.
    fn send_bytes<'a, 'b>(
        &'a self,
        request: Request<Bytes>,
    ) -> Pin<Box<dyn Future<Output = Result<Response<Bytes>, HttpError>> + Send + 'b>>
    where
        'a: 'b,
        Self: 'b,
    {
        Box::pin(async move {
            let sent = self.client.send_bytes(request).await;
            self.told(&sent);
            sent
        })
    }
}

#[cfg(test)]
pub(crate) use tests::Kept;

#[cfg(test)]
mod tests {
    use opentelemetry_sdk::metrics::InMemoryMetricExporter;
    use opentelemetry_sdk::metrics::data::{AggregatedMetrics, MetricData};
    use opentelemetry_sdk::trace::InMemorySpanExporter;

    use super::*;

    pub(crate) struct Kept {
        pub spans: InMemorySpanExporter,
        numbers: InMemoryMetricExporter,
        provider: SdkMeterProvider,
    }

    pub(super) fn kept() -> (Telemetry, Kept) {
        let spans = InMemorySpanExporter::default();
        let traces = SdkTracerProvider::builder().with_simple_exporter(spans.clone());
        let traces = traces.build();
        let tracer = traces.tracer(SCOPE);
        let numbers = InMemoryMetricExporter::default();
        let provider = SdkMeterProvider::builder().with_periodic_exporter(numbers.clone());
        let provider = provider.build();
        let sending = Sending {
            spans: Some((traces, tracer)),
            numbers: Some((provider.clone(), Numbers::new(provider.meter(SCOPE)))),
        };
        let kept = Kept {
            spans,
            numbers,
            provider,
        };
        (Telemetry(Some(Arc::new(sending))), kept)
    }

    impl Kept {
        /// Each counter called `name`, as its attributes' values and its
        /// number, in order.
        pub(crate) fn counted(&self, name: &str) -> Vec<(Vec<String>, u64)> {
            self.numbers.reset();
            self.provider.force_flush().unwrap();
            let all = self.numbers.get_finished_metrics().unwrap();
            let scopes = all.iter().flat_map(|r| r.scope_metrics());
            let metrics = scopes.flat_map(|s| s.metrics());
            let mut out = Vec::new();
            for metric in metrics.filter(|m| m.name() == name) {
                let AggregatedMetrics::U64(MetricData::Sum(sum)) = metric.data() else {
                    panic!("{name} is no counter");
                };
                out.extend(sum.data_points().map(|p| {
                    let mut of: Vec<_> = p.attributes().map(|a| a.value.to_string()).collect();
                    of.sort();
                    (of, p.value())
                }));
            }
            out.sort();
            out
        }
    }

    fn from(set: &[(&str, &str)]) -> Result<Telemetry, String> {
        let get = |name: &str| {
            let found = set.iter().find(|(n, _)| *n == name);
            found.map(|(_, v)| v.to_string())
        };
        Telemetry::from_env(get, |_| {})
    }

    /// A collector can take one signal and not the other.
    #[test]
    fn what_fails_is_told_once() {
        let told = Arc::new(std::sync::Mutex::new(Vec::new()));
        let into = told.clone();
        let tell: Tell = Arc::new(move |line: &str| into.lock().unwrap().push(line.to_owned()));
        let failing = Arc::<AtomicU8>::default();
        let client = |bit| Client::new(EXPORT, tell.clone(), (failing.clone(), bit)).unwrap();
        let (traces, metrics) = (client(1), client(2));
        let answer = |status: u16| {
            let answer = Response::builder().status(status);
            Ok(answer.body(Bytes::new()).unwrap())
        };
        for _ in 0..3 {
            traces.told(&answer(404));
            metrics.told(&answer(200));
        }
        assert_eq!(told.lock().unwrap().len(), 1);
        metrics.told(&answer(503));
        assert_eq!(told.lock().unwrap().len(), 1);
        traces.told(&answer(200));
        metrics.told(&answer(200));
        traces.told(&answer(503));
        assert_eq!(told.lock().unwrap().len(), 2);
    }

    #[test]
    fn a_signals_own_timeout_comes_first() {
        let get = |name: &str| {
            let set = [
                ("OTEL_EXPORTER_OTLP_TIMEOUT", "300"),
                ("OTEL_EXPORTER_OTLP_TRACES_TIMEOUT", " 20 "),
            ];
            let found = set.iter().find(|(n, _)| *n == name);
            found.map(|(_, v)| v.to_string())
        };
        assert_eq!(timeout(&get, "TRACES"), Duration::from_millis(20));
        assert_eq!(timeout(&get, "METRICS"), Duration::from_millis(300));
        assert_eq!(timeout(&|_: &str| None, "TRACES"), EXPORT);
    }

    #[test]
    fn nothing_is_sent_unless_a_variable_says_where() {
        const AT: &str = "http://127.0.0.1:9";
        for off in [
            &[][..],
            &[("OTEL_EXPORTER_OTLP_ENDPOINT", " ")],
            &[("OTEL_SERVICE_NAME", "x")],
            &[
                ("OTEL_EXPORTER_OTLP_ENDPOINT", AT),
                ("OTEL_SDK_DISABLED", "true"),
            ],
            &[
                ("OTEL_EXPORTER_OTLP_ENDPOINT", AT),
                ("OTEL_TRACES_EXPORTER", "none"),
                ("OTEL_METRICS_EXPORTER", "none"),
            ],
        ] {
            assert!(!from(off).unwrap().is_on(), "{off:?}");
        }
        let only = from(&[("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", AT)]).unwrap();
        assert!(only.is_on() && only.tracer().is_none());
        let grpc = [
            ("OTEL_EXPORTER_OTLP_ENDPOINT", AT),
            ("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc"),
        ];
        assert!(from(&grpc).unwrap_err().contains("4318"));
        let own = [
            ("OTEL_EXPORTER_OTLP_ENDPOINT", AT),
            ("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "grpc"),
        ];
        let error = from(&own).unwrap_err();
        assert!(error.contains("OTLP_METRICS_PROTOCOL is grpc"), "{error}");
    }

    #[test]
    fn a_service_name_of_the_variables_stays() {
        let named = |name: &'static str, value: &'static str| {
            is_named(&move |n: &str| (n == name).then(|| value.to_string()))
        };
        assert!(named("OTEL_SERVICE_NAME", "shop"));
        assert!(named("OTEL_RESOURCE_ATTRIBUTES", "a=b, service.name=shop"));
        assert!(!named("OTEL_RESOURCE_ATTRIBUTES", "service.namespace=x"));
    }
}
