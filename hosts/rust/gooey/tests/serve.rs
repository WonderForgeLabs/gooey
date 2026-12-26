//! `gooey serve`, run as a program and called over HTTP.

use std::io::{BufRead, BufReader, Read, Write};
use std::net::TcpStream;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

/// A scratch directory with a page of packs, removed when it drops.
struct Page {
    dir: PathBuf,
    file: PathBuf,
}

impl Drop for Page {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.dir);
    }
}

/// A page that declares `packs`, `acme/<name>` each, in a
/// `<Gooey.Packages>` with `attributes`. `None` (with a note) when
/// `GOOEY_PACKS_DIR` is unset; with `CI` set, that fails instead.
fn page(name: &str, attributes: &str, packs: &[&str]) -> Option<Page> {
    use sha2::Digest;
    let Some(from) = std::env::var_os("GOOEY_PACKS_DIR") else {
        assert!(std::env::var_os("CI").is_none(), "GOOEY_PACKS_DIR is unset");
        eprintln!("skipped: GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it");
        return None;
    };
    let dir = std::env::temp_dir().join(format!("gooey-serve-cli-{}-{name}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    let (mut declared, mut names) = (String::new(), String::new());
    for pack in packs {
        let bytes = std::fs::read(Path::new(&from).join(format!("{pack}.wasm"))).unwrap();
        std::fs::write(dir.join(format!("{pack}.wasm")), &bytes).unwrap();
        let digest = sha2::Sha256::digest(&bytes);
        let digest: String = digest.iter().map(|b| format!("{b:02x}")).collect();
        names += &format!(r#" xmlns:{pack}="acme/{pack}""#);
        declared += &format!(
            r#"<Package Id="acme/{pack}" Mode="wasm" Source="{pack}.wasm" Digest="sha256:{digest}"/>"#
        );
    }
    let text = format!(
        "<Gooey{names}><Gooey.Packages{attributes}>{declared}</Gooey.Packages><Text>x</Text></Gooey>"
    );
    let file = dir.join("page.gooey");
    std::fs::write(&file, text).unwrap();
    Some(Page { dir, file })
}

/// `gooey serve ARGS… FILE` with the per-user directories in `home`.
fn serve(home: &Path, args: &[&str], file: &Path) -> Command {
    let mut command = Command::new(env!("CARGO_BIN_EXE_gooey"));
    command
        .args(["serve", "--listen", "127.0.0.1:0"])
        .args(args)
        .arg(file)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .env("HOME", home)
        .env("XDG_CACHE_HOME", home.join("cache"))
        .env("XDG_CONFIG_HOME", home.join("config"))
        .env("APPDATA", home.join("config"))
        .env("LOCALAPPDATA", home.join("cache"));
    command
}

/// A server that said where it is. It ends when this drops.
struct Served {
    child: Child,
    /// What it printed, up to its last line.
    said: String,
    /// `127.0.0.1:PORT`.
    address: String,
}

impl Served {
    fn start(page: &Page, args: &[&str]) -> Served {
        let mut child = serve(&page.dir, args, &page.file).spawn().unwrap();
        let mut out = BufReader::new(child.stdout.take().unwrap());
        let mut said = String::new();
        while !said.ends_with("ctrl+c stops this.\n") {
            if out.read_line(&mut said).unwrap() == 0 {
                let mut err = String::new();
                child
                    .stderr
                    .take()
                    .unwrap()
                    .read_to_string(&mut err)
                    .unwrap();
                panic!("it ended after {said:?}, with {err:?}");
            }
        }
        let after = said.split_once("http://").unwrap().1;
        let address = after.split_once('/').unwrap().0.to_owned();
        Served {
            child,
            said,
            address,
        }
    }

    /// The status, the headers and the body.
    fn call(&self, function: &str, args: &str) -> (u16, String, String) {
        let to = format!("POST /functions/acme/{function}");
        self.send(&to, &self.address, args)
    }

    fn send(&self, to: &str, host: &str, args: &str) -> (u16, String, String) {
        let mut stream = TcpStream::connect(&self.address).unwrap();
        stream
            .set_read_timeout(Some(Duration::from_secs(60)))
            .unwrap();
        write!(
            stream,
            "{to} HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\
             Content-Type: application/json\r\nContent-Length: {}\r\n\r\n{args}",
            args.len()
        )
        .unwrap();
        let mut all = String::new();
        stream.read_to_string(&mut all).unwrap();
        let (head, body) = all.split_once("\r\n\r\n").unwrap();
        (
            head[9..12].parse().unwrap(),
            head.to_lowercase(),
            body.trim_end().into(),
        )
    }
}

impl Drop for Served {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

/// Why `gooey serve` did not start, and its exit code.
fn refused(page: &Page, args: &[&str]) -> (Option<i32>, String) {
    let out = serve(&page.dir, args, &page.file).output().unwrap();
    assert_eq!(String::from_utf8_lossy(&out.stdout), "");
    (out.status.code(), String::from_utf8(out.stderr).unwrap())
}

#[test]
fn the_functions_of_a_page_answer_over_http() {
    let Some(page) = page("answers", "", &["str", "fixture"]) else {
        return;
    };
    let s = Served::start(&page, &["--warm", "acme/str=1"]);
    assert!(s.address.starts_with("127.0.0.1:"), "{}", s.said);
    for says in [
        "acme/str\n",
        "    Upper\n",
        "acme/fixture\n",
        "curl --json '[",
    ] {
        assert!(s.said.contains(says), "{says:?} is not in {}", s.said);
    }
    let (status, head, body) = s.call("str/Upper", "[\"hello\"]");
    assert_eq!((status, &body[..]), (200, "\"HELLO\""));
    assert!(head.contains("gooey-instance: warm"), "{head}");
    // As `gooey serve` writes a name in the line to try.
    assert_eq!(s.call("str/%55pper", "[\"a\"]").2, "\"A\"");
    let (status, _, list) = s.send("GET /functions", &s.address, "");
    assert_eq!(status, 200);
    assert!(list.contains(r#""package":"acme/str""#), "{list}");
    let (status, _, _) = s.send("GET /functions", "evil.example", "");
    assert_eq!(status, 403);
    // The other one was not wanted warm.
    let (status, head, _) = s.call("fixture/Number", "[]");
    assert_eq!(status, 200);
    assert!(head.contains("gooey-instance: started"), "{head}");
}

/// What a page cannot give its packs, a web request does not either.
#[test]
fn a_pack_may_do_what_it_was_allowed_and_no_more() {
    let Some(page) = page("allowed", "", &["env"]) else {
        return;
    };
    // It asks for what it is not given, so it is not loaded either.
    let (code, err) = refused(&page, &[]);
    assert_eq!(code, Some(1), "{err}");
    assert!(err.contains("--allow acme/env=env:NAME"), "{err}");
    assert!(!err.contains("LoadError"), "{err}");

    let s = Served::start(&page, &["--allow", "acme/env=env:HOME"]);
    let (status, _, body) = s.call("env/Get", "[\"HOME\"]");
    let home: String = serde_json::from_str(&body).unwrap();
    assert_eq!((status, Path::new(&home)), (200, &*page.dir));
    let (status, _, body) = s.call("env/Get", "[\"PATH\"]");
    // The pack's own check of its arguments says it.
    assert_eq!(status, 400, "{body}");
    assert!(body.contains("allowed: HOME"), "{body}");
}

/// Strict mode is about packs that call packs. A page that asks for it is
/// served all the same.
#[test]
fn a_strict_page_is_served() {
    let Some(page) = page("strict", r#" Strict="true""#, &["str"]) else {
        return;
    };
    let s = Served::start(&page, &["--clean", "acme/str"]);
    for _ in 0..2 {
        let (status, head, body) = s.call("str/Upper", "[\"a\"]");
        assert_eq!((status, &body[..]), (200, "\"A\""));
        assert!(head.contains("gooey-instance: started"), "{head}");
    }
}

#[test]
fn what_cannot_be_served_is_said_at_once() {
    let Some(page) = page("refused", "", &["str"]) else {
        return;
    };
    let (code, err) = refused(&page, &["--warm", "acme/none=1"]);
    assert_eq!(code, Some(1), "{err}");
    assert!(err.contains("no WASM package acme/none"), "{err}");

    std::fs::write(page.dir.join("str.wasm"), "other bytes").unwrap();
    let (code, err) = refused(&page, &[]);
    assert_eq!(code, Some(1), "{err}");
    assert!(err.contains("acme/str"), "{err}");

    std::fs::write(&page.file, "<Gooey><Text>x</Text></Gooey>").unwrap();
    let (code, err) = refused(&page, &[]);
    assert_eq!(code, Some(1), "{err}");
    assert!(err.contains("declares no WASM package"), "{err}");

    std::fs::write(&page.file, "<Gooey><Gooey.Packages>").unwrap();
    let (code, err) = refused(&page, &[]);
    assert_eq!(code, Some(1), "{err}");
    assert!(err.contains("markup: XML syntax error"), "{err}");
}

/// Nobody outside this machine gets in, whatever is asked for.
#[test]
fn another_address_is_refused() {
    let Some(page) = page("address", "", &["str"]) else {
        return;
    };
    let out = Command::new(env!("CARGO_BIN_EXE_gooey"))
        .args(["serve", "--listen", "0.0.0.0:0"])
        .arg(&page.file)
        .output()
        .unwrap();
    let err = String::from_utf8_lossy(&out.stderr);
    assert_eq!(out.status.code(), Some(1), "{err}");
    assert!(err.contains("other machines"), "{err}");
}

#[cfg(unix)]
#[test]
fn a_signal_stops_it_with_its_programs() {
    let Some(page) = page("signal", "", &["exec"]) else {
        return;
    };
    for signal in [libc::SIGINT, libc::SIGTERM] {
        // It writes for as long as it runs.
        let beat = page.dir.join(format!("beat-{signal}"));
        let script = page.dir.join(format!("beat-{signal}.sh"));
        let shown = beat.display();
        let code = format!("while :; do echo >> '{shown}'; sleep 0.05; done");
        std::fs::write(&script, code).unwrap();
        let allow = format!("acme/exec=exec:beat=sh {}", script.display());
        let mut s = Served::start(&page, &["--allow", &allow]);
        let mut call = TcpStream::connect(&s.address).unwrap();
        let args = r#"["beat"]"#;
        write!(
            call,
            "POST /functions/acme/exec/Run HTTP/1.1\r\nHost: {}\r\n\
             Content-Type: application/json\r\nContent-Length: {}\r\n\r\n{args}",
            s.address,
            args.len()
        )
        .unwrap();
        let beats = || std::fs::metadata(&beat).map_or(0, |m| m.len());
        let end = Instant::now() + Duration::from_secs(60);
        while beats() == 0 {
            assert!(Instant::now() < end, "the program did not start");
            std::thread::sleep(Duration::from_millis(10));
        }
        // SAFETY: the child is ours and has not been waited for.
        unsafe { libc::kill(s.child.id() as libc::pid_t, signal) };
        let ended = s.child.wait().unwrap();
        assert_eq!(ended.code(), Some(0), "signal {signal}");
        let after = beats();
        std::thread::sleep(Duration::from_millis(500));
        assert_eq!(beats(), after, "signal {signal}: the program still runs");
    }
}
