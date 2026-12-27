//! The traces and metrics of `gooey serve`, as a collector gets them over HTTP.

#[path = "../../gooey-host/tests/support/mini.rs"]
#[allow(dead_code)]
mod mini;

use std::collections::BTreeMap;
use std::io::{BufRead, BufReader, Read, Write};
use std::net::{TcpListener, TcpStream};
use std::process::{Child, Command, Stdio};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use mini::{digest, pack};
use opentelemetry_proto::tonic::collector::metrics::v1::ExportMetricsServiceRequest;
use opentelemetry_proto::tonic::collector::trace::v1::ExportTraceServiceRequest;
use opentelemetry_proto::tonic::common::v1::{KeyValue, any_value};
use opentelemetry_proto::tonic::metrics::v1::{metric, number_data_point};
use opentelemetry_proto::tonic::trace::v1::Span;
use prost::Message;

/// What came, path and body.
type Came = Arc<Mutex<Vec<(String, Vec<u8>)>>>;

/// A collector: it answers 200 to everything, and keeps it.
fn collector() -> (String, Came) {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let at = format!("http://{}", listener.local_addr().unwrap());
    let came = Came::default();
    let kept = came.clone();
    std::thread::spawn(move || {
        for stream in listener.incoming() {
            let kept = kept.clone();
            std::thread::spawn(move || {
                let mut stream = BufReader::new(stream.unwrap());
                loop {
                    let (mut head, mut length) = (String::new(), 0);
                    while !head.ends_with("\r\n\r\n") {
                        let from = head.len();
                        if stream.read_line(&mut head).unwrap_or(0) == 0 {
                            return;
                        }
                        if let Some((name, value)) = head[from..].split_once(':')
                            && name.eq_ignore_ascii_case("content-length")
                        {
                            length = value.trim().parse().unwrap();
                        }
                    }
                    let mut body = vec![0; length];
                    stream.read_exact(&mut body).unwrap();
                    let path = head.split(' ').nth(1).unwrap().to_owned();
                    kept.lock().unwrap().push((path, body));
                    let ok = b"HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n";
                    stream.get_mut().write_all(ok).unwrap();
                }
            });
        }
    });
    (at, came)
}

/// `gooey serve` of three packs: `acme:b`, `acme:a` that calls it, and
/// `acme:t` that traps. It ends when this drops.
struct Served {
    child: Child,
    address: String,
    said: String,
    dir: std::path::PathBuf,
}

fn served(name: &str, envs: &[(&str, &str)]) -> Served {
    let dir = std::env::temp_dir().join(format!("gooey-traces-{}-{name}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    let packs = [
        pack("b", &[]),
        pack("a", &["b"]),
        pack("t", &[]).run("unreachable"),
    ];
    let mut declared = String::new();
    for p in &packs {
        let (name, wasm) = (p.name, p.wasm());
        std::fs::write(dir.join(format!("{name}.wasm")), &wasm).unwrap();
        declared += &format!(
            r#"<Package Id="acme:{name}" Mode="wasm" Source="{name}.wasm" Digest="{}"/>"#,
            digest(&wasm)
        );
    }
    let page = dir.join("page.gooey");
    let text = format!(
        r#"<Gooey xmlns:a="acme:a" xmlns:b="acme:b" xmlns:t="acme:t"><Gooey.Packages>{declared}</Gooey.Packages><Text>x</Text></Gooey>"#
    );
    std::fs::write(&page, text).unwrap();
    let mut command = Command::new(env!("CARGO_BIN_EXE_gooey"));
    for name in [
        "HOME",
        "XDG_CACHE_HOME",
        "XDG_CONFIG_HOME",
        "LOCALAPPDATA",
        "APPDATA",
    ] {
        command.env(name, &dir);
    }
    for (name, _) in std::env::vars().filter(|(name, _)| name.starts_with("OTEL_")) {
        command.env_remove(name);
    }
    let mut child = command
        .args([
            "serve",
            "--listen",
            "127.0.0.1:0",
            "--allow",
            "acme:a=pack:acme:b",
        ])
        .arg(&page)
        .envs(envs.iter().copied())
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    let mut out = BufReader::new(child.stdout.take().unwrap());
    let mut said = String::new();
    while !said.ends_with("ctrl+c stops this.\n") {
        if out.read_line(&mut said).unwrap() == 0 {
            let mut err = String::new();
            let mut stderr = child.stderr.take().unwrap();
            stderr.read_to_string(&mut err).unwrap();
            panic!("it ended after {said:?}, with {err:?}");
        }
    }
    let after = said.split_once("http://").unwrap().1;
    let address = after.split_once('/').unwrap().0.to_owned();
    Served {
        child,
        address,
        said,
        dir,
    }
}

impl Served {
    fn call(&self, function: &str, headers: &str, args: &str) -> u16 {
        let mut stream = TcpStream::connect(&self.address).unwrap();
        stream
            .set_read_timeout(Some(Duration::from_secs(60)))
            .unwrap();
        write!(
            stream,
            "POST /functions/{function} HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n{headers}\
             Content-Type: application/json\r\nContent-Length: {}\r\n\r\n{args}",
            args.len()
        )
        .unwrap();
        let mut all = String::new();
        stream.read_to_string(&mut all).unwrap();
        all[9..12].parse().unwrap()
    }
}

impl Drop for Served {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
        let _ = std::fs::remove_dir_all(&self.dir);
    }
}

fn shown(attributes: &[KeyValue]) -> BTreeMap<String, String> {
    let value = |a: &KeyValue| match a.value.clone().unwrap().value.unwrap() {
        any_value::Value::StringValue(s) => s,
        any_value::Value::BoolValue(b) => b.to_string(),
        any_value::Value::IntValue(n) => n.to_string(),
        other => format!("{other:?}"),
    };
    (attributes.iter())
        .map(|a| (a.key.clone(), value(a)))
        .collect()
}

fn spans(came: &Came) -> Vec<Span> {
    let came = came.lock().unwrap();
    (came.iter().filter(|(path, _)| path == "/v1/traces"))
        .flat_map(|(_, body)| {
            ExportTraceServiceRequest::decode(&body[..])
                .unwrap()
                .resource_spans
        })
        .flat_map(|r| {
            let of = shown(&r.resource.unwrap().attributes);
            assert_eq!(of["service.name"], "gooey");
            r.scope_spans
        })
        .flat_map(|s| s.spans)
        .collect()
}

/// The newest number of each metric, by its name and the attributes that
/// tell its series apart: a sum's or a gauge's value, a histogram's count.
fn numbers(came: &Came) -> BTreeMap<String, i64> {
    let mut all = BTreeMap::new();
    let came = came.lock().unwrap();
    for (_, body) in came.iter().filter(|(path, _)| path == "/v1/metrics") {
        let sent = ExportMetricsServiceRequest::decode(&body[..]).unwrap();
        let metrics = (sent.resource_metrics.into_iter())
            .flat_map(|r| r.scope_metrics)
            .flat_map(|s| s.metrics);
        for m in metrics {
            let mut keep = |attributes: &[KeyValue], n: i64| {
                let of: Vec<_> = shown(attributes).into_values().collect();
                all.insert(format!("{} {}", m.name, of.join(" ")), n);
            };
            match m.data.unwrap() {
                metric::Data::Sum(sum) => {
                    for p in sum.data_points {
                        let Some(number_data_point::Value::AsInt(n)) = p.value else {
                            panic!("{} is no int", m.name);
                        };
                        keep(&p.attributes, n);
                    }
                }
                metric::Data::Histogram(h) => {
                    assert_eq!(m.unit, "s");
                    for p in h.data_points {
                        assert_eq!(p.explicit_bounds[0], 0.00005);
                        keep(&p.attributes, p.count as i64);
                    }
                }
                other => panic!("{}: {other:?}", m.name),
            }
        }
    }
    all
}

fn until<T>(what: &str, mut look: impl FnMut() -> Option<T>) -> T {
    let begun = Instant::now();
    loop {
        if let Some(found) = look() {
            return found;
        }
        assert!(begun.elapsed() < Duration::from_secs(60), "no {what}");
        std::thread::sleep(Duration::from_millis(50));
    }
}

const SOON: [(&str, &str); 2] = [
    ("OTEL_BSP_SCHEDULE_DELAY", "100"),
    ("OTEL_METRIC_EXPORT_INTERVAL", "200"),
];

#[test]
fn a_collector_gets_the_trace_and_the_numbers_of_each_call() {
    let (at, came) = collector();
    let envs = [&[("OTEL_EXPORTER_OTLP_ENDPOINT", &at[..])], &SOON[..]].concat();
    let s = served("on", &envs);
    assert!(s.said.contains("Traces and metrics are sent"), "{}", s.said);

    let trace = "0af7651916cd43dd8448eb211c80319c";
    let parent = format!("traceparent: 00-{trace}-b7ad6b7169203331-01\r\n");
    assert_eq!(s.call("acme:a/F", &parent, "[\"private words\"]"), 200);
    assert_eq!(s.call("acme:a/F", "", "[]"), 200);
    assert_eq!(s.call("acme:t/F", "", "[]"), 502);
    assert_eq!(s.call("acme:a/made-up", "", "[]"), 404);
    assert_eq!(s.call("acme:made-up/F", "", "[]"), 404);

    // Five calls, each handed over. Three reached a pack, which checked and
    // ran them; a and t were started, and b was called twice.
    let all = until("spans", || Some(spans(&came)).filter(|s| s.len() >= 20));
    assert_eq!(all.len(), 20, "{all:#?}");
    let named = |name: &str| all.iter().filter(|s| s.name == name).collect::<Vec<_>>();
    let calls = named("acme:a/F");
    let cold = calls
        .iter()
        .find(|s| shown(&s.attributes)["faas.coldstart"] == "true");
    let warm = calls
        .iter()
        .find(|s| shown(&s.attributes)["faas.coldstart"] == "false");
    let (cold, warm) = (cold.unwrap(), warm.unwrap());
    // The first joined its caller's trace, and the second began one.
    let hex = |id: &[u8]| id.iter().map(|b| format!("{b:02x}")).collect::<String>();
    assert_eq!(hex(&cold.trace_id), trace);
    assert_eq!(hex(&cold.parent_span_id), "b7ad6b7169203331");
    assert!(warm.trace_id != cold.trace_id && warm.parent_span_id.is_empty());
    let of = shown(&cold.attributes);
    assert_eq!(of["faas.name"], "acme:a/F");
    assert_eq!(of["faas.trigger"], "http");
    assert_eq!(of["http.response.status_code"], "200");
    assert!(of["gooey.package.digest"].starts_with("sha256:"), "{of:?}");
    // What each did, below it.
    let below = |s: &Span| {
        let mut names: Vec<_> = (all.iter())
            .filter(|c| c.parent_span_id == s.span_id && c.trace_id == s.trace_id)
            .map(|c| c.name.clone())
            .collect();
        names.sort();
        names
    };
    assert_eq!(below(cold), ["check", "hand over", "run", "start"]);
    assert_eq!(below(warm), ["check", "hand over", "run"]);
    let ran = named("run");
    assert_eq!(
        ran.iter().filter(|s| below(s) == ["call package"]).count(),
        2
    );
    #[cfg(target_os = "linux")]
    for part in [named("start"), named("check"), ran].concat() {
        let used = shown(&part.attributes);
        let long = (part.end_time_unix_nano - part.start_time_unix_nano) / 1_000;
        let cpu: u64 = used["gooey.cpu_time_us"].parse().unwrap();
        assert!(cpu <= long + 1_000, "{cpu} of {long} us");
        assert!(used["gooey.page_faults"].parse::<u64>().is_ok());
    }
    assert_eq!(
        shown(&named("call package")[0].attributes)["gooey.package"],
        "acme:b"
    );

    let trapped = named("acme:t/F")[0];
    assert_eq!(shown(&trapped.attributes)["error.type"], "trapped");
    assert_eq!(trapped.status.as_ref().unwrap().code, 2);
    // A caller's own words name nothing.
    let unknown = named("POST /functions/{package}/{function}");
    assert_eq!(unknown.len(), 2);
    assert_eq!(unknown[0].status.as_ref().map_or(0, |s| s.code), 0);

    let wanted = [
        ("faas.invocations acme:a/F", 2),
        ("faas.coldstarts acme:a/F", 1),
        ("faas.coldstarts acme:t/F", 1),
        ("faas.errors trapped acme:t/F", 1),
        ("faas.invoke_duration acme:a/F", 2),
        ("faas.init_duration acme:a/F", 1),
        ("gooey.function.wait_duration acme:a/F", 2),
        ("gooey.function.refused unknown", 2),
        ("gooey.function.instances acme:a idle", 1),
        ("gooey.function.instances acme:t idle", 0),
        ("gooey.function.waiting acme:a", 0),
    ];
    until("numbers", || {
        let got = numbers(&came);
        let there = wanted.iter().all(|(name, n)| got.get(*name) == Some(n));
        (there && got["gooey.node.memory "] > 0).then_some(())
    });

    for (_, body) in came.lock().unwrap().iter() {
        let body = String::from_utf8_lossy(body);
        assert!(!body.contains("private words") && !body.contains("made-up"));
    }
}

/// The last spans leave when it stops, however long the SDK would have waited.
#[cfg(unix)]
#[test]
fn what_is_left_is_sent_when_it_stops() {
    let (at, came) = collector();
    let mut s = served(
        "last",
        &[
            ("OTEL_EXPORTER_OTLP_ENDPOINT", &at),
            ("OTEL_BSP_SCHEDULE_DELAY", "600000"),
            ("OTEL_METRIC_EXPORT_INTERVAL", "600000"),
        ],
    );
    assert_eq!(s.call("acme:b/F", "", "[]"), 200);
    // SAFETY: the child is ours and has not been waited for.
    unsafe { libc::kill(s.child.id() as libc::pid_t, libc::SIGTERM) };
    assert_eq!(s.child.wait().unwrap().code(), Some(0));
    assert!(spans(&came).iter().any(|s| s.name == "acme:b/F"));
    assert_eq!(numbers(&came)["faas.invocations acme:b/F"], 1);
}

#[test]
fn a_collector_that_is_not_there_is_said_once_and_stops_nothing() {
    let gone = TcpListener::bind("127.0.0.1:0").unwrap();
    let at = format!("http://user:pass@{}", gone.local_addr().unwrap());
    drop(gone);
    let envs = [&[("OTEL_EXPORTER_OTLP_ENDPOINT", &at[..])], &SOON[..]].concat();
    let mut s = served("gone", &envs);
    let mut err = BufReader::new(s.child.stderr.take().unwrap());
    let mut line = String::new();
    assert_eq!(s.call("acme:b/F", "", "[]"), 200);
    err.read_line(&mut line).unwrap();
    assert_eq!(
        line,
        "gooey: traces and metrics are not sent: the collector cannot be reached\n"
    );
    std::thread::sleep(Duration::from_secs(1));
    assert_eq!(s.call("acme:b/F", "", "[]"), 200);
    s.child.kill().unwrap();
    let mut rest = String::new();
    err.read_to_string(&mut rest).unwrap();
    assert_eq!(rest, "");
}

#[test]
fn nothing_is_said_or_sent_without_a_collector() {
    let s = served("off", &[("OTEL_SERVICE_NAME", "x")]);
    assert!(!s.said.contains("Traces"), "{}", s.said);
    assert_eq!(s.call("acme:b/F", "", "[]"), 200);
}
