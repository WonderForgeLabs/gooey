//! `str` and `sets` through their WASM builds give what they give
//! natively, and a document's WASM packages work end to end through the
//! player (`docs/specs/2026-12-21-gooey-packs-wasm.md` §9, §10). The
//! packs come from `GOOEY_PACKS_DIR` (`hosts/packs/build.sh`) and the
//! player from `GOOEY_PLAYER_WASM`.

use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicUsize, Ordering};

use gooey_host::packs::PackHost;
use gooey_host::player::gooey::host::packs::{ArgShape, CallError, CallFailure, Host, Value};
use gooey_host::{MemoryOutputPipe, PackPolicy, PlayerOptions, run_player};
use sha2::{Digest, Sha256};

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
        packs: PackPolicy::default(),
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
    let page = parity_page(
        &[entry("gooey.dev/handlers/str", "str.wasm", &p.str_digest)],
        None,
    );
    p.dir.write("parity-page.gooey", page.as_bytes());
    // Unreadable, so a read of it would fail with an error that names it.
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let path = p.dir.0.join("str.wasm");
        std::fs::set_permissions(&path, std::fs::Permissions::from_mode(0o000)).unwrap();
    }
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

/// A directory holding `fixture.wasm` and a page `page.gooey` reaching it
/// as `fx`, whose body is `texts`, one `<Text>` each.
fn fixture_page(texts: &[&str]) -> Option<TempDir> {
    let bytes = pack("fixture")?;
    let dir = TempDir::new();
    dir.write("fixture.wasm", &bytes);
    let body: String = texts
        .iter()
        .map(|t| format!("    <Text>{t}</Text>\n"))
        .collect();
    let page = format!(
        r#"<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:fx="gooey.dev/packs/fixture">
  <Gooey.Packages>
{}
  </Gooey.Packages>
  <VStack>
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
fn a_non_text_result_renders_as_an_error_through_the_player() {
    let Some(wasm) = player() else { return };
    let Some(dir) = fixture_page(&["{{fx:Number}}"]) else {
        return;
    };
    let run = play(&wasm, &dir.0, &["--snapshot", "100x3"], "page.gooey");
    assert_eq!(run.code, 0, "stderr: {}", run.stderr);
    let want = "ERROR: fx:Number: the pack returned int; markup takes text";
    assert!(
        run.stdout.contains(want),
        "the screen\n{}\ndoes not hold {want:?}",
        run.stdout
    );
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
