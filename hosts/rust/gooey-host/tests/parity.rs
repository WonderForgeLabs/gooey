//! `str` and `sets` through their WASM builds give what they give
//! natively, and a document's WASM packages work end to end through the
//! player (`docs/specs/2026-12-21-gooey-packs-wasm.md` §9, §10). The
//! packs come from `GOOEY_PACKS_DIR` (`hosts/packs/build.sh`) and the
//! player from `GOOEY_PLAYER_WASM`. The same page also loads its packs
//! from a Gooey server (`docs/specs/2026-12-22-gooey-pack-registry.md`),
//! the test server in `support/registry.rs`.

mod support;

use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicUsize, Ordering};

use gooey_host::packs::PackHost;
use gooey_host::player::gooey::host::packs::{ArgShape, CallError, CallFailure, Host, Value};
use gooey_host::{Grant, MemoryOutputPipe, PackPolicy, PlayerOptions, run_player};
use sha2::{Digest, Sha256};
use support::registry::{Reply, TestRegistry, blob_path};

/// The path a variable names, or `None` (with a note) when the variable
/// is unset. With `CI` set, an unset variable fails the test instead.
fn built(var: &str, how: &str) -> Option<PathBuf> {
    match std::env::var_os(var) {
        Some(v) => Some(PathBuf::from(v)),
        None if std::env::var_os("CI").is_some() => panic!("{var} is unset; {how}"),
        None => {
            eprintln!("skipped: {var} is unset; {how}");
            None
        }
    }
}

/// The bytes of a pack that `hosts/packs/build.sh` built.
fn pack(name: &str) -> Option<Vec<u8>> {
    let dir = built("GOOEY_PACKS_DIR", "build hosts/packs/build.sh and set it")?;
    let path = dir.join(format!("{name}.wasm"));
    Some(std::fs::read(&path).unwrap_or_else(|e| panic!("reading {}: {e}", path.display())))
}

/// The bytes of the player component that `hosts/player/build.sh` built.
fn player() -> Option<Vec<u8>> {
    let path = built(
        "GOOEY_PLAYER_WASM",
        "build hosts/player/build.sh and set it",
    )?;
    Some(std::fs::read(&path).unwrap_or_else(|e| panic!("reading {}: {e}", path.display())))
}

/// A new empty directory, removed when dropped.
struct TempDir(PathBuf);

impl TempDir {
    fn new() -> TempDir {
        static N: AtomicUsize = AtomicUsize::new(0);
        let n = N.fetch_add(1, Ordering::Relaxed);
        let dir =
            std::env::temp_dir().join(format!("gooey-host-parity-{}-{n}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        TempDir(dir)
    }

    fn write(&self, name: &str, bytes: &[u8]) {
        std::fs::write(self.0.join(name), bytes).unwrap();
    }
}

impl Drop for TempDir {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

fn digest_of(bytes: &[u8]) -> String {
    let sum = Sha256::digest(bytes);
    let hex: String = sum.iter().map(|b| format!("{b:02x}")).collect();
    format!("sha256:{hex}")
}

fn repo(path: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../../..")
        .join(path)
}

fn read_repo(path: &str) -> String {
    let p = repo(path);
    std::fs::read_to_string(&p).unwrap_or_else(|e| panic!("reading {}: {e}", p.display()))
}

// The shared cases (handlers/*/testdata/parity.json, spec §9).

/// Runs every case of `cases` (a path under the repo's root) through the
/// pack `name`: a `load_error` case must fail `check` with exactly that
/// message, and any other must pass `check` and `call` to `text(want)`.
fn parity_cases(name: &str, cases: &str) {
    let Some(bytes) = pack(name) else { return };
    let dir = TempDir::new();
    dir.write("p.wasm", &bytes);
    let mut host = PackHost::new(dir.0.clone(), PackPolicy::default()).unwrap();
    host.load(name.into(), "p.wasm".into(), digest_of(&bytes))
        .unwrap_or_else(|e| panic!("loading {name}: {e:?}"));

    let file: serde_json::Value = serde_json::from_str(&read_repo(cases)).unwrap();
    let cases = file["cases"].as_array().expect("a cases array");
    assert!(!cases.is_empty(), "{name}: no cases");
    for case in cases {
        let label = case["name"].as_str().unwrap();
        let func = case["fn"].as_str().unwrap();
        let mut shapes = Vec::new();
        let mut values = Vec::new();
        for arg in case["args"].as_array().unwrap() {
            if let Some(lit) = arg.get("literal") {
                let lit = lit.as_str().unwrap();
                shapes.push(ArgShape::Literal(lit.into()));
                values.push(Value::Text(lit.into()));
            } else {
                shapes.push(ArgShape::Bound(arg["bound"].as_str().unwrap().into()));
                values.push(Value::Text(arg["text"].as_str().unwrap().into()));
            }
        }
        let checked = host.check(name.into(), func.into(), shapes);
        if let Some(want) = case.get("load_error") {
            let want = want.as_str().unwrap();
            match checked {
                Err(CallFailure::Pack(
                    CallError::UnknownFunction(m)
                    | CallError::BadArguments(m)
                    | CallError::Failed(m),
                )) => assert_eq!(m, want, "{name}: {label}"),
                other => panic!("{name}: {label}: check gave {other:?}, want the error {want:?}"),
            }
            continue;
        }
        if let Err(e) = checked {
            panic!("{name}: {label}: check failed: {e:?}");
        }
        let want = case["want"].as_str().unwrap();
        match host.call(name.into(), func.into(), values) {
            Ok(Value::Text(got)) => assert_eq!(got, want, "{name}: {label}"),
            other => panic!("{name}: {label}: call gave {other:?}, want text {want:?}"),
        }
    }
}

#[test]
fn str_parity_cases() {
    parity_cases("str", "handlers/str/testdata/parity.json");
}

#[test]
fn sets_parity_cases() {
    parity_cases("sets", "handlers/sets/testdata/parity.json");
}

// Pages through the player.

/// A `wasm` entry of a `<Gooey.Packages>` block.
fn entry(id: &str, source: &str, digest: &str) -> String {
    format!(r#"    <Package Id="{id}" Mode="wasm" Source="{source}" Digest="{digest}"/>"#)
}

/// The parity page with `entries` in a `<Gooey.Packages>` block where its
/// packages comment is, and with its prefixes pointed at `xmlns` (the
/// native Ids when `None`).
fn parity_page(entries: &[String], xmlns: Option<(&str, &str)>) -> String {
    let mut page = read_repo("hosts/packs/testdata/parity-page.gooey");
    if let Some((str_id, sets_id)) = xmlns {
        for (from, to) in [
            (r#"xmlns:str="gooey.dev/handlers/str""#, str_id),
            (r#"xmlns:sets="gooey.dev/handlers/sets""#, sets_id),
        ] {
            assert_eq!(
                page.matches(from).count(),
                1,
                "the parity page names {from} once"
            );
            let prefix = from.split('=').next().unwrap();
            page = page.replace(from, &format!(r#"{prefix}="{to}""#));
        }
    }
    let marker = "  <!-- packages -->";
    assert_eq!(
        page.matches(marker).count(),
        1,
        "the parity page has one packages comment"
    );
    let block = format!(
        "  <Gooey.Packages>\n{}\n  </Gooey.Packages>",
        entries.join("\n")
    );
    page.replace(marker, &block)
}

/// A directory holding `str.wasm` and `sets.wasm`, with their digests.
struct Packs {
    dir: TempDir,
    str_digest: String,
    sets_digest: String,
}

fn str_and_sets() -> Option<Packs> {
    let (str_wasm, sets_wasm) = (pack("str")?, pack("sets")?);
    let dir = TempDir::new();
    dir.write("str.wasm", &str_wasm);
    dir.write("sets.wasm", &sets_wasm);
    Some(Packs {
        dir,
        str_digest: digest_of(&str_wasm),
        sets_digest: digest_of(&sets_wasm),
    })
}

impl Packs {
    /// The parity page through the WASM builds, with `str_digest` as the
    /// digest its str entry declares.
    fn wasm_page(&self, str_digest: &str) -> String {
        parity_page(
            &[
                entry("gooey.dev/packs/str", "str.wasm", str_digest),
                entry("gooey.dev/packs/sets", "sets.wasm", &self.sets_digest),
            ],
            Some(("gooey.dev/packs/str", "gooey.dev/packs/sets")),
        )
    }
}

/// What a run of the player gave.
struct Run {
    code: i32,
    stdout: String,
    stderr: String,
}

/// Runs the player on `/<file>` in `dir` with `args` before it.
fn play(wasm: &[u8], dir: &Path, args: &[&str], file: &str) -> Run {
    play_with(wasm, dir, args, file, PackPolicy::default())
}

/// [`play`] under the pack policy `packs`.
fn play_with(wasm: &[u8], dir: &Path, args: &[&str], file: &str, packs: PackPolicy) -> Run {
    let out = MemoryOutputPipe::new(1 << 20);
    let err = MemoryOutputPipe::new(1 << 16);
    let mut argv: Vec<String> = vec!["player".into()];
    argv.extend(args.iter().map(|a| a.to_string()));
    argv.push(format!("/{file}"));
    let opts = PlayerOptions {
        args: argv,
        env: Vec::new(),
        dir: dir.to_path_buf(),
        processes: None,
        console_size: None,
        packs,
        view: None,
        stdin: None,
        stdout: Some(Box::new(out.clone())),
        stderr: Some(Box::new(err.clone())),
    };
    let code = run_player(wasm, opts).unwrap();
    Run {
        code,
        stdout: String::from_utf8_lossy(&out.contents()).into_owned(),
        stderr: String::from_utf8_lossy(&err.contents()).into_owned(),
    }
}

#[test]
fn the_parity_page_renders_the_same_through_wasm() {
    let (Some(wasm), Some(p)) = (player(), str_and_sets()) else {
        return;
    };
    p.dir
        .write("parity-page.gooey", p.wasm_page(&p.str_digest).as_bytes());
    let run = play(
        &wasm,
        &p.dir.0,
        &["--snapshot", "80x8"],
        "parity-page.gooey",
    );
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    assert_eq!(
        run.stdout,
        read_repo("hosts/packs/testdata/parity-page.txt")
    );
}

/// The WASM demo's pages (`hosts/demo`), with the digests its `build.sh`
/// fills in, draw what its `prove.py` looks for.
#[test]
fn the_demo_pages_render_through_wasm() {
    let (Some(wasm), Some(p), Some(fixture)) = (player(), str_and_sets(), pack("fixture")) else {
        return;
    };
    p.dir.write("fixture.wasm", &fixture);
    for (page, wants) in [
        (
            "page.gooey",
            &[
                "│Upper     WONDERFORGE ",
                "│Truncate  wonde… ",
                "│Has Nav   true ",
            ][..],
        ),
        (
            "sandbox.gooey",
            &[
                "good pack    STILL HERE\n",
                "loops        ERROR: loop:Loop: ",
                "panics       ERROR: panic:Panic: ",
                "eats memory  ERROR: hungry:Hungry: ",
            ],
        ),
    ] {
        let doc = read_repo(&format!("hosts/demo/{page}"))
            .replace("@STR@", &p.str_digest)
            .replace("@SETS@", &p.sets_digest)
            .replace("@FIXTURE@", &digest_of(&fixture));
        p.dir.write(page, doc.as_bytes());
        let run = play(&wasm, &p.dir.0, &["--snapshot", "100x20"], page);
        assert_eq!(run.code, 0, "{page}: stderr: {}", run.stderr);
        for want in wants {
            assert!(
                run.stdout.contains(want),
                "{page}: the screen\n{}\ndoes not hold {want:?}",
                run.stdout
            );
        }
    }
}

/// The sample pages `hosts/packs/build.sh` fills in draw through WASM what
/// they draw natively (`hosts/packs/samples_test.go`), and the one whose
/// digest is not its pack's does not open.
#[test]
fn the_sample_pages_render_through_wasm() {
    let (Some(wasm), Some(built)) = (
        player(),
        built("GOOEY_PACKS_DIR", "build hosts/packs/build.sh and set it"),
    ) else {
        return;
    };
    let golden = |page: &str| read_repo(&format!("hosts/packs/testdata/samples/{page}.txt"));
    let mut pages = Vec::new();
    for entry in std::fs::read_dir(repo("hosts/packs/testdata/samples")).unwrap() {
        let name = entry.unwrap().file_name().into_string().unwrap();
        pages.push(name.strip_suffix(".txt").expect("a screen").to_owned());
    }
    pages.retain(|p| p != "download"); // below, from a server
    assert!(!pages.is_empty(), "no sample screens");
    for page in &pages {
        let file = format!("{page}.gooey");
        let run = play(&wasm, &built, &["--snapshot", "100x24"], &file);
        assert_eq!(run.code, 0, "{page}: stderr: {}", run.stderr);
        assert_eq!(run.stdout, golden(page), "{page}");
    }

    let run = play(&wasm, &built, &["--check"], "tampered.gooey");
    assert_eq!(run.code, 1, "stderr: {}", run.stderr);
    let cipher = digest_of(&std::fs::read(built.join("cipher.wasm")).unwrap());
    assert!(run.stderr.contains(&cipher), "stderr: {}", run.stderr);

    // folder's pack reads files, and the page only asks for that.
    let run = play(&wasm, &built, &["--check"], "folder.gooey");
    assert_eq!(run.code, 1, "stderr: {}", run.stderr);
    assert!(run.stderr.contains("fs.wasm reads files"), "{}", run.stderr);
    let allowed = PackPolicy {
        grants: vec![Grant::parse(&format!("gooey.dev/packs/fs=fs:{}", built.display())).unwrap()],
        ..PackPolicy::default()
    };
    let run = play_with(
        &wasm,
        &built,
        &["--snapshot", "100x24"],
        "folder.gooey",
        allowed,
    );
    assert_eq!(run.code, 0, "folder: stderr: {}", run.stderr);
    assert!(
        run.stdout.contains("What is in this folder"),
        "{}",
        run.stdout
    );
    let run = play(&wasm, &built, &["--wants"], "folder.gooey");
    assert!(
        run.code == 0 && run.stdout.ends_with("\",\"access\":\"fs:.\"}]\n"),
        "{} {}",
        run.stdout,
        run.stderr
    );

    // download pins a pack on GitHub's registry; here it gets the pack of
    // this build, from a server of the test's own.
    let dates = std::fs::read(built.join("dates.wasm")).unwrap();
    let digest = digest_of(&dates);
    let server = TestRegistry::start(vec![(
        blob_path("wonderforgelabs/gooey-packs", &digest),
        Reply::ok(dates),
    )]);
    let page = std::fs::read_to_string(built.join("download.gooey")).unwrap();
    let from = "Source=\"gooey://ghcr.io/";
    let to = format!("Source=\"gooey://127.0.0.1:{}/", server.port());
    assert_eq!(page.matches(from).count(), 1, "download names one server");
    let (_, pinned) = page.split_once("Digest=\"").expect("a digest");
    let (pinned, _) = pinned.split_once('"').unwrap();
    let (dir, cache) = (TempDir::new(), TempDir::new());
    dir.write(
        "download.gooey",
        page.replace(from, &to).replace(pinned, &digest).as_bytes(),
    );
    let run = play_with(
        &wasm,
        &dir.0,
        &["--snapshot", "100x24"],
        "download.gooey",
        remote(&cache.0, false),
    );
    assert_eq!(run.code, 0, "download: stderr: {}", run.stderr);
    assert_eq!(run.stdout, golden("download"), "download");
}

/// The stocks page draws through its packs' WASM what it draws natively
/// (`hosts/packs/stocks/page_test.go`) once its one address is allowed, and
/// does not open before: a page can't allow itself the network.
#[test]
fn the_stocks_page_renders_through_wasm() {
    let (Some(wasm), Some(built)) = (
        player(),
        built("GOOEY_PACKS_DIR", "build hosts/packs/build.sh and set it"),
    ) else {
        return;
    };
    let args = ["--snapshot", "110x30"];
    let allow = "gooey.dev/packs/net=net:https://api.coingecko.com";
    let policy = PackPolicy {
        grants: vec![Grant::parse(allow).unwrap()],
        ..PackPolicy::default()
    };
    let run = play_with(&wasm, &built, &args, "stocks.gooey", policy);
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    assert_eq!(
        run.stdout,
        read_repo("hosts/packs/stocks/testdata/stocks.txt")
    );

    let run = play(&wasm, &built, &args, "stocks.gooey");
    assert_eq!(run.code, 1, "stdout: {}", run.stdout);
    assert!(
        run.stderr
            .contains("start gooey with --allow gooey.dev/packs/net=net:"),
        "stderr: {}",
        run.stderr
    );
}

#[test]
fn a_check_of_a_page_with_a_wasm_package_exits_zero() {
    let (Some(wasm), Some(p)) = (player(), str_and_sets()) else {
        return;
    };
    p.dir
        .write("parity-page.gooey", p.wasm_page(&p.str_digest).as_bytes());
    let run = play(&wasm, &p.dir.0, &["--check"], "parity-page.gooey");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
}

#[test]
fn a_digest_mismatch_fails_the_check_with_exit_one() {
    let (Some(wasm), Some(p)) = (player(), str_and_sets()) else {
        return;
    };
    let declared = format!("sha256:{}", "0".repeat(64));
    p.dir
        .write("parity-page.gooey", p.wasm_page(&declared).as_bytes());
    let run = play(&wasm, &p.dir.0, &["--check"], "parity-page.gooey");
    assert_eq!(run.code, 1, "stderr: {}", run.stderr);
    for digest in [&declared, &p.str_digest] {
        assert!(
            run.stderr.contains(digest.as_str()),
            "stderr {:?} does not name {digest}",
            run.stderr
        );
    }
}

#[test]
fn a_native_id_fails_the_check_and_loads_nothing() {
    let (Some(wasm), Some(p)) = (player(), str_and_sets()) else {
        return;
    };
    // A wrong digest, so a read of str.wasm would fail with a digest
    // mismatch that names it.
    let declared = format!("sha256:{}", "0".repeat(64));
    let page = parity_page(
        &[entry("gooey.dev/handlers/str", "str.wasm", &declared)],
        None,
    );
    p.dir.write("parity-page.gooey", page.as_bytes());
    let run = play(&wasm, &p.dir.0, &["--check"], "parity-page.gooey");
    assert_eq!(run.code, 1, "stderr: {}", run.stderr);
    assert!(
        run.stderr.contains("gooey.dev/handlers/str"),
        "stderr {:?} does not name the Id",
        run.stderr
    );
    assert!(
        !run.stderr.contains("str.wasm"),
        "stderr {:?} names the pack's file: it was read",
        run.stderr
    );
}

// The parity page from a Gooey server.

/// A test server holding `str.wasm` as `gooey/str` and `sets.wasm` as
/// `gooey/sets`, each at its blob path. `str_digest` is the digest the
/// str blob is served under, so a wrong one serves str's bytes under it.
fn serve(p: &Packs, str_digest: &str) -> TestRegistry {
    let read = |name: &str| std::fs::read(p.dir.0.join(name)).unwrap();
    TestRegistry::start(vec![
        (
            blob_path("gooey/str", str_digest),
            Reply::ok(read("str.wasm")),
        ),
        (
            blob_path("gooey/sets", &p.sets_digest),
            Reply::ok(read("sets.wasm")),
        ),
    ])
}

/// The parity page with its packages on the server at `port`, the str
/// entry declaring `str_digest`.
fn remote_page(p: &Packs, port: u16, str_digest: &str) -> String {
    parity_page(
        &[
            entry(
                "gooey.dev/packs/str",
                &format!("gooey://127.0.0.1:{port}/gooey/str"),
                str_digest,
            ),
            entry(
                "gooey.dev/packs/sets",
                &format!("gooey://127.0.0.1:{port}/gooey/sets"),
                &p.sets_digest,
            ),
        ],
        Some(("gooey.dev/packs/str", "gooey.dev/packs/sets")),
    )
}

/// A remote policy over the cache at `cache`.
fn remote(cache: &Path, offline: bool) -> PackPolicy {
    PackPolicy {
        remote: true,
        offline,
        cache_dir: Some(cache.to_path_buf()),
        ..PackPolicy::default()
    }
}

/// A directory holding only the parity page `page`, whose packs are remote.
fn page_dir(page: &str) -> TempDir {
    let dir = TempDir::new();
    dir.write("parity-page.gooey", page.as_bytes());
    dir
}

#[test]
fn the_parity_page_renders_the_same_from_a_server() {
    let (Some(wasm), Some(p)) = (player(), str_and_sets()) else {
        return;
    };
    let server = serve(&p, &p.str_digest);
    let doc = page_dir(&remote_page(&p, server.port(), &p.str_digest));
    let cache = TempDir::new();
    let run = play_with(
        &wasm,
        &doc.0,
        &["--snapshot", "80x8"],
        "parity-page.gooey",
        remote(&cache.0, false),
    );
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    assert_eq!(
        run.stdout,
        read_repo("hosts/packs/testdata/parity-page.txt")
    );
}

#[test]
fn a_warm_cache_checks_offline_through_the_player() {
    let (Some(wasm), Some(p)) = (player(), str_and_sets()) else {
        return;
    };
    let server = serve(&p, &p.str_digest);
    let doc = page_dir(&remote_page(&p, server.port(), &p.str_digest));
    let cache = TempDir::new();
    let run = play_with(
        &wasm,
        &doc.0,
        &["--check"],
        "parity-page.gooey",
        remote(&cache.0, false),
    );
    assert_eq!(run.code, 0, "online, stderr: {}", run.stderr);

    drop(server);
    let run = play_with(
        &wasm,
        &doc.0,
        &["--check"],
        "parity-page.gooey",
        remote(&cache.0, true),
    );
    assert_eq!(run.code, 0, "offline, stderr: {}", run.stderr);
}

#[test]
fn a_remote_digest_mismatch_fails_the_check_naming_the_url() {
    let (Some(wasm), Some(p)) = (player(), str_and_sets()) else {
        return;
    };
    let declared = format!("sha256:{}", "0".repeat(64));
    let server = serve(&p, &declared);
    let doc = page_dir(&remote_page(&p, server.port(), &declared));
    let cache = TempDir::new();
    let run = play_with(
        &wasm,
        &doc.0,
        &["--check"],
        "parity-page.gooey",
        remote(&cache.0, false),
    );
    assert_eq!(run.code, 1, "stderr: {}", run.stderr);
    let want = format!("gooey://127.0.0.1:{}/gooey/str has digest", server.port());
    assert!(
        run.stderr.contains(&want),
        "stderr {:?} does not hold {want:?}",
        run.stderr
    );
}

/// A directory holding `fixture.wasm` and a page `page.gooey` reaching it
/// as `fx`, whose body is `texts`, one `<Text>` each.
fn fixture_page(texts: &[&str]) -> Option<TempDir> {
    let body: String = texts
        .iter()
        .map(|t| format!("    <Text>{t}</Text>\n"))
        .collect();
    fixture_doc("", &body)
}

/// A directory holding `fixture.wasm` and a page `page.gooey` reaching it
/// as `fx`, with `decls` before its `<VStack>` and `body` inside it.
fn fixture_doc(decls: &str, body: &str) -> Option<TempDir> {
    let bytes = pack("fixture")?;
    let dir = TempDir::new();
    dir.write("fixture.wasm", &bytes);
    let page = format!(
        r#"<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x" xmlns:fx="gooey.dev/packs/fixture">
  <Gooey.Packages>
{}
  </Gooey.Packages>
{decls}  <VStack>
{body}  </VStack>
</Gooey>
"#,
        entry(
            "gooey.dev/packs/fixture",
            "fixture.wasm",
            &digest_of(&bytes)
        )
    );
    dir.write("page.gooey", page.as_bytes());
    Some(dir)
}

#[test]
fn typed_values_cross_through_the_player() {
    let Some(wasm) = player() else { return };
    let Some(dir) = fixture_page(&[
        "{{fx:Number}}",
        "{{fx:SameInt `-9`}}",
        "{{fx:SameBoolean `true`}}",
        "{{fx:SameFloat `0.25`}}",
        "{{fx:SameDuration `90s`}}",
        "{{fx:SameColor `#0af`}}",
        "{{fx:SameJSON `[1]`}}",
    ]) else {
        return;
    };
    let run = play(&wasm, &dir.0, &["--snapshot", "100x7"], "page.gooey");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    assert_eq!(run.stdout, "7\n-9\ntrue\n0.25\n1m30s\n#00aaff\n[1]\n");
}

/// A picture a pack draws fills its Image: in cells, with half blocks.
#[test]
fn a_pack_draws_the_picture_of_an_image() {
    let Some(wasm) = player() else { return };
    let Some(dir) = fixture_doc(
        "",
        "    <Image Src=\"{{fx:Dot}}\" Cols=\"4\" Rows=\"2\" HAlign=\"Start\"/>\n    <Text>under it</Text>\n",
    ) else {
        return;
    };
    let run = play(&wasm, &dir.0, &["--snapshot", "20x3"], "page.gooey");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    assert_eq!(run.stdout, "▀▀▀▀\n▀▀▀▀\nunder it\n");
}

#[test]
fn a_panic_in_a_pack_renders_as_an_error_and_the_player_keeps_running() {
    let Some(wasm) = player() else { return };
    let Some(dir) = fixture_page(&["{{fx:Panic}}", "{{fx:Echo `ok`}}"]) else {
        return;
    };
    let run = play(&wasm, &dir.0, &["--snapshot", "100x3"], "page.gooey");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    let lines: Vec<&str> = run.stdout.lines().collect();
    assert!(
        lines
            .iter()
            .any(|l| l.starts_with("ERROR: fx:Panic: the pack trapped:")),
        "no line of the screen starts with the trap:\n{}",
        run.stdout
    );
    assert!(
        lines.contains(&"ok"),
        "no line of the screen reads ok:\n{}",
        run.stdout
    );
}

#[test]
fn a_panic_message_with_controls_reaches_the_screen_escaped() {
    let Some(wasm) = player() else { return };
    let Some(dir) = fixture_page(&["{{fx:PanicControls}}"]) else {
        return;
    };
    let run = play(&wasm, &dir.0, &["--snapshot", "400x2"], "page.gooey");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    // The pack panics with ESC [2J CR "forged".
    let want = r"; stderr: panic: \x1b[2J\x0dforged";
    assert!(
        run.stdout.contains(want),
        "the screen\n{:?}\ndoes not hold {want:?}",
        run.stdout
    );
    for raw in ['\x1b', '\r'] {
        assert!(
            !run.stdout.contains(raw) && !run.stderr.contains(raw),
            "{raw:?} reached the player's output raw: stdout {:?}, stderr {:?}",
            run.stdout,
            run.stderr
        );
    }
}

/// The fixture's `Controls` result: OSC 52 (set the clipboard), an 8-bit
/// CSI (clear the screen) and a CR before `forged`. Each is a piece of it
/// that no frame the renderer writes holds on its own.
#[cfg(unix)]
const CONTROLS: [&str; 4] = ["\x1b]52;", "\x07", "\u{9b}", "\rforged"];

#[test]
fn a_pack_result_with_controls_reaches_the_snapshot_escaped() {
    let Some(wasm) = player() else { return };
    let Some(dir) = fixture_page(&["{{fx:Controls}}"]) else {
        return;
    };
    let run = play(&wasm, &dir.0, &["--snapshot", "100x2"], "page.gooey");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    assert!(
        run.stdout.contains("forged"),
        "the snapshot {:?} does not hold the result",
        run.stdout
    );
    if let Some(c) = run.stdout.chars().find(|&c| c != '\n' && c.is_control()) {
        panic!("{c:?} reached the snapshot raw: {:?}", run.stdout);
    }
}

/// Keys the test sends to the player, as a stdin stream; the end of the
/// channel is the end of input (the same stream as `player.rs`'s).
#[cfg(unix)]
struct Keys(tokio::sync::mpsc::UnboundedReceiver<Vec<u8>>);

#[cfg(unix)]
impl tokio::io::AsyncRead for Keys {
    fn poll_read(
        mut self: std::pin::Pin<&mut Self>,
        cx: &mut std::task::Context<'_>,
        out: &mut tokio::io::ReadBuf<'_>,
    ) -> std::task::Poll<std::io::Result<()>> {
        self.0.poll_recv(cx).map(|key| {
            if let Some(key) = key {
                out.put_slice(&key); // each key is a few bytes
            }
            Ok(())
        })
    }
}

/// What a run of a page on a terminal gave: the exit code, every byte
/// written to the terminal, and stderr.
#[cfg(unix)]
struct Screen {
    code: i32,
    terminal: String,
    stderr: String,
}

/// Runs the player on `/page.gooey` in `dir` on a 100x6 terminal. Once
/// the terminal shows `first` it sends `keys`, and once it shows `last`
/// it quits with ctrl+c. It fails, with the terminal and stderr, when
/// either never appears.
#[cfg(unix)]
fn run_page(wasm: &[u8], dir: &Path, first: &str, keys: &[u8], last: &str) -> Screen {
    use std::sync::atomic::AtomicBool;
    use std::time::{Duration, Instant};

    // The first frame is the readiness signal. A key sent earlier is not
    // lost (the player reads it at its first poll), but a wait that gives
    // up in silence sends the keys, and then ctrl+c, before the page is
    // up, and judges a run that has not started. The first frame comes
    // after wasmtime compiles the player component, and under the
    // parallel suite that took more than two minutes (eight players at
    // once on a 20-core machine, measured 2026-12-22).
    const STARTUP: Duration = Duration::from_secs(600);
    // After the first frame the keys' effect is a frame away.
    const ACTED: Duration = Duration::from_secs(60);

    let screen = MemoryOutputPipe::new(1 << 20);
    let err = MemoryOutputPipe::new(1 << 16);
    let (tx, rx) = tokio::sync::mpsc::unbounded_channel();
    let exited = AtomicBool::new(false);
    let shown = |s: &str| String::from_utf8_lossy(&screen.contents()).contains(s);
    // Whether `s` appeared before `d` passed or the player exited.
    let wait_for = |s: &str, d: Duration| {
        let end = Instant::now() + d;
        while !shown(s) && !exited.load(Ordering::SeqCst) && Instant::now() < end {
            std::thread::sleep(Duration::from_millis(20));
        }
        shown(s)
    };
    let opts = PlayerOptions {
        args: vec!["player".into(), "/page.gooey".into()],
        env: vec![
            ("COLUMNS".into(), "100".into()),
            ("LINES".into(), "6".into()),
        ],
        dir: dir.to_path_buf(),
        processes: None,
        console_size: None,
        packs: PackPolicy::default(),
        view: None,
        stdin: Some(wasmtime_wasi::cli::AsyncStdinStream::new(Keys(rx))),
        stdout: Some(Box::new(screen.clone())),
        stderr: Some(Box::new(err.clone())),
    };
    let (code, waited) = std::thread::scope(|s| {
        // The thread owns `tx`, so its end is the end of input too.
        let waiter = s.spawn(move || {
            if !wait_for(first, STARTUP) {
                return Err(format!("{first:?} never appeared"));
            }
            if !keys.is_empty() {
                let _ = tx.send(keys.to_vec()); // the player may be gone
            }
            let acted = wait_for(last, ACTED);
            let _ = tx.send(b"\x03".to_vec()); // ctrl+c quits
            if acted {
                Ok(())
            } else {
                Err(format!("{last:?} never appeared after the keys"))
            }
        });
        let code = run_player(wasm, opts).unwrap();
        exited.store(true, Ordering::SeqCst);
        (code, waiter.join().unwrap())
    });
    let run = Screen {
        code,
        terminal: String::from_utf8_lossy(&screen.contents()).into_owned(),
        stderr: String::from_utf8_lossy(&err.contents()).into_owned(),
    };
    if let Err(e) = waited {
        panic!(
            "{e}: the terminal {:?}; stderr: {}",
            run.terminal, run.stderr
        );
    }
    run
}

/// A pack's text result reaches the terminal through the renderer, which
/// must draw its controls, not send them (gooey#672). The renderer's fix
/// is PR #673, which this line does not hold yet. Until
/// `render/controls.go` (#673's) is in the tree, the test skips while the
/// result still arrives raw, and fails once it does not: then #673 came
/// in some other way, and the gate below is to go.
#[cfg(unix)] // Keys needs tokio, a unix-only dependency
#[test]
fn a_pack_result_with_controls_never_reaches_the_terminal_raw() {
    let Some(wasm) = player() else { return };
    let Some(dir) = fixture_page(&["[{{fx:Controls}}]"]) else {
        return;
    };
    let run = run_page(&wasm, &dir.0, "forged]", b"", "forged]");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    assert!(
        run.terminal.contains("forged]"),
        "the result never reached the terminal: {:?}; stderr: {}",
        run.terminal,
        run.stderr
    );
    let raw: Vec<&str> = CONTROLS
        .into_iter()
        .filter(|c| run.terminal.contains(c))
        .collect();
    if !repo("render/controls.go").exists() {
        if !raw.is_empty() {
            eprintln!(
                "skipped: the renderer sends a pack's controls raw ({raw:?}) until PR #673 (gooey#672) is in this line"
            );
            return;
        }
        panic!(
            "a pack's controls no longer reach the terminal, but render/controls.go (PR #673) is not in the tree: drop this test's #673 gate"
        );
    }
    assert!(
        raw.is_empty(),
        "{raw:?} reached the terminal raw: {:?}",
        run.terminal
    );
}

/// An event function runs through WASM end to end: the click runs
/// `Shout` in the pack and its result reaches the screen.
#[cfg(unix)] // Keys needs tokio, a unix-only dependency
#[test]
fn an_event_function_delivers_its_result_through_wasm() {
    let Some(wasm) = player() else { return };
    let Some(dir) = fixture_doc(
        "  <x:Property Name=\"Said\" Type=\"string\" Default=\"unsaid\"/>\n",
        "    <Button Content=\"shout\" Click=\"{{fx:Shout `hi-there` | into .Said}}\"/>\n    <Text>{{.Said}}</Text>\n",
    ) else {
        return;
    };
    // The first frame gives the button focus; space clicks it.
    let run = run_page(&wasm, &dir.0, "unsaid", b" ", "HI-THERE");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    assert!(
        run.terminal.contains("HI-THERE"),
        "Shout's result never reached the screen: {:?}; stderr: {}",
        run.terminal,
        run.stderr
    );
}

/// A click whose function waits holds up nothing: a second click's result
/// is on the screen before the first's.
#[cfg(unix)] // Keys needs tokio, a unix-only dependency
#[test]
fn a_page_goes_on_while_an_event_function_waits() {
    let Some(wasm) = player() else { return };
    let Some(dir) = fixture_doc(
        "  <x:Property Name=\"Slow\" Type=\"string\" Default=\"unsaid\"/>\n  <x:Property Name=\"Quick\" Type=\"string\"/>\n",
        "    <Button Content=\"nap\" Click=\"{{fx:Nap `3s` `NAPPED` | into .Slow}}\"/>\n    <Button Content=\"shout\" Click=\"{{fx:Shout `hi-there` | into .Quick}}\"/>\n    <Text>{{.Slow}}</Text>\n    <Text>{{.Quick}}</Text>\n",
    ) else {
        return;
    };
    // Space clicks the first button, tab goes to the second.
    let run = run_page(&wasm, &dir.0, "unsaid", b" \t ", "NAPPED");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    let quick = run.terminal.find("HI-THERE");
    let slow = run.terminal.find("NAPPED");
    assert!(
        quick.is_some() && quick < slow,
        "the second click's result is at {quick:?}, the first's at {slow:?}: {:?}",
        run.terminal
    );
}
