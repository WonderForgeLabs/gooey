//! The pack of `hosts/functions` in each language, called over HTTP after a
//! restart, and drawn on one page. It prints what each call took.

use std::io::{BufRead, BufReader, Read, Write};
use std::net::TcpStream;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

use gooey_host::{MemoryOutputPipe, PlayerOptions, run_player};

/// Each package, and what its `Greet` says it is written in.
const LANGUAGES: [(&str, &str); 5] = [
    ("rust", "Rust"),
    ("typescript", "TypeScript"),
    ("python", "Python"),
    ("csharp", "C#"),
    ("go", "Go"),
];

/// Far above what a first call takes, on a busy machine too: it is there to
/// tell a start from a compile, which takes seconds. The design's goal is
/// 5 ms, and 20 ms for C#.
const LOOSE: Duration = Duration::from_millis(500);

/// `None` (with a note) when `GOOEY_FUNCTIONS_DIR` is unset; with `CI` set,
/// that fails instead.
fn built() -> Option<PathBuf> {
    let dir = std::env::var_os("GOOEY_FUNCTIONS_DIR");
    if dir.is_none() {
        assert!(
            std::env::var_os("CI").is_none(),
            "GOOEY_FUNCTIONS_DIR is unset"
        );
        eprintln!(
            "skipped: GOOEY_FUNCTIONS_DIR is unset; build hosts/functions/build.sh and set it"
        );
    }
    dir.map(PathBuf::from)
}

/// The per-user directories of these runs, removed when it drops.
struct Home(PathBuf);

impl Drop for Home {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

/// `gooey serve hello.gooey`. It ends when this drops.
struct Served {
    child: Child,
    address: String,
    /// From its start until it answers.
    ready: Duration,
}

impl Served {
    fn start(home: &Path, dir: &Path) -> Served {
        let begun = Instant::now();
        let mut child = Command::new(env!("CARGO_BIN_EXE_gooey"))
            .args(["serve", "--listen", "127.0.0.1:0"])
            .arg(dir.join("hello.gooey"))
            .env("HOME", home)
            .env("XDG_CACHE_HOME", home.join("cache"))
            .env("XDG_CONFIG_HOME", home.join("config"))
            .env("LOCALAPPDATA", home.join("cache"))
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .spawn()
            .unwrap();
        let mut out = BufReader::new(child.stdout.take().unwrap());
        let mut said = String::new();
        while !said.ends_with("ctrl+c stops this.\n") {
            assert!(
                out.read_line(&mut said).unwrap() > 0,
                "it ended after {said:?}"
            );
        }
        let after = said.split_once("http://").unwrap().1;
        Served {
            child,
            address: after.split_once('/').unwrap().0.to_owned(),
            ready: begun.elapsed(),
        }
    }

    /// Calls a function with one text: the instance that answered, the time
    /// of the whole request, and the text.
    fn call(&self, function: &str, text: &str) -> (String, Duration, String) {
        let mut stream = TcpStream::connect(&self.address).unwrap();
        stream.set_nodelay(true).unwrap();
        let body = serde_json::to_string(&[text]).unwrap();
        let request = format!(
            "POST /functions/hello/{function} HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\
             Content-Type: application/json\r\nContent-Length: {}\r\n\r\n{body}",
            body.len()
        );
        let begun = Instant::now();
        stream.write_all(request.as_bytes()).unwrap();
        let mut all = String::new();
        stream.read_to_string(&mut all).unwrap();
        let took = begun.elapsed();
        let (head, body) = all.split_once("\r\n\r\n").unwrap();
        assert!(head.starts_with("HTTP/1.1 200 "), "{function}: {all}");
        let instance = head.split_once("gooey-instance: ").unwrap().1;
        let instance = instance.lines().next().unwrap().to_owned();
        (instance, took, serde_json::from_str(body).unwrap())
    }
}

impl Drop for Served {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

#[test]
fn a_function_in_each_language_answers_after_a_restart() {
    let Some(dir) = built() else {
        return;
    };
    let home = std::env::temp_dir().join(format!("gooey-functions-{}", std::process::id()));
    std::fs::create_dir_all(&home).unwrap();
    let home = Home(home);
    // The first start compiles the packs, and keeps what it made.
    let first = Served::start(&home.0, &dir).ready;
    let s = Served::start(&home.0, &dir);
    println!(
        "started in {first:.1?} with nothing compiled, and again in {:.1?}",
        s.ready
    );
    println!("{:<12}{:>12}{:>12}", "", "first call", "warm call");
    for (package, language) in LANGUAGES {
        let greet = format!("{package}/Greet");
        let (instance, cold, said) = s.call(&greet, "gooey");
        assert_eq!(said, format!("Hello gooey, from {language}"));
        assert_eq!(instance, "started", "{language}");
        let mut warm: Vec<_> = (0..20)
            .map(|_| {
                let (instance, took, _) = s.call(&greet, "gooey");
                assert_eq!(instance, "warm", "{language}");
                took
            })
            .collect();
        warm.sort();
        let warm = warm[warm.len() / 2];
        let ms = |d: Duration| format!("{:.2} ms", d.as_secs_f64() * 1000.0);
        println!("{language:<12}{:>12}{:>12}", ms(cold), ms(warm));
        assert!(cold < LOOSE, "{language}'s first call took {cold:?}");
        // Text of more than one byte a letter, both ways.
        let (_, _, back) = s.call(&format!("{package}/Reverse"), "añ🙂z");
        assert_eq!(back, "z🙂ña", "{language}");
    }
}

/// The same file is a page.
#[test]
fn the_same_packs_draw_on_one_page() {
    let Some(dir) = built() else {
        return;
    };
    let player = std::fs::read(env!("GOOEY_PLAYER_WASM")).unwrap();
    let (out, err) = (
        MemoryOutputPipe::new(1 << 20),
        MemoryOutputPipe::new(1 << 20),
    );
    let snapshot = ["gooey", "--snapshot", "60x14", "/hello.gooey"];
    let code = run_player(
        &player,
        PlayerOptions {
            args: snapshot.map(Into::into).into(),
            env: Vec::new(),
            dir,
            processes: None,
            console_size: None,
            packs: Default::default(),
            view: None,
            stdin: Some(gooey_host::terminal::no_input()),
            stdout: Some(Box::new(out.clone())),
            stderr: Some(Box::new(err.clone())),
        },
    );
    let error = String::from_utf8_lossy(&err.contents()).into_owned();
    assert_eq!(code.unwrap(), 0, "{error}");
    let page = String::from_utf8(out.contents().to_vec()).unwrap();
    for (_, language) in LANGUAGES {
        let line = format!("Hello gooey, from {language}");
        assert!(page.contains(&line), "{line:?} is not in\n{page}");
    }
    assert!(page.contains("and backwards: yeoog"), "{page}");
}
