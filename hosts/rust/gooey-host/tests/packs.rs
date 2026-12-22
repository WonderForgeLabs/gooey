//! `PackHost` against the built packs (`hosts/packs/build.sh`, read from
//! `GOOEY_PACKS_DIR`) and the player component (`GOOEY_PLAYER_WASM`):
//! loading, the load errors, and every way a call fails
//! (`docs/specs/2026-12-21-gooey-packs-wasm.md` §6.2, §7).

use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::{Duration, Instant};

use gooey_host::packs::PackHost;
use gooey_host::player::gooey::host::packs::{
    ArgShape, CallError, CallFailure, DigestMismatch, Host, LoadError, Value,
};
use gooey_host::player::gooey::pack::types::Positions;
use gooey_host::{PackLimits, PackPolicy};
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
    let dir = TempDir::new();
    std::fs::write(dir.0.join("p.wasm"), &bytes).unwrap();
    let host = PackHost::new(dir.0.clone(), policy).unwrap();
    Setup {
        digest: digest_of(&bytes),
        dir,
        host,
    }
}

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
        "Exit", "Random", "Shout",
    ] {
        assert!(names.contains(&want), "{want} is not in {names:?}");
    }
    for (name, positions) in &fns {
        let want = if name == "Shout" {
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
    let start = Instant::now();
    same(s.call("Sleep", &[]), Err(CallFailure::OutOfFuel));
    assert!(
        start.elapsed() < Duration::from_secs(1),
        "Sleep took {:?}",
        start.elapsed()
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
    let Some(s) = setup(
        "fixture",
        limits(|l| l.call_time = Duration::from_millis(1)),
    ) else {
        return;
    };
    let mut s = s.fx();
    let _ = s.call("Loop", &[]);
    same(
        s.call("Echo", &["a"]),
        Err(CallFailure::Disabled(
            "package \"fx\" used more than 1ms of call time and is disabled for this run".into(),
        )),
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
