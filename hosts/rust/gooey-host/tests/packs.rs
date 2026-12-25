//! `PackHost` against the built packs (`hosts/packs/build.sh`, read from
//! `GOOEY_PACKS_DIR`) and the player component (`GOOEY_PLAYER_WASM`):
//! loading, the load errors, and every way a call fails
//! (`docs/specs/2026-12-21-gooey-packs-wasm.md` §6.2, §7).

use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::{Duration, Instant};

use gooey_host::packs::{PackHost, PackTrace};
use gooey_host::player::gooey::host::packs::{
    ArgShape, CallError, CallFailure, DigestMismatch, Host, LoadError, Value,
};
use gooey_host::player::gooey::pack::types::{Color, Kind, Positions, Signature};
use gooey_host::{Grant, PackLimits, PackPolicy};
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

/// A pack that `hosts/packs/build.sh` built.
fn pack_file(name: &str) -> Option<PathBuf> {
    let dir = built("GOOEY_PACKS_DIR", "build hosts/packs/build.sh and set it")?;
    Some(dir.join(format!("{name}.wasm")))
}

/// The player component that `hosts/player/build.sh` built.
fn player_file() -> Option<PathBuf> {
    built(
        "GOOEY_PLAYER_WASM",
        "build hosts/player/build.sh and set it",
    )
}

/// A new empty directory, removed when dropped.
struct TempDir(PathBuf);

impl TempDir {
    fn new() -> TempDir {
        static N: AtomicUsize = AtomicUsize::new(0);
        let n = N.fetch_add(1, Ordering::Relaxed);
        let dir = std::env::temp_dir().join(format!("gooey-host-packs-{}-{n}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        TempDir(dir)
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

/// A directory holding `component` as `p.wasm`, its digest, and a host
/// rooted there.
struct Setup {
    dir: TempDir,
    digest: String,
    host: PackHost,
}

fn setup_file(component: &Path, policy: PackPolicy) -> Setup {
    let bytes =
        std::fs::read(component).unwrap_or_else(|e| panic!("reading {}: {e}", component.display()));
    setup_bytes(&bytes, policy)
}

fn setup_bytes(bytes: &[u8], policy: PackPolicy) -> Setup {
    let dir = TempDir::new();
    std::fs::write(dir.0.join("p.wasm"), bytes).unwrap();
    let host = PackHost::new(dir.0.clone(), policy).unwrap();
    Setup {
        digest: digest_of(bytes),
        dir,
        host,
    }
}

/// A hand-written pack whose `describe` lists `functions` entries: the
/// first two are `F` and `G` (value), the rest are blank. `call` asks for 10,000 more
/// pages of memory, ignores the refusal and returns `text("ok")`; `check`
/// traps.
fn raw_pack(functions: usize) -> Vec<u8> {
    let wat = RAW_PACK.replace("FUNCTIONS", &functions.to_string());
    wat::parse_str(&wat).expect("the raw pack's WAT")
}

/// [`raw_pack`], keeping the canonical ABI's rule for its answers as Rust and
/// JavaScript packs do: each lives until the export's `post-return`, which
/// then overwrites it. `check` answers with an error instead of trapping, and
/// it exports `signatures`, which types `G`.
fn freeing_pack(functions: usize) -> String {
    // The answers' bytes, kept out of reach at 8192 and copied down for each.
    let fresh = "(memory.copy (i32.const 0) (i32.const 8192) (i32.const 1024))";
    let mut wat = RAW_PACK.replace("FUNCTIONS", &functions.to_string());
    for (was, now) in [
        ("(data (i32.const 16)", "(data (i32.const 8208)".to_string()),
        ("(data (i32.const 64)", "(data (i32.const 8256)".to_string()),
        (
            "(data (i32.const 96)",
            // At 200 the entry: "G" at 222, two kinds at 220, a float.
            r#"(data (i32.const 8392) "\de\00\00\00\01\00\00\00\dc\00\00\00\02\00\00\00\03")
            (data (i32.const 8412) "\01\06G")
            (data (i32.const 8288)"#
                .to_string(),
        ),
        (
            "(func (export \"describe\") (result i32)",
            format!(
                "(func (export \"free\") (param i32)
                  (memory.fill (i32.const 0) (i32.const 0xff) (i32.const 1024)))
                (func (export \"signatures\") (result i32) {fresh}
                  (i32.store (i32.const 0) (i32.const 200))
                  (i32.store (i32.const 4) (i32.const 1))
                  (i32.const 0))
                (func (export \"describe\") (result i32) {fresh}"
            ),
        ),
        (
            "(export \"call-error\" (type $err' (eq $err)))))",
            r#"(export "call-error" (type $err' (eq $err)))
            (type $kind (enum "text" "int" "boolean" "float" "duration" "color" "json" "image"))
            (export "kind" (type $kind' (eq $kind)))
            (type $sig (record (field "name" string) (field "parameters" (list $kind'))
              (field "returns" $kind')))
            (export "signature" (type $sig' (eq $sig)))))
          (alias export $types "signature" (type $signature))"#
                .to_string(),
        ),
        (
            "(export \"gooey:pack/functions@0.1.0\" (instance $functions))",
            r#"(export "gooey:pack/functions@0.1.0" (instance $functions))
          (func $signatures (result (list $signature))
            (canon lift (core func $i "signatures") (memory (core memory $i "memory")) (realloc (core func $i "realloc"))))
          (instance $typed (export "signatures" (func $signatures)))
          (export "gooey:pack/signatures@0.1.0" (instance $typed))"#
                .to_string(),
        ),
        (
            "(param i32 i32 i32 i32) (result i32) unreachable)",
            format!(
                "(param i32 i32 i32 i32) (result i32) {fresh}
                  (i32.store8 (i32.const 128) (i32.const 1))
                  (i32.store8 (i32.const 132) (i32.const 1))
                  (i32.store (i32.const 136) (i32.const 96))
                  (i32.store (i32.const 140) (i32.const 2))
                  (i32.const 128))"
            ),
        ),
        ("(drop (memory.grow (i32.const 10000)))", fresh.to_string()),
        (
            "(realloc (core func $i \"realloc\"))",
            "(realloc (core func $i \"realloc\")) (post-return (core func $i \"free\"))"
                .to_string(),
        ),
    ] {
        assert!(wat.contains(was), "RAW_PACK has no {was}");
        wat = wat.replace(was, &now);
    }
    wat
}

/// [`raw_pack`]'s component. It imports only the type-only
/// `gooey:pack/types@0.1.0` and exports `gooey:pack/functions@0.1.0`,
/// as a Go pack does. Its memory is 16 MiB, room for a million entries.
const RAW_PACK: &str = r#"(component
  (import "gooey:pack/types@0.1.0" (instance $types
    (type $color (record (field "set" bool) (field "red" u8) (field "green" u8) (field "blue" u8)))
    (export "color" (type $color' (eq $color)))
    (type $value (variant (case "text" string) (case "int" s64) (case "boolean" bool)
      (case "float" f64) (case "duration" s64) (case "color" $color') (case "json" string)
      (case "image" (list u8))))
    (export "value" (type $value' (eq $value)))
    (type $arg (variant (case "literal" string) (case "bound" string)))
    (export "arg-shape" (type $arg' (eq $arg)))
    (type $pos (flags "value" "event"))
    (export "positions" (type $pos' (eq $pos)))
    (type $info (record (field "name" string) (field "positions" $pos')))
    (export "function-info" (type $info' (eq $info)))
    (type $err (variant (case "unknown-function" string) (case "bad-arguments" string) (case "failed" string)))
    (export "call-error" (type $err' (eq $err)))))
  (alias export $types "value" (type $value))
  (alias export $types "arg-shape" (type $arg-shape))
  (alias export $types "function-info" (type $function-info))
  (alias export $types "call-error" (type $call-error))
  (core module $m
    (memory (export "memory") 256)
    (global $next (mut i32) (i32.const 1048576))
    (func (export "realloc") (param i32 i32 i32 i32) (result i32)
      (local $p i32)
      (local.set $p (i32.and
        (i32.add (global.get $next) (i32.sub (local.get 2) (i32.const 1)))
        (i32.xor (i32.sub (local.get 2) (i32.const 1)) (i32.const -1))))
      (global.set $next (i32.add (local.get $p) (local.get 3)))
      (local.get $p))
    (data (i32.const 16) "\40\00\00\00\01\00\00\00\01\00\00\00\41\00\00\00\01\00\00\00\01")
    (data (i32.const 64) "FG")
    (data (i32.const 96) "ok")
    (func (export "describe") (result i32)
      (i32.store (i32.const 0) (i32.const 16))
      (i32.store (i32.const 4) (i32.const FUNCTIONS))
      (i32.const 0))
    (func (export "check") (param i32 i32 i32 i32) (result i32) unreachable)
    (func (export "call") (param i32 i32 i32 i32) (result i32)
      (drop (memory.grow (i32.const 10000)))
      (i32.store8 (i32.const 128) (i32.const 0))
      (i32.store8 (i32.const 136) (i32.const 0))
      (i32.store (i32.const 144) (i32.const 96))
      (i32.store (i32.const 148) (i32.const 2))
      (i32.const 128)))
  (core instance $i (instantiate $m))
  (func $describe (result (list $function-info))
    (canon lift (core func $i "describe") (memory (core memory $i "memory")) (realloc (core func $i "realloc"))))
  (func $check (param "name" string) (param "args" (list $arg-shape)) (result (result (error $call-error)))
    (canon lift (core func $i "check") (memory (core memory $i "memory")) (realloc (core func $i "realloc"))))
  (func $call (param "name" string) (param "args" (list $value)) (result (result $value (error $call-error)))
    (canon lift (core func $i "call") (memory (core memory $i "memory")) (realloc (core func $i "realloc"))))
  (instance $functions
    (export "describe" (func $describe))
    (export "check" (func $check))
    (export "call" (func $call)))
  (export "gooey:pack/functions@0.1.0" (instance $functions)))"#;

fn setup(pack: &str, policy: PackPolicy) -> Option<Setup> {
    Some(setup_file(&pack_file(pack)?, policy))
}

fn limits(f: impl FnOnce(&mut PackLimits)) -> PackPolicy {
    let mut policy = PackPolicy::default();
    f(&mut policy.limits);
    policy
}

impl Setup {
    fn load(&mut self, id: &str) -> Result<Vec<(String, Positions)>, LoadError> {
        let digest = self.digest.clone();
        self.host
            .load(id.into(), "p.wasm".into(), digest)
            .map(|fs| fs.into_iter().map(|f| (f.name, f.positions)).collect())
    }

    /// The fixture, loaded as `fx`.
    fn fx(mut self) -> Setup {
        self.load("fx").expect("loading the fixture");
        self
    }

    fn call(&mut self, name: &str, args: &[&str]) -> Result<Value, CallFailure> {
        let args = args.iter().map(|a| Value::Text(a.to_string())).collect();
        self.host.call("fx".into(), name.into(), args)
    }

    fn start(&mut self, name: &str, args: &[&str]) -> Result<u64, CallFailure> {
        let args = args.iter().map(|a| Value::Text(a.to_string())).collect();
        self.host.start("fx".into(), name.into(), args)
    }

    /// The next event calls that end.
    fn ended(&mut self) -> Vec<(u64, Result<Value, CallFailure>)> {
        let end = Instant::now() + Duration::from_secs(60);
        loop {
            let done = self.host.finished();
            if !done.is_empty() {
                return done.into_iter().map(|d| (d.call, d.answer)).collect();
            }
            assert!(Instant::now() < end, "no event call ended");
            std::thread::sleep(Duration::from_millis(5));
        }
    }

    /// One event call, start to end.
    fn event(&mut self, name: &str, args: &[&str]) -> Result<Value, CallFailure> {
        let call = self.start(name, args)?;
        let mut done = self.ended();
        assert_eq!((done.len(), done[0].0), (1, call));
        done.remove(0).1
    }
}

/// Asserts that `got` prints as `want` does: the bindings' types derive
/// `Debug`, not `PartialEq`.
#[track_caller]
fn same<T: std::fmt::Debug>(got: T, want: T) {
    assert_eq!(format!("{got:?}"), format!("{want:?}"));
}

fn text(r: Result<Value, CallFailure>) -> String {
    match r {
        Ok(Value::Text(t)) => t,
        other => panic!("want a text result, got {other:?}"),
    }
}

fn json(r: Result<Value, CallFailure>) -> String {
    match r {
        Ok(Value::Json(t)) => t,
        other => panic!("want a JSON result, got {other:?}"),
    }
}

/// Every kind of value reaches a pack and comes back as it was, and one a
/// function does not take is the pack's error.
#[test]
fn every_kind_of_value_crosses_and_comes_back() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    let signatures = s.host.signatures("fx".into());
    let color = Color {
        set: true,
        red: 1,
        green: 2,
        blue: 3,
    };
    let values = [
        ("SameText", Value::Text("wörld".into())),
        ("SameInt", Value::Int(i64::MIN)),
        ("SameBoolean", Value::Boolean(true)),
        ("SameFloat", Value::Float(-0.5)),
        ("SameDuration", Value::Duration(1_500_000_000)),
        ("SameColor", Value::Color(color)),
        ("SameJSON", Value::Json(r#"[{"a":1}]"#.into())),
        ("SameImage", Value::Image(vec![0, 159, 255])),
    ];
    for (name, value) in &values {
        let signature = signatures.iter().find(|s| s.name == *name).unwrap();
        let kind = format!("{:?}", signature.returns).to_lowercase();
        assert!(
            kind.ends_with(&name["Same".len()..].to_lowercase()),
            "{kind}"
        );
        same(&signature.parameters, &vec![signature.returns]);
        let got = s
            .host
            .call("fx".into(), (*name).into(), vec![value.clone()]);
        same(got, Ok(value.clone()));
    }
    same(
        s.call("SameInt", &["7"]),
        Err(CallFailure::Pack(CallError::BadArguments(
            "argument 1 is text; SameInt takes int".into(),
        ))),
    );
    assert!(!signatures.iter().any(|s| s.name == "Echo"));
    assert!(s.host.signatures("none".into()).is_empty());
}

#[test]
fn the_limits_admit_every_built_pack() {
    type Field = fn(&mut PackLimits) -> &mut usize;
    let fields: [(&str, Field); 3] = [
        ("instances", |l| &mut l.instances),
        ("memories", |l| &mut l.memories),
        ("tables", |l| &mut l.tables),
    ];
    for pack in ["str", "sets", "fixture"] {
        let Some(path) = pack_file(pack) else { return };
        let loads = |policy: PackPolicy| setup_file(&path, policy).load("p").is_ok();
        assert!(loads(PackPolicy::default()), "{pack} under the defaults");
        for (name, field) in fields {
            let default = *field(&mut PackLimits::default());
            // The smallest value it loads under, by bisection: it loads
            // under `hi` and not under `lo`.
            let (mut lo, mut hi) = (None::<usize>, default);
            while lo.map_or(0, |l| l + 1) < hi {
                let mid = lo.map_or(0, |l| (l + hi) / 2);
                if loads(limits(|l| *field(l) = mid)) {
                    hi = mid;
                } else {
                    lo = Some(mid);
                }
            }
            eprintln!("{pack} needs {name}: {hi} (default {default})");
            assert!(
                default >= 2 * hi,
                "{pack} needs {hi} {name}; the default {default} is less than twice that"
            );
        }
    }
}

#[test]
fn a_store_count_limit_is_enforced() {
    let cases: [(PackPolicy, &str); 3] = [
        (limits(|l| l.instances = 1), "1 instances"),
        (limits(|l| l.memories = 0), "0 memories"),
        (limits(|l| l.tables = 0), "0 tables"),
    ];
    for (policy, what) in cases {
        let Some(mut s) = setup("fixture", policy) else {
            return;
        };
        same(
            s.load("fx"),
            Err(LoadError::Invalid(format!(
                "p.wasm needs more than {what} to start"
            ))),
        );
    }
}

#[test]
fn loads_the_fixture_and_describes_it() {
    let Some(mut s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let fns = s.load("fx").unwrap();
    let names: Vec<&str> = fns.iter().map(|(n, _)| n.as_str()).collect();
    for want in [
        "Echo", "Picky", "Wordy", "Number", "Big", "Mojibake", "Loop", "Sleep", "Panic", "Hungry",
        "Exit", "Random", "Shout", "Nap", "Peek",
    ] {
        assert!(names.contains(&want), "{want} is not in {names:?}");
    }
    for (name, positions) in &fns {
        let want = if name.starts_with("Same") || name == "Dot" {
            Positions::VALUE | Positions::EVENT
        } else if ["Shout", "Nap", "Peek", "Liar"].contains(&name.as_str()) {
            Positions::EVENT
        } else {
            Positions::VALUE
        };
        assert_eq!(*positions, want, "{name}'s positions");
    }
    assert_eq!(text(s.call("Echo", &["a", "b"])), "a,b");
}

#[test]
fn check_errors_come_back_as_the_packs_own() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    same(
        s.host.check(
            "fx".into(),
            "Picky".into(),
            vec![ArgShape::Bound("X".into())],
        ),
        Err(CallFailure::Pack(CallError::BadArguments(
            "Picky takes literals only, got .X".into(),
        ))),
    );
    same(
        s.host.check(
            "fx".into(),
            "Echo".into(),
            vec![ArgShape::Literal("a".into())],
        ),
        Ok(()),
    );
    let limit = PackLimits::default().message_bytes;
    same(
        s.host.check("fx".into(), "Wordy".into(), Vec::new()),
        Err(CallFailure::Pack(CallError::BadArguments(
            "w".repeat(limit) + "…",
        ))),
    );
}

#[test]
fn a_wrong_digest_is_a_digest_mismatch_naming_both() {
    let Some(mut s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let declared = format!("sha256:{}", "0".repeat(64));
    same(
        s.host.load("fx".into(), "p.wasm".into(), declared.clone()),
        Err(LoadError::DigestMismatch(DigestMismatch {
            declared,
            actual: s.digest.clone(),
        })),
    );
}

#[test]
fn a_malformed_digest_is_invalid() {
    let Some(mut s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    same(
        s.host
            .load("fx".into(), "p.wasm".into(), "sha256:ABC".into()),
        Err(LoadError::Invalid(
            "digest sha256:ABC must be sha256: and 64 lowercase hex digits".into(),
        )),
    );
}

#[test]
fn a_missing_file_is_not_found() {
    let dir = TempDir::new();
    let mut host = PackHost::new(dir.0.clone(), PackPolicy::default()).unwrap();
    same(
        host.load("fx".into(), "p.wasm".into(), digest_of(b"")),
        Err(LoadError::NotFound(
            "p.wasm: no such file in the document's root".into(),
        )),
    );
}

#[test]
fn a_non_component_file_is_invalid() {
    let dir = TempDir::new();
    std::fs::write(dir.0.join("p.wasm"), "not wasm").unwrap();
    let mut host = PackHost::new(dir.0.clone(), PackPolicy::default()).unwrap();
    match host.load("fx".into(), "p.wasm".into(), digest_of(b"not wasm")) {
        Err(LoadError::Invalid(m)) => assert!(
            m.starts_with("p.wasm is not a WebAssembly component: "),
            "{m}"
        ),
        other => panic!("want invalid, got {other:?}"),
    }
}

#[test]
fn a_too_large_file_is_invalid() {
    let dir = TempDir::new();
    std::fs::write(dir.0.join("p.wasm"), "not wasm").unwrap();
    std::fs::write(dir.0.join("q.wasm"), "not wasm!").unwrap();
    let mut host = PackHost::new(dir.0.clone(), limits(|l| l.component_bytes = 8)).unwrap();
    same(
        host.load("fx".into(), "q.wasm".into(), digest_of(b"not wasm!")),
        Err(LoadError::Invalid(
            "q.wasm is 9 bytes; a pack may be at most 8".into(),
        )),
    );
    // At the limit it is read, and fails as what it is.
    assert!(matches!(
        host.load("fx".into(), "p.wasm".into(), digest_of(b"not wasm")),
        Err(LoadError::Invalid(m)) if m.starts_with("p.wasm is not a WebAssembly component")
    ));
}

#[test]
fn a_source_outside_the_directory_is_refused() {
    let Some(mut s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    for source in [
        "../p.wasm",
        "/p.wasm",
        "//p.wasm",
        "a//p.wasm",
        "./p.wasm",
        "a/../p.wasm",
        "",
    ] {
        same(
            s.host.load("fx".into(), source.into(), s.digest.clone()),
            Err(LoadError::Refused(format!(
                "{source}: a pack's Source must be a path relative to the document's root"
            ))),
        );
    }
    #[cfg(unix)]
    {
        let outside = TempDir::new();
        std::fs::copy(s.dir.0.join("p.wasm"), outside.0.join("out.wasm")).unwrap();
        std::os::unix::fs::symlink(outside.0.join("out.wasm"), s.dir.0.join("link.wasm")).unwrap();
        same(
            s.host
                .load("fx".into(), "link.wasm".into(), s.digest.clone()),
            Err(LoadError::Refused(
                "link.wasm: a pack's Source must name a file inside the document's root".into(),
            )),
        );
    }
}

#[cfg(unix)]
#[test]
fn a_fifo_is_not_a_regular_file() {
    let dir = TempDir::new();
    let path =
        std::ffi::CString::new(dir.0.join("p.wasm").into_os_string().into_encoded_bytes()).unwrap();
    // SAFETY: `path` is a NUL-terminated path that outlives the call.
    assert_eq!(unsafe { libc::mkfifo(path.as_ptr(), 0o600) }, 0);
    let mut host = PackHost::new(dir.0.clone(), PackPolicy::default()).unwrap();
    let start = Instant::now();
    same(
        host.load("fx".into(), "p.wasm".into(), digest_of(b"")),
        Err(LoadError::Invalid("p.wasm is not a regular file".into())),
    );
    assert!(start.elapsed() < Duration::from_secs(1));
    // A directory is not one either.
    std::fs::create_dir(dir.0.join("d.wasm")).unwrap();
    same(
        host.load("fx".into(), "d.wasm".into(), digest_of(b"")),
        Err(LoadError::Invalid("d.wasm is not a regular file".into())),
    );
}

#[test]
fn a_refused_policy_loads_nothing() {
    let policy = PackPolicy {
        wasm: false,
        ..PackPolicy::default()
    };
    let Some(mut s) = setup("fixture", policy) else {
        return;
    };
    same(
        s.load("fx"),
        Err(LoadError::Refused(
            "this host does not grant WASM packages".into(),
        )),
    );
}

/// The trace gets one line per load, check and call, in order, with the
/// fuel of those that ran the pack; text in a line has its controls
/// escaped, so a pack or a page cannot add a line of its own.
#[test]
fn a_trace_is_told_of_every_crossing() {
    let lines = std::sync::Arc::new(std::sync::Mutex::new(Vec::new()));
    let sink = lines.clone();
    let policy = PackPolicy {
        trace: Some(PackTrace::new(move |e| {
            sink.lock().unwrap().push(e.to_string());
        })),
        ..PackPolicy::default()
    };
    let Some(s) = setup("fixture", policy) else {
        return;
    };
    let mut s = s.fx();
    s.host
        .check(
            "fx".into(),
            "Echo".into(),
            vec![ArgShape::Bound("A".into())],
        )
        .unwrap();
    assert_eq!(text(s.call("Echo", &["a\nb"])), "a\nb");
    s.call("Loop", &[]).unwrap_err();
    // No such package: no pack code ran, so no fuel.
    s.host.call("none".into(), "F".into(), vec![]).unwrap_err();
    assert_eq!(text(s.event("Shout", &["hey"])), "HEY");
    s.host.start("none".into(), "F".into(), vec![]).unwrap_err();

    let lines = lines.lock().unwrap();
    let starts = [
        r#"load "fx" "p.wasm" "sha256:"#,
        r#"check "fx" "Echo" [ArgShape::Bound("A")] -> Ok(()) fuel="#,
        r#"call "fx" "Echo" [Value::Text("a\nb")] -> Ok(Value::Text("a\nb")) fuel="#,
        r#"call "fx" "Loop" [] -> Err("#,
        r#"call "none" "F" [] -> Err("#,
        r#"event "fx" "Shout" [Value::Text("hey")] -> Ok(Value::Text("HEY")) fuel="#,
        r#"event "none" "F" [] -> Err("#,
    ];
    assert_eq!(lines.len(), starts.len(), "{lines:#?}");
    for (line, start) in lines.iter().zip(starts) {
        assert!(line.starts_with(start), "{line:?} does not start {start:?}");
        assert!(!line.contains('\n'), "{line:?} is more than one line");
    }
    let all = PackLimits::default().call_fuel;
    assert!(
        lines[3].ends_with(&format!(" fuel={all}")),
        "a loop uses all of its fuel: {:?}",
        lines[3]
    );
    assert!(!lines[4].contains("fuel="), "{:?}", lines[4]);
}

#[test]
fn too_many_packages_are_invalid() {
    let Some(mut s) = setup("fixture", limits(|l| l.packages = 2)) else {
        return;
    };
    s.load("a").unwrap();
    s.load("b").unwrap();
    same(
        s.load("c"),
        Err(LoadError::Invalid(
            "a document may load at most 2 WASM packages".into(),
        )),
    );
}

/// A component compiled for a load that fails still counts toward
/// `packages` (Ruling 17), so reloads cannot compile and cache an
/// unbounded number of them.
#[test]
fn a_component_compiled_for_a_failed_load_counts_toward_packages() {
    let (Some(player), Some(fixture)) = (player_file(), pack_file("fixture")) else {
        return;
    };
    let mut s = setup_file(&player, limits(|l| l.packages = 1));
    match s.load("refused") {
        Err(LoadError::ForbiddenImport(_)) => {}
        other => panic!("want forbidden-import, got {other:?}"),
    }
    let bytes = std::fs::read(&fixture).unwrap();
    std::fs::write(s.dir.0.join("q.wasm"), &bytes).unwrap();
    same(
        s.host
            .load("fx".into(), "q.wasm".into(), digest_of(&bytes))
            .map(|_| ()),
        Err(LoadError::Invalid(
            "a document may load at most 1 WASM packages".into(),
        )),
    );
}

#[test]
fn a_pack_too_big_to_start_is_invalid() {
    let Some(mut s) = setup("fixture", limits(|l| l.memory_bytes = 2 << 20)) else {
        return;
    };
    same(
        s.load("fx"),
        Err(LoadError::Invalid(
            "p.wasm needs more memory than 2097152 bytes to start".into(),
        )),
    );
}

#[test]
fn a_component_that_imports_a_host_interface_is_refused() {
    let Some(player) = player_file() else { return };
    let mut s = setup_file(&player, PackPolicy::default());
    match s.load("fx") {
        Err(LoadError::ForbiddenImport(name)) => {
            assert!(name.starts_with("gooey:host/"), "{name}")
        }
        other => panic!("want forbidden-import, got {other:?}"),
    }
}

#[test]
fn loading_the_same_id_twice_is_invalid() {
    let Some(mut s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    s.load("fx").unwrap();
    same(
        s.load("fx"),
        Err(LoadError::Invalid(
            "package \"fx\" is already loaded".into(),
        )),
    );
    // A second id with the same digest, from another file, loads, and both
    // run.
    std::fs::copy(s.dir.0.join("p.wasm"), s.dir.0.join("q.wasm")).unwrap();
    s.host
        .load("fy".into(), "q.wasm".into(), s.digest.clone())
        .unwrap();
    assert_eq!(text(s.call("Echo", &["a"])), "a");
    assert!(matches!(
        s.host.call("fy".into(), "Echo".into(), vec![Value::Text("b".into())]),
        Ok(Value::Text(t)) if t == "b"
    ));
}

#[test]
fn a_call_to_an_unloaded_id_is_not_loaded() {
    let dir = TempDir::new();
    let mut host = PackHost::new(dir.0.clone(), PackPolicy::default()).unwrap();
    same(
        host.call("fx".into(), "Echo".into(), Vec::new()),
        Err(CallFailure::NotLoaded("fx".into())),
    );
    same(
        host.check("fx".into(), "Echo".into(), Vec::new()),
        Err(CallFailure::NotLoaded("fx".into())),
    );
}

#[test]
fn a_looping_call_runs_out_of_fuel_and_the_next_call_works() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    same(s.call("Loop", &[]), Err(CallFailure::OutOfFuel));
    assert_eq!(text(s.call("Echo", &["a"])), "a");
}

#[test]
fn a_sleeping_call_does_not_wait() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    // On a thread of its own, so a clock that waits fails the test instead
    // of holding it for the hour the fixture sleeps.
    let (done, got) = std::sync::mpsc::channel();
    std::thread::spawn(move || {
        let start = Instant::now();
        let r = s.call("Sleep", &[]);
        let _ = done.send((r, start.elapsed()));
    });
    let (r, took) = match got.recv_timeout(Duration::from_secs(10)) {
        Ok(got) => got,
        Err(std::sync::mpsc::RecvTimeoutError::Disconnected) => panic!("the Sleep call panicked"),
        Err(std::sync::mpsc::RecvTimeoutError::Timeout) => {
            panic!("Sleep blocked: the clock shadow did not apply")
        }
    };
    same(r, Err(CallFailure::OutOfFuel));
    assert!(took < Duration::from_secs(1), "Sleep took {took:?}");
}

/// An event call may wait. The page's own calls run meanwhile, and so do
/// other event calls, which end in their own time.
#[test]
fn an_event_call_waits_while_other_calls_run() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    let began = Instant::now();
    let slow = s.start("Nap", &["3s", "slow"]).unwrap();
    let quick = s.start("Nap", &["50ms", "quick"]).unwrap();
    assert_eq!(text(s.call("Echo", &["drawn"])), "drawn");
    let mut done = s.ended();
    assert!(began.elapsed() < Duration::from_secs(3), "the first waited");
    assert_eq!((done.len(), done[0].0), (1, quick));
    assert_eq!(text(done.remove(0).1), "quick");
    let mut done = s.ended();
    assert!(began.elapsed() >= Duration::from_secs(3), "it did not wait");
    assert_eq!(done[0].0, slow);
    assert_eq!(text(done.remove(0).1), "slow");
    assert!(s.host.finished().is_empty());
}

#[test]
fn an_event_call_has_limits_of_its_own() {
    let policy = limits(|l| {
        l.event_time = Duration::from_millis(300);
        l.event_fuel = 50_000_000;
        l.events = 2;
        l.failures = 3;
    });
    let Some(s) = setup("fixture", policy) else {
        return;
    };
    let mut s = s.fx();
    // Asleep for an hour, it is ended at its time.
    let began = Instant::now();
    same(s.event("Nap", &["1h", "x"]), Err(CallFailure::TimedOut));
    assert!(began.elapsed() < Duration::from_secs(20));
    same(s.event("Loop", &[]), Err(CallFailure::OutOfFuel));

    let first = s.start("Nap", &["100ms", "a"]).unwrap();
    s.start("Nap", &["100ms", "b"]).unwrap();
    same(
        s.start("Nap", &["1ms", "c"]),
        Err(CallFailure::Busy(
            "package \"fx\" has 2 calls running, the most it may have at once".into(),
        )),
    );
    let mut ended = 0;
    while ended < 2 {
        ended += s.ended().len();
    }
    assert!(s.start("Nap", &["1ms", "c"]).unwrap() > first);
    s.ended();

    // Its failures count with every other's, and its trap leaves the
    // page's instance alone.
    assert_eq!(text(s.call("Echo", &["a"])), "a");
    match s.event("Panic", &[]) {
        Err(CallFailure::Trapped(_)) => {}
        other => panic!("{other:?}"),
    }
    let disabled = || {
        CallFailure::Disabled("package \"fx\" failed 3 times and is disabled for this run".into())
    };
    same(s.start("Nap", &["1ms", "c"]), Err(disabled()));
    same(s.call("Echo", &["a"]), Err(disabled()));
}

#[test]
fn an_event_call_to_an_unloaded_id_is_not_loaded() {
    let mut host = PackHost::new(TempDir::new().0.clone(), PackPolicy::default()).unwrap();
    same(
        host.start("fx".into(), "Shout".into(), vec![]),
        Err(CallFailure::NotLoaded("fx".into())),
    );
}

#[test]
fn a_pack_that_fails_three_times_is_disabled() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    for _ in 0..3 {
        same(s.call("Loop", &[]), Err(CallFailure::OutOfFuel));
    }
    let start = Instant::now();
    let got = s.call("Echo", &["a"]);
    let took = start.elapsed();
    same(
        got,
        Err(CallFailure::Disabled(
            "package \"fx\" failed 3 times and is disabled for this run".into(),
        )),
    );
    assert!(took < Duration::from_millis(10), "took {took:?}");
    same(
        s.host.check("fx".into(), "Echo".into(), Vec::new()),
        Err(CallFailure::Disabled(
            "package \"fx\" failed 3 times and is disabled for this run".into(),
        )),
    );
}

#[test]
fn a_pack_over_its_call_time_is_disabled() {
    // The budget is a whole load of the fixture on this machine (compile,
    // start and describe; the host counts only the last two) plus 100 ms
    // for the calls, so a slow load does not use it up alone. The failure
    // count never disables the pack first.
    let Some(mut probe) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let began = Instant::now();
    probe.load("fx").unwrap();
    let budget = began.elapsed() + Duration::from_millis(100);
    let Some(s) = setup(
        "fixture",
        limits(|l| {
            l.call_time = budget;
            l.failures = u32::MAX;
        }),
    ) else {
        return;
    };
    let mut s = s.fx();
    // Each Loop runs out of its fuel; their time adds up past the budget.
    let mut out_of_fuel = 0;
    let disabled = loop {
        match s.call("Loop", &[]) {
            Err(CallFailure::OutOfFuel) => out_of_fuel += 1,
            other => break other,
        }
        assert!(
            out_of_fuel < 10_000,
            "10,000 Loop calls and still not disabled"
        );
    };
    assert!(
        out_of_fuel >= 1,
        "the pack was disabled before a call ran: the load alone used its call time"
    );
    same(
        disabled,
        Err(CallFailure::Disabled(format!(
            "package \"fx\" used more than {budget:?} of call time and is disabled for this run"
        ))),
    );
}

#[test]
fn a_panic_is_trapped_with_its_stderr_line() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    match s.call("Panic", &[]) {
        Err(CallFailure::Trapped(m)) => assert!(
            m.contains("; stderr: panic: assignment to entry in nil map"),
            "{m}"
        ),
        other => panic!("want trapped, got {other:?}"),
    }
    // The next call starts a new instance, and its stderr starts empty: a
    // trap that writes nothing carries no stderr line.
    assert_eq!(text(s.call("Echo", &["a"])), "a");
    match s.call("Mojibake", &[]) {
        Err(CallFailure::Trapped(m)) => assert!(!m.contains("stderr"), "{m}"),
        other => panic!("want trapped, got {other:?}"),
    }
}

/// The fixture's `Exit` is `os.Exit(3)`, but `wasi:cli/exit@0.2.12` takes
/// only `exit(status: result)`: Go passes `err`, and wasmtime-wasi makes
/// that `I32Exit(1)` (measured 2026-12-22 with the fixture `build.sh`
/// builds). The unit test `classify_maps_each_failure` checks that another
/// code is passed on as written.
#[test]
fn an_exit_is_trapped_with_its_code() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    same(
        s.call("Exit", &[]),
        Err(CallFailure::Trapped("exited with code 1".into())),
    );
}

#[test]
fn a_hungry_call_is_out_of_memory() {
    let Some(s) = setup("fixture", limits(|l| l.memory_bytes = 16 << 20)) else {
        return;
    };
    let mut s = s.fx();
    same(s.call("Hungry", &[]), Err(CallFailure::OutOfMemory));
    assert_eq!(text(s.call("Echo", &["a"])), "a");
}

#[test]
fn an_invalid_utf8_result_is_trapped() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    assert!(
        matches!(s.call("Mojibake", &[]), Err(CallFailure::Trapped(_))),
        "Mojibake"
    );
}

#[test]
fn a_large_result_is_too_large() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    same(
        s.call("Big", &[]),
        Err(CallFailure::ResultTooLarge(
            "the pack returned 2097152 bytes; a result may be at most 1048576".into(),
        )),
    );
    assert_eq!(text(s.call("Echo", &["a"])), "a");
}

#[test]
fn a_non_text_result_is_passed_on() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    same(s.call("Number", &[]), Ok(Value::Int(7)));
}

#[test]
fn a_large_random_read_is_bounded() {
    let Some(s) = setup("fixture", PackPolicy::default()) else {
        return;
    };
    let mut s = s.fx();
    match s.call("Random", &[]) {
        Err(CallFailure::Trapped(m)) => assert!(m.contains("exceeds limit 4096"), "{m}"),
        other => panic!("want trapped, got {other:?}"),
    }
}

#[test]
fn a_component_with_other_string_encodings_is_refused() {
    let lift = r#"(component
      (core module $m
        (memory (export "memory") 1)
        (func (export "realloc") (param i32 i32 i32 i32) (result i32) (i32.const 0))
        (func (export "f") (param i32 i32)))
      (core instance $i (instantiate $m))
      (func (export "f") (param "s" string)
        (canon lift (core func $i "f") (memory (core memory $i "memory"))
          (realloc (core func $i "realloc")) string-encoding=utf16)))"#;
    // A lowered import, which is refused before the import check names it.
    let lower = r#"(component
      (import "x" (func $x (param "s" string)))
      (core module $mem (memory (export "memory") 1))
      (core instance $mi (instantiate $mem))
      (core func $lx (canon lower (func $x) (memory (core memory $mi "memory"))
        string-encoding=latin1+utf16))
      (core module $use (import "" "x" (func (param i32 i32))))
      (core instance (instantiate $use (with "" (instance (export "x" (func $lx)))))))"#;
    for (wat, encoding) in [(lift, "utf16"), (lower, "latin1+utf16")] {
        let mut s = setup_bytes(&wat::parse_str(wat).unwrap(), PackPolicy::default());
        same(
            s.load("fx"),
            Err(LoadError::Invalid(format!(
                "p.wasm uses {encoding} strings; a pack must use utf8"
            ))),
        );
    }
}

/// `task.return` takes a string option too, but the scan reads only `canon
/// lift` and `canon lower`: the pack engine, with component-model async
/// off, refuses the intrinsic when it compiles (`pack_engine`).
#[test]
fn a_component_using_an_async_string_intrinsic_is_refused() {
    let wat = r#"(component
      (core module $mem (memory (export "memory") 1))
      (core instance $mi (instantiate $mem))
      (core func $ret (canon task.return (result string)
        (memory (core memory $mi "memory")) string-encoding=utf16)))"#;
    let mut s = setup_bytes(&wat::parse_str(wat).unwrap(), PackPolicy::default());
    match s.load("fx") {
        Err(LoadError::Invalid(m)) => assert!(
            m.starts_with("p.wasm is not a WebAssembly component: "),
            "{m}"
        ),
        other => panic!("want invalid, got {other:?}"),
    }
}

#[test]
fn a_result_past_the_hostcall_fuel_is_too_large() {
    // Hostcall fuel is 4 * result_bytes: 1 MiB here, below Big's 2 MiB.
    let Some(s) = setup("fixture", limits(|l| l.result_bytes = 256 << 10)) else {
        return;
    };
    let mut s = s.fx();
    for _ in 0..3 {
        same(
            s.call("Big", &[]),
            Err(CallFailure::ResultTooLarge(
                "the pack returned more than 1048576 bytes; a result may be at most 262144".into(),
            )),
        );
    }
    // Too large is not a failure: the pack is not disabled.
    assert_eq!(text(s.call("Echo", &["a"])), "a");
}

#[test]
fn a_describe_over_the_function_limit_is_invalid() {
    let mut s = setup_bytes(&raw_pack(300), PackPolicy::default());
    same(
        s.load("raw"),
        Err(LoadError::Invalid(
            "p.wasm: describe: lists 300 functions; a pack may list at most 256".into(),
        )),
    );
}

#[test]
fn a_describe_past_the_hostcall_fuel_is_invalid() {
    let mut s = setup_bytes(&raw_pack(1_000_000), PackPolicy::default());
    same(
        s.load("raw"),
        Err(LoadError::Invalid(
            "p.wasm: describe: lists more than 4194304 bytes; a pack may list at most 256 \
             functions, and a name may be at most 64 bytes"
                .into(),
        )),
    );
}

#[test]
fn an_answer_is_read_before_the_pack_frees_it() {
    let mut s = setup_bytes(
        &wat::parse_str(freeing_pack(2)).unwrap(),
        PackPolicy::default(),
    );
    let fns = s.load("raw").unwrap();
    same(
        fns,
        vec![
            ("F".to_string(), Positions::VALUE),
            ("G".to_string(), Positions::VALUE),
        ],
    );
    same(
        s.host.signatures("raw".into()),
        vec![Signature {
            name: "G".into(),
            parameters: vec![Kind::Int, Kind::Json],
            returns: Kind::Float,
        }],
    );
    // Twice: the pack's memory is overwritten after each answer.
    for _ in 0..2 {
        same(
            s.host.call("raw".into(), "F".into(), Vec::new()),
            Ok(Value::Text("ok".into())),
        );
        same(
            s.host.check("raw".into(), "F".into(), Vec::new()),
            Err(CallFailure::Pack(CallError::BadArguments("ok".into()))),
        );
    }
}

#[test]
fn a_signature_past_the_hostcall_fuel_is_invalid() {
    let wat = freeing_pack(2);
    let two_kinds = r"\dc\00\00\00\02\00\00\00";
    assert!(wat.contains(two_kinds));
    // 6 MiB of kinds in the one entry.
    let wat = wat.replace(two_kinds, r"\dc\00\00\00\00\00\60\00");
    let mut s = setup_bytes(&wat::parse_str(&wat).unwrap(), PackPolicy::default());
    same(
        s.load("raw"),
        Err(LoadError::Invalid(
            "p.wasm: signatures: lists more than 4194304 bytes; a pack may list at most 256 \
             functions, and a name may be at most 64 bytes, and a function may have at most 32 \
             parameters"
                .into(),
        )),
    );
}

#[test]
fn a_signature_with_a_string_that_is_not_utf8_is_invalid() {
    let wat = freeing_pack(2);
    assert!(wat.contains(r"\01\06G"));
    let wat = wat.replace(r"\01\06G", r"\01\06\ff");
    let mut s = setup_bytes(&wat::parse_str(&wat).unwrap(), PackPolicy::default());
    same(
        s.load("raw"),
        Err(LoadError::Invalid(
            "p.wasm: signatures: a string is not UTF-8".into(),
        )),
    );
}

#[test]
fn a_describe_with_a_string_that_is_not_utf8_is_invalid() {
    let wat = RAW_PACK.replace("FUNCTIONS", "1").replace(
        "(data (i32.const 64) \"FG\")",
        "(data (i32.const 64) \"\\ff\")",
    );
    let mut s = setup_bytes(&wat::parse_str(&wat).unwrap(), PackPolicy::default());
    same(
        s.load("raw"),
        Err(LoadError::Invalid(
            "p.wasm: describe: a string is not UTF-8".into(),
        )),
    );
}

#[test]
fn a_refused_growth_does_not_outlive_its_call() {
    let mut s = setup_bytes(&raw_pack(1), PackPolicy::default());
    let fns = s.load("raw").unwrap();
    same(fns, vec![("F".to_string(), Positions::VALUE)]);
    // `call` is refused 10,000 pages and returns normally.
    assert!(matches!(
        s.host.call("raw".into(), "F".into(), Vec::new()),
        Ok(Value::Text(t)) if t == "ok"
    ));
    // The next trap, on the same instance, is its own, not out-of-memory.
    match s.host.check("raw".into(), "F".into(), Vec::new()) {
        Err(CallFailure::Trapped(m)) => assert!(m.contains("unreachable"), "{m}"),
        other => panic!("want trapped, got {other:?}"),
    }
}

/// A policy with these grants, as `gooey --allow` reads them.
fn grants(allow: &[&str]) -> PackPolicy {
    PackPolicy {
        grants: allow.iter().map(|g| Grant::parse(g).unwrap()).collect(),
        ..PackPolicy::default()
    }
}

/// The load error of a pack that was not granted what it imports.
fn refusal(r: Result<Vec<(String, Positions)>, LoadError>) -> String {
    match r {
        Err(LoadError::Refused(m)) => m,
        other => panic!("{other:?}, want a refusal"),
    }
}

/// The env pack imports the environment, so with no grant, or one for
/// another package, it does not load; and the refusal comes before any of
/// its code runs.
#[test]
fn a_pack_without_its_grant_does_not_load() {
    for allow in [&[][..], &["other=env:PATH"], &["ENV=env:PATH"]] {
        let Some(mut s) = setup("env", grants(allow)) else {
            return;
        };
        assert_eq!(
            refusal(s.load("env")),
            "p.wasm reads environment variables, which this package is not allowed to do; \
             to allow it, start gooey with --allow env=env:NAME",
            "{allow:?}"
        );
        same(
            s.host.call("env".into(), "Names".into(), vec![]),
            Err(CallFailure::NotLoaded("env".into())),
        );
    }
}

/// With a grant, the pack reads the variables it names and no others,
/// though its code can ask for any.
#[test]
fn a_granted_pack_reads_only_the_granted_variables() {
    // cargo sets both for every test.
    let name = std::env::var("CARGO_PKG_NAME").unwrap();
    assert!(std::env::var_os("CARGO_MANIFEST_DIR").is_some());
    let allow = ["env=env:CARGO_PKG_NAME,GOOEY_TEST_UNSET"];
    let Some(mut s) = setup("env", grants(&allow)) else {
        return;
    };
    s.load("env").unwrap();
    let mut call = |f: &str, args: &[&str]| {
        let args = args.iter().map(|a| Value::Text(a.to_string())).collect();
        s.host.call("env".into(), f.into(), args)
    };
    assert_eq!(text(call("Get", &["CARGO_PKG_NAME"])), name);
    assert_eq!(text(call("Get", &["GOOEY_TEST_UNSET"])), "");
    assert_eq!(text(call("Get", &["GOOEY_TEST_UNSET", "none"])), "none");
    assert_eq!(text(call("Names", &[])), "CARGO_PKG_NAME, GOOEY_TEST_UNSET");
    // The call is refused too, not only the check a page's load makes.
    let refused = call("Get", &["CARGO_MANIFEST_DIR", "none"]);
    let why = "\"CARGO_MANIFEST_DIR\" is not a variable this package is allowed to read; \
               allowed: CARGO_PKG_NAME, GOOEY_TEST_UNSET";
    same(
        refused,
        Err(CallFailure::Pack(CallError::Failed(why.into()))),
    );
    let shape = |n: &str| vec![ArgShape::Literal(n.into())];
    s.host
        .check("env".into(), "Get".into(), shape("CARGO_PKG_NAME"))
        .unwrap();
    same(
        s.host
            .check("env".into(), "Get".into(), shape("CARGO_MANIFEST_DIR")),
        Err(CallFailure::Pack(CallError::BadArguments(why.into()))),
    );
}

/// A grant can name the pack's file instead of the `Id` a document gives
/// it.
#[test]
fn a_grant_by_digest_is_for_that_file() {
    let Some(path) = pack_file("env") else { return };
    let digest = digest_of(&std::fs::read(path).unwrap());
    let by_digest = format!("{digest}=env:CARGO_PKG_NAME");
    let mut s = setup("env", grants(&[&by_digest])).unwrap();
    s.load("any-id").unwrap();
    // Another file under the same grant.
    let flipped = if digest.ends_with('0') { "1" } else { "0" };
    let other = format!("{}{flipped}", &digest[..digest.len() - 1]);
    let mut s = setup("env", grants(&[&format!("{other}=env:PATH")])).unwrap();
    refusal(s.load("any-id"));
}

/// The policy decides, not the list of grants: one that refuses refuses a
/// granted pack.
#[test]
fn a_policy_that_cannot_answer_refuses_a_granted_pack() {
    let policy = PackPolicy {
        decider: (*b"\0asm\x01\0\0\0").into(),
        ..grants(&["env=env:PATH"])
    };
    let Some(mut s) = setup("env", policy) else {
        return;
    };
    refusal(s.load("env"));
}

/// Grants change nothing for a pack that imports none.
#[test]
fn a_pack_that_reaches_nothing_needs_no_grant() {
    let Some(mut s) = setup("str", grants(&[])) else {
        return;
    };
    s.load("str").unwrap();
}

/// A directory with one file in it and one beside it, a link from the
/// first to the second, and the fs pack allowed the directory.
#[cfg(unix)]
fn files_pack(allow: impl Fn(&str) -> Vec<String>) -> Option<(TempDir, Setup)> {
    let dir = TempDir::new();
    let docs = dir.0.join("docs");
    std::fs::create_dir(&docs).unwrap();
    std::fs::write(docs.join("a.txt"), "inside").unwrap();
    std::fs::write(docs.join("binary"), b"\xffx").unwrap();
    std::fs::write(dir.0.join("secret"), "outside").unwrap();
    std::os::unix::fs::symlink(dir.0.join("secret"), docs.join("abs")).unwrap();
    std::os::unix::fs::symlink("../secret", docs.join("rel")).unwrap();
    let allow = allow(docs.to_str().unwrap());
    let allow: Vec<&str> = allow.iter().map(String::as_str).collect();
    Some((dir, setup("fs", grants(&allow))?))
}

#[cfg(unix)]
#[test]
fn a_pack_reads_the_directory_it_was_granted_and_nothing_outside() {
    let Some((dir, mut s)) = files_pack(|d| vec![format!("fx=fs:{d}")]) else {
        return;
    };
    let fns = s.load("fx").unwrap();
    assert!(fns.iter().all(|(_, p)| *p == Positions::EVENT), "{fns:?}");
    assert_eq!(text(s.event("Read", &["a.txt"])), "inside");
    assert_eq!(text(s.event("Read", &["binary"])), "\u{fffd}x");
    assert_eq!(json(s.event("Glob", &["*.txt"])), r#"["a.txt"]"#);
    let stat = json(s.event("Stat", &["a.txt"]));
    assert!(
        stat.starts_with(r#"{"name":"a.txt","size":6,"dir":false,"modTime":"2"#),
        "{stat}"
    );
    let list = json(s.event("List", &["."]));
    assert!(
        list.contains(r#""name":"a.txt""#) && !list.contains("secret"),
        "{list}"
    );
    for out in ["abs", "rel", "../secret", "/etc/passwd", "none"] {
        let got = text(s.event("Read", &[out]));
        assert!(
            got.starts_with("ERROR: ") && !got.contains("outside"),
            "{out}: {got}"
        );
    }
    // Each call sees the directory as it is then.
    std::fs::write(dir.0.join("docs/a.txt"), "changed").unwrap();
    assert_eq!(text(s.event("Read", &["a.txt"])), "changed");
    // A call the page waits for reads no file: a file can make it wait.
    same(
        s.call("Read", &["a.txt"]),
        Err(CallFailure::Pack(CallError::Failed(
            "files can be read only from an event, such as a Click".into(),
        ))),
    );
}

#[cfg(unix)]
#[test]
fn a_pack_without_one_readable_directory_does_not_load() {
    type Allow = fn(&str) -> Vec<String>;
    let cases: [(Allow, &str); 4] = [
        (
            |_| vec![],
            "which this package is not allowed to do; to allow it, start gooey with --allow fx=fs:DIR",
        ),
        (
            |d| vec![format!("fx=fs:{d}"), format!("fx=fs:{d}/..")],
            "it is allowed 2 directories, and may have one",
        ),
        (|d| vec![format!("fx=fs:{d}/none")], "No such file"),
        (|d| vec![format!("fx=fs:{d}/a.txt")], "ot a directory"),
    ];
    for (allow, why) in cases {
        let Some((_dir, mut s)) = files_pack(allow) else {
            return;
        };
        let got = refusal(s.load("fx"));
        assert!(got.starts_with("p.wasm reads files"), "{got}");
        assert!(got.contains(why), "{got}, want {why}");
    }
}

/// Every Go pack can call the file system. One that does not say it wants
/// files gets none, whatever it was granted.
#[test]
fn a_pack_that_does_not_ask_for_files_reaches_none() {
    let dir = TempDir::new();
    std::fs::write(dir.0.join("a.txt"), "inside").unwrap();
    let allow = format!("fx=fs:{}", dir.0.display());
    let Some(s) = setup("fixture", grants(&[&allow])) else {
        return;
    };
    let mut s = s.fx();
    for path in ["/a.txt", "a.txt", "/p.wasm", "/etc/passwd"] {
        match s.event("Peek", &[path]) {
            Err(CallFailure::Pack(CallError::Failed(_))) => {}
            other => panic!("{path}: {other:?}"),
        }
    }
}

/// An HTTP server on this machine that answers each request with what
/// `answer` returns for its path, and keeps each request's head.
struct Server {
    port: u16,
    heads: std::sync::Arc<std::sync::Mutex<Vec<String>>>,
}

impl Server {
    fn start(answer: impl Fn(&str) -> String + Send + 'static) -> Server {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        let heads = std::sync::Arc::new(std::sync::Mutex::new(Vec::new()));
        let seen = heads.clone();
        // It ends with the test's process.
        std::thread::spawn(move || {
            for stream in listener.incoming() {
                let mut stream = stream.unwrap();
                let mut head = Vec::new();
                let mut buf = [0; 1024];
                while !head.windows(4).any(|w| w == b"\r\n\r\n") {
                    match stream.read(&mut buf) {
                        Ok(n) if n > 0 => head.extend_from_slice(&buf[..n]),
                        _ => break,
                    }
                }
                let head = String::from_utf8(head).unwrap();
                let path = head.split(' ').nth(1).unwrap_or_default().to_owned();
                seen.lock().unwrap().push(head);
                let _ = stream.write_all(answer(&path).as_bytes());
            }
        });
        Server { port, heads }
    }

    fn origin(&self) -> String {
        format!("http://127.0.0.1:{}", self.port)
    }

    fn requests(&self) -> usize {
        self.heads.lock().unwrap().len()
    }
}

fn ok(body: &str) -> String {
    format!(
        "HTTP/1.1 200 OK\r\nContent-Length: {}\r\n\r\n{body}",
        body.len()
    )
}

/// The pack reaches the origins it was granted, and no other: not one the
/// page asks for, and not one a server it may reach sends it on to.
#[test]
fn a_pack_reaches_only_the_origins_it_was_granted() {
    let secret = Server::start(|_| ok("secret"));
    let other = secret.origin();
    let open = Server::start(move |path| match path {
        "/on" => "HTTP/1.1 302 Found\r\nLocation: /page?q=1\r\nContent-Length: 0\r\n\r\n".into(),
        "/away" => {
            format!("HTTP/1.1 302 Found\r\nLocation: {other}/\r\nContent-Length: 0\r\n\r\n")
        }
        "/bad" => "HTTP/1.1 500 Internal Server Error\r\nContent-Length: 4\r\n\r\noops".into(),
        "/chunks" => {
            "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n2\r\nde\r\n0\r\n\r\n"
                .into()
        }
        "/binary" => "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n".into(),
        path => ok(&format!("you asked for {path}")),
    });
    let allow = format!("fx=net:{}", open.origin());
    let Some(s) = setup("net", grants(&[&allow])) else {
        return;
    };
    let mut s = s.fx();
    let mut get = |url: String| text(s.event("Get", &[&url]));
    let at = open.origin();
    assert_eq!(get(format!("{at}/a?b=c")), "you asked for /a?b=c");
    let head = open.heads.lock().unwrap()[0].to_lowercase();
    assert!(
        head.contains(&format!("host: 127.0.0.1:{}\r\n", open.port)),
        "{head}"
    );
    // As the native handler's: some sites refuse a request with none.
    assert!(
        head.contains("user-agent: go-http-client/1.1\r\n"),
        "{head}"
    );
    assert_eq!(get(format!("{at}/on")), "you asked for /page?q=1");
    assert_eq!(get(format!("{at}/chunks")), "abcde");
    assert_eq!(get(format!("{at}/binary")), "");
    assert_eq!(
        get(format!("{at}/bad")),
        format!("ERROR: GET {at}/bad: 500 Internal Server Error")
    );

    let denied = format!("this package is not allowed to reach {}", secret.origin());
    let there = secret.origin();
    for url in [
        format!("{there}/"),
        // Redirected there by the server it may reach.
        format!("{at}/away"),
        // The granted address as a user name.
        format!("http://127.0.0.1:{}@127.0.0.1:{}/", open.port, secret.port),
    ] {
        let got = get(url.clone());
        assert!(got.starts_with("ERROR: "), "{url}: {got}");
        assert!(got.contains(&denied), "{url}: {got}");
    }
    // Another scheme or name for the same address is another origin.
    for url in [
        format!("https://127.0.0.1:{}/", open.port),
        format!("http://localhost:{}/", open.port),
    ] {
        let got = get(url.clone());
        assert!(got.contains("not allowed to reach"), "{url}: {got}");
    }
    assert_eq!(
        secret.requests(),
        0,
        "a request went out before it was refused"
    );
    assert!(get("file:///etc/passwd".into()).contains("speaks http and https"));
}

#[test]
fn a_pack_without_a_net_grant_does_not_load() {
    let Some(mut s) = setup("net", grants(&["fx=env:HOME"])) else {
        return;
    };
    assert_eq!(
        refusal(s.load("fx")),
        "p.wasm sends HTTP requests, which this package is not allowed to do; \
         to allow it, start gooey with --allow fx=net:https://HOST"
    );
}

/// The page waits for a value call, so it sends nothing.
#[test]
fn a_value_call_sends_no_request() {
    let server = Server::start(|_| ok("sent"));
    let allow = format!("fx=net:{}", server.origin());
    let Some(s) = setup("net", grants(&[&allow])) else {
        return;
    };
    let mut s = s.fx();
    let got = text(s.call("Get", &[&server.origin()]));
    assert!(got.contains("not allowed to reach"), "{got}");
    assert_eq!(server.requests(), 0);
}

/// A server that never answers ends the call at its time, and nothing
/// else waits for it.
#[test]
fn a_server_that_does_not_answer_is_not_waited_for() {
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let origin = format!("http://{}", listener.local_addr().unwrap());
    let mut policy = grants(&[&format!("fx=net:{origin}")]);
    policy.limits.event_time = Duration::from_secs(2);
    let Some(s) = setup("net", policy) else {
        return;
    };
    let mut s = s.fx();
    let began = Instant::now();
    match s.event("Get", &[&origin]) {
        Err(CallFailure::TimedOut) => {}
        Ok(Value::Text(t)) if t.contains("too long") || t.contains("deadline exceeded") => {}
        other => panic!("{other:?}"),
    }
    let took = began.elapsed();
    assert!(took >= Duration::from_secs(2), "{took:?}");
    assert!(took < Duration::from_secs(20), "{took:?}");
    // Its port is closed now.
    drop(listener);
    let got = text(s.event("Get", &[&origin]));
    assert!(got.contains("refused the connection"), "{got}");
}

/// The exec pack allowed `commands`, each `NAME=PROGRAM…`, as `fx`.
#[cfg(unix)]
fn exec_pack(commands: &[&str]) -> Option<Setup> {
    let allow: Vec<String> = commands.iter().map(|c| format!("fx=exec:{c}")).collect();
    let allow: Vec<&str> = allow.iter().map(String::as_str).collect();
    Some(setup("exec", grants(&allow))?.fx())
}

/// What a page's site gets at its load.
#[cfg(unix)]
fn site(s: &mut Setup, args: &[&str]) -> String {
    let shapes = args.iter().map(|a| match a.strip_prefix('.') {
        Some(path) => ArgShape::Bound(path.into()),
        None => ArgShape::Literal(a.to_string()),
    });
    match s.host.check("fx".into(), "Run".into(), shapes.collect()) {
        Ok(()) => "ok".into(),
        Err(CallFailure::Pack(CallError::BadArguments(m))) => m,
        other => panic!("{other:?}"),
    }
}

#[cfg(unix)]
#[test]
fn a_pack_runs_the_commands_it_was_granted_and_no_others() {
    let dir = TempDir::new();
    let script = dir.0.join("both.sh");
    std::fs::write(&script, "echo out; echo err >&2").unwrap();
    let Some(mut s) = exec_pack(&[
        &format!("both=sh {}", script.display()),
        "words=printf %s,%s a b",
        "say=echo ...",
        "fail=ls /none/such",
    ]) else {
        return;
    };
    assert_eq!(site(&mut s, &["words"]), "ok");
    assert_eq!(text(s.event("Run", &["words"])), "a,b");
    // An argument is one argument: nothing splits or expands it.
    assert_eq!(site(&mut s, &["say", "--", ".Text"]), "ok");
    let odd = "$(id) `id` ; id > x\nand *";
    assert_eq!(
        text(s.event("Run", &["say", "--", odd])),
        format!("{odd}\n")
    );
    assert_eq!(
        text(s.event("Run", &["say", "--", "capture=both"])),
        "capture=both\n"
    );
    // The captures and jq are handlers/exec's own.
    assert_eq!(
        site(&mut s, &["fail", "capture=both", "jq=.exit > 0"]),
        "ok"
    );
    assert_eq!(
        text(s.event("Run", &["fail", "capture=both", "jq=.exit > 0"])),
        "true"
    );
    assert_eq!(site(&mut s, &["both", "capture=combined"]), "ok");
    assert_eq!(
        text(s.event("Run", &["both", "capture=combined"])),
        "out\nerr\n"
    );
    // The most a page may add is asked about and run, and no more is.
    let most = "x".repeat((64 << 10) - 1);
    assert_eq!(
        text(s.event("Run", &["say", "--", &most])),
        format!("{most}\n")
    );
    same(
        s.event("Run", &["say", "--", &most, ""]),
        Err(CallFailure::Pack(CallError::Failed(
            "\"say\" was given 65537 bytes of arguments; it may have 65536".into(),
        ))),
    );
    let failed = text(s.event("Run", &["fail"]));
    assert!(
        failed.starts_with("ERROR: fail: exit status ") && failed.contains("/none/such"),
        "{failed}"
    );

    // Each refusal at the load, and again at a call that did not ask.
    assert_eq!(
        site(&mut s, &["id"]),
        "command \"id\" is not registered; registered commands: [both fail say words]"
    );
    assert!(site(&mut s, &["words", "c"]).contains("takes no arguments from markup"));
    assert!(site(&mut s, &["say", ".Text"]).contains("write `--` before .Text"));
    assert!(site(&mut s, &[".Name"]).contains("must be a `literal`, not .Name"));
    let failed = |m: &str| Err(CallFailure::Pack(CallError::Failed(m.into())));
    same(
        s.event("Run", &["id"]),
        failed("this package is not allowed to run \"id\""),
    );
    same(
        s.event("Run", &["words", "c"]),
        failed("\"words\" takes no more arguments"),
    );
    same(
        s.call("Run", &["words"]),
        failed("a command runs only for an event, such as a Click"),
    );
}

#[cfg(unix)]
#[test]
fn a_pack_without_a_command_does_not_load() {
    let Some(mut s) = setup("exec", grants(&["fx=fs:/"])) else {
        return;
    };
    assert_eq!(
        refusal(s.load("fx")),
        "p.wasm runs programs, which this package is not allowed to do; \
         to allow it, start gooey with --allow fx=exec:NAME=PROGRAM"
    );
    let two = grants(&["fx=exec:a=true", "fx=exec:a=false"]);
    let mut s = setup("exec", two).unwrap();
    assert_eq!(
        refusal(s.load("fx")),
        "p.wasm runs programs: it is allowed two commands named \"a\""
    );
}

/// A program ends with the page that ran it, and with what it started.
#[cfg(unix)]
#[test]
fn a_program_does_not_outlive_the_host() {
    let dir = TempDir::new();
    let pid = dir.0.join("pid");
    let script = dir.0.join("run.sh");
    let body = format!(
        "sleep 600 & echo $! > {}.part; mv {0}.part {0}; wait",
        pid.display()
    );
    std::fs::write(&script, body).unwrap();
    let Some(mut s) = exec_pack(&[&format!("run=sh {}", script.display())]) else {
        return;
    };
    s.start("Run", &["run"]).unwrap();
    let end = Instant::now() + Duration::from_secs(60);
    let sleeper: i32 = loop {
        if let Ok(pid) = std::fs::read_to_string(&pid) {
            break pid.trim().parse().unwrap();
        }
        assert!(Instant::now() < end, "the program did not start");
        std::thread::sleep(Duration::from_millis(5));
    };
    // SAFETY: signal 0 only asks whether the process is there.
    let there = || unsafe { libc::kill(sleeper, 0) } == 0;
    assert!(there());
    drop(s);
    // Gone, or a zombie no one here can reap; either way it runs no more.
    let runs = || {
        let stat = std::fs::read_to_string(format!("/proc/{sleeper}/stat"));
        there() && !stat.is_ok_and(|s| s.contains(") Z "))
    };
    // Well inside the time a program may take, which would end it too.
    let end = Instant::now() + Duration::from_secs(10);
    while runs() {
        assert!(Instant::now() < end, "it outlived the host");
        std::thread::sleep(Duration::from_millis(5));
    }
}

/// The stocks pack's calls against the fuel limit, on eight weeks of hourly
/// prices: each needs well under half of what a call gets. The answer is
/// printed, because a page's author wants the number.
#[test]
fn the_stocks_pack_leaves_fuel_over() {
    let Some(mut s) = setup("stocks", PackPolicy::default()) else {
        return;
    };
    s.load("fx").expect("loading stocks");
    let mut text = |name: &str, args: &[&str]| match s.call(name, args) {
        Ok(Value::Text(t)) => t,
        other => panic!("{name}: {other:?}"),
    };
    let prices = text("Demo", &[""]);
    let game = text("Buy", &["", &prices, "0", "5"]);
    println!("prices: {} bytes, game: {} bytes", prices.len(), game.len());
    let calls: [(&str, Vec<&str>); 7] = [
        ("Chart", vec![&prices, "0", &game]),
        ("Spark", vec![&prices, "0"]),
        ("Price", vec![&prices, "0"]),
        ("Worth", vec![&game, &prices]),
        ("Buy", vec![&game, &prices, "0", "5"]),
        ("Sell", vec![&game, &prices, "0", "all"]),
        ("Demo", vec![&prices]),
    ];
    let limit = PackLimits::default().call_fuel;
    let mut over = Vec::new();
    for (name, args) in calls {
        // The least fuel, to 10%, that the call runs on. The search goes past
        // the limit, to say by how much a call misses it.
        let (mut low, mut high) = (0, limit * 4);
        while high - low > high / 10 {
            let mid = low + (high - low) / 2;
            // Loading describes the functions under the same limit.
            let mut t = setup("stocks", limits(|l| l.call_fuel = mid)).unwrap();
            if t.load("fx").is_ok() && t.call(name, &args).is_ok() {
                high = mid;
            } else {
                low = mid;
            }
        }
        println!(
            "{name}: {:.1} of {} million",
            high as f64 / 1e6,
            limit / 1_000_000
        );
        if high >= limit / 2 {
            over.push(name);
        }
    }
    assert!(over.is_empty(), "over half the limit: {over:?}");
}
