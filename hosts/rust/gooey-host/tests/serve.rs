//! The HTTP way in to a node (`gooey_host::serve`, `docs/functions.md`), over
//! real connections, with the pack `hosts/packs/fixture` behind it.

mod support;

use std::io::{Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::sync::Arc;
use std::sync::atomic::{AtomicU32, Ordering};
use std::thread::JoinHandle;
use std::time::{Duration, Instant};

use gooey_host::packs::node::{Deployed, Keep, Node, NodeLimits, STACK};
use gooey_host::packs::{PackHost, PackPolicy};
use gooey_host::{Grant, serve};
use support::mini::digest;
use tokio::sync::oneshot;

/// A server of the fixture under two names, of which `http` may call
/// `acme/fix` and not `acme/shut`. It stops when it drops.
struct Server {
    address: SocketAddr,
    stop: Option<oneshot::Sender<()>>,
    thread: Option<JoinHandle<()>>,
    dir: std::path::PathBuf,
}

/// `None` (with a note) when `GOOEY_PACKS_DIR` is unset; with `CI` set, that
/// fails instead.
fn server(limits: NodeLimits) -> Option<Server> {
    static NEXT: AtomicU32 = AtomicU32::new(0);
    let Some(packs) = std::env::var_os("GOOEY_PACKS_DIR") else {
        assert!(std::env::var_os("CI").is_none(), "GOOEY_PACKS_DIR is unset");
        eprintln!("skipped: GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it");
        return None;
    };
    let wasm = std::fs::read(std::path::Path::new(&packs).join("fixture.wasm")).unwrap();
    let n = NEXT.fetch_add(1, Ordering::Relaxed);
    let dir = std::env::temp_dir().join(format!("gooey-serve-{}-{n}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    std::fs::write(dir.join("p.wasm"), &wasm).unwrap();
    let deployed = ["acme/fix", "acme/shut"].map(|id| Deployed {
        id: id.into(),
        source: "p.wasm".into(),
        digest: digest(&wasm),
        keep: Keep::default(),
    });
    let policy = PackPolicy {
        grants: vec![Grant::parse("http=pack:acme/fix").unwrap()],
        ..PackPolicy::default()
    };
    let listener = serve::listen("127.0.0.1:0".parse().unwrap()).unwrap();
    let address = listener.local_addr().unwrap();
    let (stop, stopped) = oneshot::channel();
    let root = dir.clone();
    let thread = std::thread::Builder::new()
        .stack_size(STACK)
        .spawn(move || {
            let host = PackHost::new(root, policy).unwrap();
            let node = Node::new(host, deployed.into(), limits).unwrap();
            let stopped = async {
                let _ = stopped.await;
            };
            serve::serve(Arc::new(node), listener, stopped).unwrap();
        });
    Some(Server {
        address,
        stop: Some(stop),
        thread: Some(thread.unwrap()),
        dir,
    })
}

/// The failures of these tests pause nothing.
fn never_paused() -> NodeLimits {
    NodeLimits {
        failures: u32::MAX,
        ..NodeLimits::default()
    }
}

impl Drop for Server {
    fn drop(&mut self) {
        self.stop.take();
        let ended = self.thread.take().map(|t| t.join());
        let _ = std::fs::remove_dir_all(&self.dir);
        if !std::thread::panicking() {
            assert!(matches!(ended, Some(Ok(()))), "the server failed");
        }
    }
}

struct Answer {
    status: u16,
    head: String,
    body: Vec<u8>,
}

impl Answer {
    fn header(&self, name: &str) -> Option<&str> {
        let mut lines = self.head.lines().filter_map(|l| l.split_once(':'));
        let found = lines.find(|(n, _)| n.eq_ignore_ascii_case(name));
        found.map(|(_, value)| value.trim())
    }

    fn text(&self) -> &str {
        std::str::from_utf8(&self.body).unwrap()
    }

    /// The status, and the problem's detail.
    fn problem(&self) -> (u16, String) {
        assert_eq!(
            self.header("content-type"),
            Some("application/problem+json")
        );
        let body: serde_json::Value = serde_json::from_slice(&self.body).unwrap();
        assert_eq!(body["status"], self.status);
        (self.status, body["detail"].as_str().unwrap().to_owned())
    }
}

const JSON: &str = "Content-Type: application/json\r\n";

impl Server {
    /// Sends the request line, `Host`, `headers` and `body`, and reads what
    /// comes until the server closes.
    fn send(&self, line: &str, headers: &str, body: &[u8]) -> Answer {
        let host = format!("Host: {}\r\n", self.address);
        self.send_to(&host, line, headers, body)
    }

    fn send_to(&self, host: &str, line: &str, headers: &str, body: &[u8]) -> Answer {
        let mut stream = TcpStream::connect(self.address).unwrap();
        stream
            .set_read_timeout(Some(Duration::from_secs(60)))
            .unwrap();
        let length = body.len();
        let head = format!(
            "{line} HTTP/1.1\r\n{host}Connection: close\r\n{headers}Content-Length: {length}\r\n\r\n"
        );
        stream.write_all(head.as_bytes()).unwrap();
        // A server that refuses by the head closes while this still writes.
        let _ = stream.write_all(body);
        let mut all = Vec::new();
        let _ = stream.read_to_end(&mut all);
        let end = all.windows(4).position(|w| w == b"\r\n\r\n");
        let end = end.unwrap_or_else(|| panic!("no answer: {:?}", String::from_utf8_lossy(&all)));
        let head = String::from_utf8(all[..end].to_vec()).unwrap();
        Answer {
            status: head[9..12].parse().unwrap(),
            head,
            body: all[end + 4..].to_vec(),
        }
    }

    /// Calls `function` of `acme/fix`.
    fn call(&self, function: &str, args: &str) -> Answer {
        let line = format!("POST /functions/acme/fix/{function}");
        self.send(&line, JSON, args.as_bytes())
    }
}

#[test]
fn a_function_answers_a_request_and_stays_warm() {
    let Some(s) = server(never_paused()) else {
        return;
    };
    let first = s.call("Shout", r#"["hello"]"#);
    assert_eq!((first.status, first.text()), (200, "\"HELLO\"\n"));
    assert_eq!(first.header("content-type"), Some("application/json"));
    assert_eq!(first.header("gooey-instance"), Some("started"));
    let timing = first.header("server-timing").unwrap();
    let names: Vec<_> = timing
        .split(", ")
        .map(|t| t.split(';').next().unwrap())
        .collect();
    assert_eq!(names, ["wait", "start", "run"], "{timing}");

    let second = s.call("Shout", r#"["again"]"#);
    assert_eq!((second.status, second.text()), (200, "\"AGAIN\"\n"));
    assert_eq!(second.header("gooey-instance"), Some("warm"));
    // No arguments, with no body and no type for it.
    let none = s.send("POST /functions/acme/fix/Number", "", b"");
    assert_eq!((none.status, none.text()), (200, "7\n"));
    // An Id's slashes may be escaped, as a client's library may do.
    let escaped = s.send("POST /functions/acme%2Ffix/Shout", JSON, br#"["x"]"#);
    assert_eq!((escaped.status, escaped.text()), (200, "\"X\"\n"));
    // A function that says nothing of its arguments gets text, as from a page.
    let echo = s.call("Echo", r#"["a", 1.10, true]"#);
    assert_eq!(echo.text(), "\"a,1.10,true\"\n");
}

#[test]
fn a_connection_takes_more_than_one_call() {
    let Some(s) = server(never_paused()) else {
        return;
    };
    let mut stream = TcpStream::connect(s.address).unwrap();
    stream
        .set_read_timeout(Some(Duration::from_secs(60)))
        .unwrap();
    for word in ["one", "two"] {
        let body = format!("[\"{word}\"]");
        write!(
            stream,
            "POST /functions/acme/fix/Shout HTTP/1.1\r\nHost: localhost\r\n{JSON}Content-Length: {}\r\n\r\n{body}",
            body.len()
        )
        .unwrap();
        let wanted = format!("\r\n\r\n\"{}\"\n", word.to_uppercase());
        let mut got = Vec::new();
        while !got.ends_with(wanted.as_bytes()) {
            let mut some = [0; 1024];
            let n = stream.read(&mut some).unwrap();
            assert!(n > 0, "it closed after {:?}", String::from_utf8_lossy(&got));
            got.extend_from_slice(&some[..n]);
        }
    }
}

#[test]
fn every_kind_goes_in_and_comes_out() {
    let Some(s) = server(never_paused()) else {
        return;
    };
    for (function, given, wanted) in [
        ("SameText", r#""é\n\"""#, r#""é\n\"""#),
        ("SameInt", "9007199254740993", "9007199254740993"),
        ("SameInt", r#""9007199254740993""#, "9007199254740993"),
        ("SameBoolean", "true", "true"),
        ("SameFloat", "2.5", "2.5"),
        // Read in a hurry, it is ...432.
        ("SameFloat", "923.2778212588431", "923.2778212588431"),
        ("SameDuration", "1500000000", "1500000000"),
        ("SameColor", r##""#3366FF""##, r##""#3366ff""##),
        ("SameColor", "null", "null"),
        ("SameJSON", r#"{"b":1.10,"a":[]}"#, r#"{"b":1.10,"a":[]}"#),
    ] {
        let answer = s.call(function, &format!("[{given}]"));
        assert_eq!(answer.status, 200, "{function}: {}", answer.text());
        assert_eq!(answer.text().trim_end(), wanted, "{function}");
    }
    let dot = s.call("Dot", "[]");
    assert_eq!(dot.header("content-type"), Some("image/png"));
    assert!(dot.body.starts_with(b"\x89PNG\r\n"), "{:?}", dot.body);
    use base64::Engine as _;
    let sent = base64::engine::general_purpose::STANDARD.encode(&dot.body);
    assert_eq!(s.call("SameImage", &format!("[\"{sent}\"]")).body, dot.body);
}

#[test]
fn what_is_not_a_call_is_refused_and_says_why() {
    let Some(s) = server(never_paused()) else {
        return;
    };
    let says = |answer: Answer, status: u16, words: &str| {
        let (got, detail) = answer.problem();
        assert_eq!(got, status, "{detail}");
        assert!(detail.contains(words), "{detail:?} has no {words:?}");
    };
    // The grant decides, on each call.
    let shut = || s.send("POST /functions/acme/shut/Shout", JSON, b"[\"x\"]");
    says(shut(), 403, "not allowed to call the package \"acme/shut\"");
    says(shut(), 403, "not allowed to call the package \"acme/shut\"");

    // Whatever is wrong with the call too.
    let shut = s.send("POST /functions/acme/shut/Shout", JSON, b"[null]");
    says(shut, 403, "not allowed to call the package \"acme/shut\"");

    let to = |path: &str| s.send(&format!("POST {path}"), JSON, b"[]");
    says(to("/functions/acme/none/F"), 404, "acme/none");
    says(to("/functions/acme/fix/None"), 404, "None");
    says(to("/functions/acme"), 404, "/functions/PACKAGE/FUNCTION");
    says(to("/"), 404, "/functions");
    says(to("/functions/%ff/F"), 404, "/functions/PACKAGE/FUNCTION");

    let get = s.send("GET /functions/acme/fix/Number", "", b"");
    assert_eq!(get.header("allow"), Some("POST"));
    says(get, 405, "takes POST");
    says(s.send("DELETE /functions", "", b""), 405, "takes GET");

    says(s.call("Echo", "{}"), 400, "not a JSON array");
    says(s.call("Echo", "[1"), 400, "not a JSON array");
    says(
        s.call("SameInt", "[1.5]"),
        400,
        "argument 1 takes a whole number",
    );
    says(s.call("Echo", "[null]"), 400, "argument 1 takes a text");
    let plain = "Content-Type: text/plain\r\n";
    let form = s.send("POST /functions/acme/fix/Echo", plain, b"[]");
    says(form, 415, "application/json");
    let form = s.send("POST /functions/acme/fix/Echo", plain, b"");
    says(form, 415, "application/json");
    let none = s.send("POST /functions/acme/fix/None", JSON, b"[null]");
    says(none, 404, "None");
    let long = vec![b' '; (4 << 20) + 1];
    says(
        s.send("POST /functions/acme/fix/Echo", JSON, &long),
        413,
        "4194304",
    );
    for time in ["0", "-1", "soon", "1.5"] {
        let headers = format!("{JSON}Gooey-Timeout-Ms: {time}\r\n");
        let answer = s.send("POST /functions/acme/fix/Echo", &headers, b"[]");
        says(answer, 400, "Gooey-Timeout-Ms");
    }
}

/// A page of any site can make a browser on this machine send a request here.
#[test]
fn a_page_in_a_browser_calls_nothing() {
    let Some(s) = server(never_paused()) else {
        return;
    };
    let line = "POST /functions/acme/fix/Shout";
    for origin in ["https://evil.example", "null"] {
        let headers = format!("{JSON}Origin: {origin}\r\n");
        let (status, why) = s.send(line, &headers, b"[\"x\"]").problem();
        assert_eq!(status, 403, "{why}");
    }
    for host in ["Host: evil.example:7373\r\n", "Host: 10.0.0.1\r\n"] {
        let (status, why) = s.send_to(host, line, JSON, b"[\"x\"]").problem();
        assert_eq!(status, 403, "{why}");
        let list = s.send_to(host, "GET /functions", "", b"");
        assert_eq!(list.status, 403);
    }
    let list = s.send("GET /functions", "", b"");
    let list: serde_json::Value = serde_json::from_slice(&list.body).unwrap();
    let fix = &list["packages"][0];
    assert_eq!(fix["instances"], serde_json::json!({"warm": 0, "busy": 0}));
}

#[test]
fn a_function_that_fails_says_how() {
    let Some(s) = server(never_paused()) else {
        return;
    };
    let is = |answer: Answer, status: u16, words: &str| {
        let (got, detail) = answer.problem();
        assert_eq!(got, status, "{detail}");
        assert!(detail.contains(words), "{detail:?} has no {words:?}");
    };
    // Its own words, when it has some.
    is(s.call("Nap", "[\"soon\"]"), 422, "invalid duration");
    is(s.call("Wordy", "[]"), 400, "www");
    is(s.call("Panic", "[]"), 502, "");
    is(s.call("Exit", "[]"), 502, "");
    is(s.call("Hungry", "[]"), 502, "memory");
    is(s.call("Big", "[]"), 502, "");
    let begun = Instant::now();
    let headers = format!("{JSON}Gooey-Timeout-Ms: 300\r\n");
    for stuck in ["Loop", "Sleep"] {
        let answer = s.send(&format!("POST /functions/acme/fix/{stuck}"), &headers, b"");
        is(answer, 504, "in the call's time");
    }
    assert!(begun.elapsed() < Duration::from_secs(20));
    // None of them is in the way of the next.
    assert_eq!(s.call("Shout", "[\"ok\"]").text(), "\"OK\"\n");
}

#[test]
fn a_package_that_keeps_failing_is_paused_and_says_until_when() {
    let Some(s) = server(NodeLimits {
        failures: 2,
        pause: Duration::from_secs(30),
        ..NodeLimits::default()
    }) else {
        return;
    };
    for _ in 0..2 {
        assert_eq!(s.call("Panic", "[]").status, 502);
    }
    let paused = s.call("Shout", "[\"x\"]");
    let after: u64 = paused.header("retry-after").unwrap().parse().unwrap();
    assert!((1..=31).contains(&after), "{after}");
    let (status, detail) = paused.problem();
    assert_eq!(status, 503, "{detail}");
    let list = s.send("GET /functions", "", b"");
    let list: serde_json::Value = serde_json::from_slice(&list.body).unwrap();
    assert_eq!(list["packages"][0]["paused"], true);
}

#[test]
fn the_list_says_what_each_function_takes() {
    let Some(s) = server(never_paused()) else {
        return;
    };
    s.call("Shout", "[\"x\"]");
    let answer = s.send("GET /functions", "", b"");
    assert_eq!(answer.status, 200);
    let list: serde_json::Value = serde_json::from_slice(&answer.body).unwrap();
    let packages = list["packages"].as_array().unwrap();
    assert_eq!(packages.len(), 2);
    let fix = &packages[0];
    assert_eq!(fix["package"], "acme/fix");
    assert_eq!(fix["instances"], serde_json::json!({"warm": 1, "busy": 0}));
    let of = |name: &str| {
        let functions = fix["functions"].as_array().unwrap();
        functions
            .iter()
            .find(|f| f["name"] == name)
            .unwrap()
            .clone()
    };
    assert_eq!(
        of("SameInt"),
        serde_json::json!({"name": "SameInt", "takes": ["int"], "gives": "int"})
    );
    assert_eq!(of("Dot")["gives"], "image");
    // It says nothing of itself.
    assert_eq!(of("Shout")["takes"], serde_json::Value::Null);
}

#[test]
fn calls_run_side_by_side_and_end_before_the_server_does() {
    let Some(mut s) = server(never_paused()) else {
        return;
    };
    let busy = |s: &Server| {
        let list = s.send("GET /functions", "", b"");
        let list: serde_json::Value = serde_json::from_slice(&list.body).unwrap();
        list["packages"][0]["instances"]["busy"].as_u64().unwrap()
    };
    let until_busy = |s: &Server, wanted: u64| {
        let begun = Instant::now();
        while busy(s) != wanted {
            assert!(begun.elapsed() < Duration::from_secs(60), "never {wanted}");
            std::thread::sleep(Duration::from_millis(20));
        }
    };
    std::thread::scope(|scope| {
        let naps: Vec<_> = (0..4)
            .map(|n| {
                let s = &s;
                scope.spawn(move || s.call("Nap", &format!("[\"3s\", \"{n}\"]")))
            })
            .collect();
        until_busy(&s, 4);
        for (n, nap) in naps.into_iter().enumerate() {
            assert_eq!(nap.join().unwrap().text(), format!("\"{n}\"\n"));
        }
    });

    let address = s.address;
    let stop = s.stop.take();
    std::thread::scope(|scope| {
        let last = scope.spawn(|| s.call("Nap", "[\"1500ms\", \"last\"]"));
        until_busy(&s, 1);
        drop(stop);
        assert_eq!(last.join().unwrap().text(), "\"last\"\n");
    });
    s.thread.take().unwrap().join().unwrap();
    assert!(TcpStream::connect(address).is_err());
    // The drop has nothing left to end.
    s.thread = Some(std::thread::spawn(|| {}));
}
