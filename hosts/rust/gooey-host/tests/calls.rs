//! Packs that call each other (`docs/specs/2026-12-24-gooey-pack-grants.md`
//! §6), each a small component written here.

use std::path::PathBuf;
use std::sync::atomic::{AtomicU32, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use gooey_host::packs::{PackHost, PackLimits, PackPolicy, PackTrace};
use gooey_host::player::gooey::host::packs::{CallFailure, Host, LoadError, Value};
use gooey_host::{Grant, MemoryOutputPipe, PlayerOptions, player_config, run_precompiled_player};
use sha2::{Digest, Sha256};

/// A pack, `acme:<name>`. It offers the page one function, `F`, which is
/// `run(0)`, and other packs `run`, in `acme:<name>/api@0.1.0`.
struct Pack {
    name: &'static str,
    /// The packs it imports `run` of.
    uses: Vec<&'static str>,
    /// `run`'s code: `(local.get 0)` is its argument, and the result is an
    /// i64. `None` is the argument, one more, and each used pack's `run(0)`.
    run: Option<String>,
    /// `run`'s WIT type and core type.
    number: (&'static str, &'static str),
    /// More imports, and what its core module does with them.
    imports: &'static str,
    core_imports: &'static str,
    core_with: &'static str,
}

fn pack(name: &'static str, uses: &[&'static str]) -> Pack {
    Pack {
        name,
        uses: uses.into(),
        run: None,
        number: ("s64", "i64"),
        imports: "",
        core_imports: "",
        core_with: "",
    }
}

impl Pack {
    fn run(mut self, code: impl Into<String>) -> Pack {
        self.run = Some(code.into());
        self
    }

    fn wasm(&self) -> Vec<u8> {
        let (wit, core) = self.number;
        let (mut imports, mut funcs, mut with) = (self.imports.to_string(), vec![], vec![]);
        let mut sum = "(i64.add (local.get 0) (i64.const 1))".to_string();
        for used in &self.uses {
            imports += &format!(
                r#"(import "acme:{used}/api@0.1.0" (instance ${used}
                     (export "run" (func (param "n" s64) (result s64)))))
                   (core func ${used}-run (canon lower (func ${used} "run")))"#
            );
            funcs.push(format!(
                r#"(import "uses" "{used}" (func ${used} (param i64) (result i64)))"#
            ));
            with.push(format!(r#"(export "{used}" (func ${used}-run))"#));
            sum = format!("(i64.add {sum} (call ${used} (i64.const 0)))");
        }
        let funcs = funcs.concat() + self.core_imports;
        let with = with.concat() + self.core_with;
        let run = self.run.as_ref().unwrap_or(&sum);
        let (narrow, widen) = match core {
            "i32" => ("(i32.wrap_i64", "(i64.extend_i32_s"),
            _ => ("(block (result i64)", "(block (result i64)"),
        };
        let name = self.name;
        let wat = format!(
            r#"(component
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
  {imports}
  (core module $m
    {funcs}
    (memory (export "memory") 2)
    (global $next (mut i32) (i32.const 65536))
    (func (export "realloc") (param i32 i32 i32 i32) (result i32)
      (local $p i32)
      (local.set $p (i32.and (i32.add (global.get $next) (i32.const 7)) (i32.const -8)))
      (global.set $next (i32.add (local.get $p) (local.get 3)))
      (local.get $p))
    (data (i32.const 16) "\40\00\00\00\01\00\00\00\03")
    (data (i32.const 64) "F")
    (func (export "describe") (result i32)
      (i32.store (i32.const 0) (i32.const 16))
      (i32.store (i32.const 4) (i32.const 1))
      (i32.const 0))
    (func (export "check") (param i32 i32 i32 i32) (result i32) (i32.const 256))
    (func $run (param i64) (result i64) {run})
    (func (export "run") (param {core}) (result {core})
      {narrow} (call $run {widen} (local.get 0)))))
    (func (export "call") (param i32 i32 i32 i32) (result i32)
      (i64.store (i32.const 144) (call $run (i64.const 0)))
      (i32.store8 (i32.const 136) (i32.const 1))
      (i32.const 128)))
  (core instance $i (instantiate $m (with "uses" (instance {with}))))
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
  (export "gooey:pack/functions@0.1.0" (instance $functions))
  (func $run (param "n" {wit}) (result {wit}) (canon lift (core func $i "run")))
  (instance $api (export "run" (func $run)))
  (export "acme:{name}/api@0.1.0" (instance $api)))"#
        );
        wat::parse_str(&wat).unwrap_or_else(|e| panic!("{e}\n{wat}"))
    }
}

struct Page {
    dir: PathBuf,
    host: PackHost,
    /// The ids it declares.
    ids: Vec<String>,
}

impl Drop for Page {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.dir);
    }
}

fn page(policy: PackPolicy) -> Page {
    static NEXT: AtomicU32 = AtomicU32::new(0);
    let n = NEXT.fetch_add(1, Ordering::Relaxed);
    let dir = std::env::temp_dir().join(format!("gooey-calls-{}-{n}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    let host = PackHost::new(dir.clone(), policy).unwrap();
    Page {
        dir,
        host,
        ids: vec![],
    }
}

/// A policy with these `--allow`s.
fn allow(grants: &[impl AsRef<str>]) -> PackPolicy {
    PackPolicy {
        grants: grants
            .iter()
            .map(|g| Grant::parse(g.as_ref()).unwrap())
            .collect(),
        ..PackPolicy::default()
    }
}

/// The grants for each pack of `names` to call the one before it.
fn each_the_one_before(names: &[&str]) -> Vec<String> {
    let grant = |w: &[&str]| format!("acme:{}=pack:acme:{}", w[1], w[0]);
    names.windows(2).map(grant).collect()
}

fn limited(grants: &[impl AsRef<str>], f: impl FnOnce(&mut PackLimits)) -> PackPolicy {
    let mut policy = allow(grants);
    f(&mut policy.limits);
    policy
}

fn digest(wasm: &[u8]) -> String {
    let hex: String = Sha256::digest(wasm)
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect();
    format!("sha256:{hex}")
}

impl Page {
    /// The page as it is after an edit: these packages, in this order.
    fn declare(&mut self, names: &[&str]) -> Result<(), String> {
        self.ids = names.iter().map(|n| format!("acme:{n}")).collect();
        self.host.declare(self.ids.clone())
    }

    /// Loads `pack` as the package `acme:<name>`, the last of the page unless
    /// that has it already.
    fn load(&mut self, pack: &Pack) -> Result<(), LoadError> {
        let (file, wasm) = (format!("{}.wasm", pack.name), pack.wasm());
        std::fs::write(self.dir.join(&file), &wasm).unwrap();
        let id = format!("acme:{}", pack.name);
        if !self.ids.contains(&id) {
            self.ids.push(id.clone());
            self.host.declare(self.ids.clone()).unwrap();
        }
        self.host.load(id, file, digest(&wasm)).map(|_| ())
    }

    fn with(mut self, packs: &[Pack]) -> Page {
        for pack in packs {
            self.load(pack).unwrap();
        }
        self
    }

    fn call(&mut self, name: &str) -> Result<Value, CallFailure> {
        self.host.call(format!("acme:{name}"), "F".into(), vec![])
    }

    fn event(&mut self, name: &str) -> Result<Value, CallFailure> {
        self.host
            .start(format!("acme:{name}"), "F".into(), vec![])?;
        let end = Instant::now() + Duration::from_secs(60);
        loop {
            if let Some(done) = self.host.finished().pop() {
                return done.answer;
            }
            assert!(Instant::now() < end, "the event call did not end");
            std::thread::sleep(Duration::from_millis(2));
        }
    }
}

#[track_caller]
fn gives(got: Result<Value, CallFailure>, want: i64) {
    assert!(
        matches!(got, Ok(Value::Int(n)) if n == want),
        "{got:?}, want {want}"
    );
}

#[track_caller]
fn refused(got: Result<(), LoadError>, want: &str) {
    match got {
        Err(LoadError::Refused(m)) => assert_eq!(m, want),
        other => panic!("want refused, got {other:?}"),
    }
}

#[track_caller]
fn invalid(got: Result<(), LoadError>, want: &str) {
    match got {
        Err(LoadError::Invalid(m)) => assert_eq!(m, want),
        other => panic!("want invalid, got {other:?}"),
    }
}

#[test]
fn a_pack_calls_the_packs_it_may_and_they_call_theirs() {
    let grants = [
        "acme:a=pack:acme:b",
        "acme:a=pack:acme:c",
        "acme:b=pack:acme:c",
    ];
    let mut page =
        page(allow(&grants)).with(&[pack("c", &[]), pack("b", &["c"]), pack("a", &["b", "c"])]);
    // c is 1, b is 1 + c, a is 1 + b + c.
    for _ in 0..2 {
        gives(page.call("c"), 1);
        gives(page.call("b"), 2);
        gives(page.call("a"), 4);
        gives(page.event("a"), 4);
    }
}

#[test]
fn a_grant_names_either_pack_by_its_digest() {
    let (a, b) = (pack("a", &["b"]), pack("b", &[]));
    let grant = format!("{}=pack:{}", digest(&a.wasm()), digest(&b.wasm()));
    let mut page = page(allow(&[&grant])).with(&[b, a]);
    gives(page.call("a"), 2);
}

#[test]
fn each_pack_of_a_chain_needs_its_own_grant() {
    let abc = || [pack("c", &[]), pack("b", &["c"]), pack("a", &["b"])];
    let without = |caller: &str, callee: &str| {
        format!(
            "{caller}.wasm calls the package \"acme:{callee}\", which this package is not allowed \
             to do; to allow it, start gooey with --allow acme:{caller}=pack:acme:{callee}"
        )
    };
    let [c, b, a] = abc();
    let mut only_a = page(allow(&["acme:a=pack:acme:b"])).with(&[c]);
    refused(only_a.load(&b), &without("b", "c"));
    // Nor does a's grant reach past the pack that is missing.
    assert!(only_a.load(&a).is_err());

    // b's own grant is not a's, and neither is one for another pack, for
    // the other direction, or for everything a reads.
    let grants = [
        "acme:b=pack:acme:c",
        "acme:a=pack:acme:c",
        "acme:b=pack:acme:a",
        "acme:a=env:HOME",
    ];
    let [c, b, a] = abc();
    let mut only_b = page(allow(&grants)).with(&[c, b]);
    refused(only_b.load(&a), &without("a", "b"));
    gives(only_b.call("b"), 2);
}

#[test]
fn in_strict_mode_no_pack_calls_another() {
    let grants = ["acme:a=pack:acme:b"];
    let forbidden = |got| match got {
        Err(LoadError::ForbiddenImport(name)) => assert_eq!(name, "acme:b/api@0.1.0"),
        other => panic!("want forbidden-import, got {other:?}"),
    };
    let strict = PackPolicy {
        strict: true,
        ..allow(&grants)
    };
    let mut from_the_start = page(strict).with(&[pack("b", &[])]);
    forbidden(from_the_start.load(&pack("a", &["b"])));
    gives(from_the_start.call("b"), 1);
    // As a page turns it on.
    let mut asked = page(allow(&grants));
    asked.host.strict().unwrap();
    asked.load(&pack("b", &[])).unwrap();
    forbidden(asked.load(&pack("a", &["b"])));
    // While it is open: also when it is strict already, or no pack that is
    // loaded calls another.
    from_the_start.host.strict().unwrap();
    let mut open = page(allow(&grants)).with(&[pack("b", &[])]);
    let mut calling = page(allow(&grants)).with(&[pack("b", &[]), pack("a", &["b"])]);
    open.host.strict().unwrap();
    forbidden(open.load(&pack("a", &["b"])));
    assert_eq!(
        calling.host.strict().unwrap_err(),
        "package \"acme:a\" is loaded, and strict mode refuses it; restart gooey to load the page \
         in strict mode"
    );
}

/// The order of the page is what rules a cycle out: whichever of two packs
/// that use each other is first, the other is not above it.
#[test]
fn packs_that_use_each_other_do_not_load() {
    let grants = [
        "acme:a=pack:acme:b",
        "acme:b=pack:acme:a",
        "acme:a=pack:acme:a",
    ];
    let says = |used: &str, by: &str| {
        format!(
            "{by}.wasm uses acme:{used}/api@0.1.0, which no package above it in the page offers; \
             a package goes below the ones it uses, and two cannot use each other"
        )
    };
    let (a, b) = (pack("a", &["b"]), pack("b", &["a"]));
    let mut page = page(allow(&grants));
    invalid(page.load(&a), &says("b", "a"));
    invalid(page.load(&b), &says("a", "b"));
    invalid(page.load(&pack("a", &["a"])), &says("a", "a"));
}

/// The host keeps every pack it loaded, and only the page as it is now says
/// which of them another may call.
#[test]
fn a_pack_that_left_the_page_is_not_called() {
    let grants = ["acme:a=pack:acme:b", "acme:a=pack:acme:c"];
    let a = pack("a", &["b"]);
    let not_above = "a.wasm uses acme:b/api@0.1.0, which no package above it in the page offers; \
                     a package goes below the ones it uses, and two cannot use each other";
    let with_b = || page(allow(&grants)).with(&[pack("b", &[])]);
    for edited in [&["a"][..], &["a", "b"]] {
        let mut page = with_b();
        page.declare(edited).unwrap();
        invalid(page.load(&a), not_above);
    }

    // The same pack under a new Id: the old one does not count as a second.
    let mut renamed = with_b();
    renamed.declare(&["c", "a"]).unwrap();
    let same = pack("b", &[]).wasm();
    let id = "acme:c".to_string();
    (renamed.host.load(id, "b.wasm".into(), digest(&same))).unwrap();
    renamed.load(&a).unwrap();
    gives(renamed.call("a"), 2);

    // One that stays, and calls a pack that left it or went below it.
    let mut page = with_b().with(&[pack("a", &["b"])]);
    for edited in [&["a"][..], &["a", "b"]] {
        assert_eq!(
            page.declare(edited).unwrap_err(),
            "package \"acme:a\" calls \"acme:b\", which is no longer above it in the page; \
             restart gooey to load the page as it is now"
        );
    }
    page.declare(&["b"]).unwrap();
    page.declare(&["b", "a"]).unwrap();
    gives(page.call("a"), 2);
}

#[test]
fn a_chain_has_a_longest_length() {
    const NAMES: [&str; 9] = ["p1", "p2", "p3", "p4", "p5", "p6", "p7", "p8", "p9"];
    let grants = each_the_one_before(&NAMES);
    let mut page = page(allow(&grants)).with(&[pack("p1", &[])]);
    for w in NAMES[..8].windows(2) {
        page.load(&pack(w[1], &[w[0]])).unwrap();
    }
    gives(page.call("p8"), 8);
    gives(page.event("p8"), 8);
    invalid(
        page.load(&pack("p9", &["p8"])),
        "p9.wasm calls \"acme:p8\", which makes 9 packages that call each other; \
         there may be at most 8",
    );
}

/// Each pack of the longest chain uses most of the stack wasmtime gives it, and
/// the last one a little more: a trap, on the page's thread and on an event
/// call's, and not the end of the program.
#[test]
fn a_chain_that_uses_all_its_stack_is_a_trap() {
    // Recurses `deep` times, then calls the next pack.
    let recurse = |deep: u32, next: Option<&str>| {
        let next = next.map_or("(i64.const 0)".into(), |n| {
            format!("(call ${n} (i64.const 0))")
        });
        format!(
            "(if (result i64) (i64.lt_u (local.get 0) (i64.const {deep}))
               (then (i64.add (i64.const 1) (call $run (i64.add (local.get 0) (i64.const 1)))))
               (else {next}))"
        )
    };
    const NAMES: [&str; 8] = ["p1", "p2", "p3", "p4", "p5", "p6", "p7", "p8"];
    let grants = each_the_one_before(&NAMES);
    let thread = std::thread::Builder::new().stack_size(16 << 20);
    let run = thread.spawn(move || {
        let policy = limited(&grants, |l| l.failures = 9);
        let first = pack("p1", &[]).run(recurse(u32::MAX, None));
        let mut page = page(policy).with(&[first]);
        for w in NAMES.windows(2) {
            let code = recurse(8000, Some(w[0]));
            page.load(&pack(w[1], &[w[0]]).run(code)).unwrap();
        }
        for got in [page.call("p8"), page.event("p8")] {
            match got {
                Err(CallFailure::Trapped(m)) => assert!(
                    m.contains("package \"acme:p1\"") && m.contains("call stack exhausted"),
                    "{m}"
                ),
                other => panic!("want trapped, got {other:?}"),
            }
        }
    });
    run.unwrap().join().unwrap();
}

#[test]
fn an_interface_must_be_offered_once_and_as_it_is_used() {
    let grants = ["acme:a=pack:acme:b", "acme:a=pack:other"];
    let mut twice = page(allow(&grants)).with(&[pack("b", &[])]);
    let same = pack("b", &[]).wasm();
    let ids = ["acme:b", "other", "acme:a"].map(String::from);
    twice.host.declare(ids.to_vec()).unwrap();
    twice.ids = ids.into();
    (twice
        .host
        .load("other".into(), "b.wasm".into(), digest(&same)))
    .unwrap();
    invalid(
        twice.load(&pack("a", &["b"])),
        "a.wasm uses acme:b/api@0.1.0, which both \"acme:b\" and \"other\" offer",
    );

    let mut narrow = pack("b", &[]);
    narrow.number = ("s32", "i32");
    invalid(
        page(allow(&grants))
            .with(&[narrow])
            .load(&pack("a", &["b"])),
        "a.wasm uses acme:b/api@0.1.0: run takes or gives something else in \"acme:b\" than in \
         the pack that calls it",
    );

    let mut more = pack("a", &[]);
    more.imports = r#"(import "acme:b/api@0.1.0" (instance (export "walk" (func))))"#;
    invalid(
        page(allow(&grants)).with(&[pack("b", &[])]).load(&more),
        "a.wasm uses acme:b/api@0.1.0: \"acme:b\" has no walk",
    );

    let mut resource = pack("a", &[]);
    resource.imports =
        r#"(import "acme:b/api@0.1.0" (instance (export "file" (type (sub resource)))))"#;
    invalid(
        page(allow(&grants)).with(&[pack("b", &[])]).load(&resource),
        "a.wasm uses acme:b/api@0.1.0: file is not a function on plain values, which is all a \
         pack may call another pack with",
    );
}

/// What a pack may reach is not lent to the packs that call it.
#[test]
fn a_pack_that_reaches_something_is_not_called() {
    let grants = ["acme:b=env:HOME", "acme:a=pack:acme:b", "acme:a=env:HOME"];
    let mut reads = pack("b", &[]);
    reads.imports = r#"(import "gooey:host/environment@0.1.0" (instance
        (export "names" (func (result (list string))))))"#;
    let mut page = page(allow(&grants)).with(&[reads]);
    refused(
        page.load(&pack("a", &["b"])),
        "a.wasm calls the package \"acme:b\", which reads environment variables; a package that \
         another one calls may reach nothing yet",
    );
}

/// `n` turns of a loop, then `then`.
fn turns(n: u32, then: &str) -> String {
    format!(
        "(local $i i32)
         (loop $l
           (local.set $i (i32.add (local.get $i) (i32.const 1)))
           (br_if $l (i32.lt_u (local.get $i) (i32.const {n}))))
         {then}"
    )
}

const NEXT: &str = "(call $b (i64.const 0))";

#[test]
fn a_chain_shares_the_first_packs_fuel() {
    let load = |fuel| {
        let policy = limited(&["acme:a=pack:acme:b"], |l| l.call_fuel = fuel);
        page(policy).with(&[
            pack("b", &[]).run(turns(100_000, "(i64.const 7)")),
            pack("a", &["b"]).run(turns(100_000, NEXT)),
        ])
    };
    // A turn is 7 instructions, or a little more.
    let (one, two) = (1_000_000, 2_000_000);
    let mut enough = load(two);
    gives(enough.call("a"), 7);
    let mut short = load(one);
    gives(short.call("b"), 7);
    let got = short.call("a");
    assert!(matches!(got, Err(CallFailure::OutOfFuel)), "{got:?}");
}

#[test]
fn a_chain_shares_the_first_packs_time() {
    let policy = limited(&["acme:a=pack:acme:b"], |l| {
        l.call_fuel = u64::MAX / 2;
        l.event_fuel = u64::MAX / 2;
        l.call_deadline = Duration::from_millis(300);
        l.event_time = Duration::from_millis(300);
    });
    let forever = "(loop $l (br $l)) unreachable";
    let mut page = page(policy).with(&[pack("b", &[]).run(forever), pack("a", &["b"]).run(NEXT)]);
    let began = Instant::now();
    for got in [page.call("a"), page.event("a")] {
        assert!(matches!(got, Err(CallFailure::TimedOut)), "{got:?}");
    }
    assert!(
        began.elapsed() < Duration::from_secs(5),
        "{:?}",
        began.elapsed()
    );
}

#[test]
fn a_chain_shares_the_first_packs_memory() {
    // 40 MiB each, of 64.
    let grow = |then: &str| {
        format!(
            "(if (i32.eq (memory.grow (i32.const 640)) (i32.const -1)) (then unreachable)) {then}"
        )
    };
    let packs = || {
        [
            pack("b", &[]).run(grow("(i64.const 7)")),
            pack("a", &["b"]).run(grow(NEXT)),
            pack("d", &["b"]).run(NEXT),
        ]
    };
    let grants = ["acme:a=pack:acme:b", "acme:d=pack:acme:b"];
    let mut together = page(allow(&grants)).with(&packs());
    let got = together.call("a");
    assert!(matches!(got, Err(CallFailure::OutOfMemory)), "{got:?}");
    // It fits when only one of them grows, and the memory of a chain that
    // ended is not counted against the next.
    for _ in 0..5 {
        gives(together.event("d"), 7);
    }
}

#[test]
fn a_failure_names_the_pack_it_happened_in() {
    let grants = ["acme:a=pack:acme:b", "acme:b=pack:acme:c"];
    let mut page = page(allow(&grants)).with(&[
        pack("c", &[]).run("unreachable"),
        pack("b", &["c"]),
        pack("a", &["b"]),
    ]);
    match page.call("a") {
        Err(CallFailure::Trapped(m)) => assert_eq!(
            m,
            "package \"acme:b\": package \"acme:c\": wasm trap: wasm `unreachable` instruction executed"
        ),
        other => panic!("want trapped, got {other:?}"),
    }
}

#[test]
fn a_trace_is_told_of_a_call_between_packs() {
    let lines = Arc::new(Mutex::new(Vec::new()));
    let sink = lines.clone();
    let policy = PackPolicy {
        trace: Some(PackTrace::new(move |e| {
            sink.lock().unwrap().push(e.to_string());
        })),
        ..allow(&["acme:a=pack:acme:b"])
    };
    let mut page = page(policy).with(&[pack("b", &[]), pack("a", &["b"])]);
    gives(page.call("a"), 2);
    let lines = lines.lock().unwrap();
    let grant = r#"grant "acme:a" pack Some("acme:b") -> allowed"#;
    assert!(lines.iter().any(|l| l == grant), "{lines:#?}");
    let call =
        r#"pack "acme:b" "acme:b/api@0.1.0#run" [S64(0)] from "acme:a" -> Ok([S64(1)]) fuel="#;
    assert!(lines.iter().any(|l| l.starts_with(call)), "{lines:#?}");
}

/// A language's runtime imports what most of its packs never use. Such a pack
/// loads, and one that does use it fails with the function's name.
#[test]
fn a_wasi_interface_with_nothing_behind_it_is_only_an_error_when_used() {
    let asks = |name, run: &str| {
        let mut pack = pack(name, &[]).run(run);
        // As a runtime does, one interface takes a resource from another.
        pack.imports = r#"
          (import "wasi:sockets/network@0.2.0" (instance $network
            (export "network" (type (sub resource)))))
          (alias export $network "network" (type $net))
          (import "wasi:sockets/instance-network@0.2.0" (instance $sockets
            (export "network" (type $n (eq $net)))
            (export "instance-network" (func (result (own $n))))))
          (core func $b-run (canon lower (func $sockets "instance-network")))
          (import "wasi:sockets/tcp@0.2.0" (instance
            (export "network" (type $m (eq $net)))
            (export "tcp-socket" (type $socket (sub resource)))
            (export "udp-socket" (type $other (sub resource)))
            (export "[method]tcp-socket.bind" (func
              (param "self" (borrow $socket)) (param "network" (borrow $m))
              (param "other" (borrow $other))))))
          (import "wasi:random/insecure-seed@0.2.0" (instance
            (export "insecure-seed" (func (result (tuple u64 u64))))))
          (import "runtime:init/types" (instance (type $byte u8) (export "t" (type (eq $byte)))))"#;
        pack
    };
    let mut page = page(PackPolicy::default()).with(&[asks("a", "(i64.const 7)")]);
    gives(page.call("a"), 7);
    gives(page.event("a"), 7);

    let strict = PackPolicy {
        strict: true,
        ..PackPolicy::default()
    };
    match self::page(strict).load(&asks("a", "(i64.const 7)")) {
        Err(LoadError::ForbiddenImport(name)) => assert_eq!(name, "wasi:sockets/network@0.2.0"),
        other => panic!("want forbidden-import, got {other:?}"),
    }

    let mut uses = asks("b", "(i64.extend_i32_u (call $net))");
    uses.core_imports = r#"(import "uses" "net" (func $net (result i32)))"#;
    uses.core_with = r#"(export "net" (func $b-run))"#;
    let mut page = self::page(PackPolicy::default()).with(&[uses]);
    match page.call("b") {
        Err(CallFailure::Trapped(m)) => assert_eq!(
            m,
            "it called wasi:sockets/instance-network@0.2.0#instance-network, which this host \
             gives no pack"
        ),
        other => panic!("want trapped, got {other:?}"),
    }
}

/// One page through the real player, which `Strict="true"` and the person's
/// `--strict` each hold to strict mode.
#[test]
fn a_page_draws_what_a_pack_got_from_another() {
    let Some(player) = std::env::var_os("GOOEY_PLAYER_WASM") else {
        assert!(
            std::env::var_os("CI").is_none(),
            "GOOEY_PLAYER_WASM is unset"
        );
        return;
    };
    // Once for every run below.
    let player = wasmtime::Engine::new(&player_config::config())
        .and_then(|e| e.precompile_component(&std::fs::read(player).unwrap()))
        .unwrap();
    let packs = [pack("b", &[]), pack("a", &["b"])];
    let here = page(PackPolicy::default());
    let entries = packs.each_ref().map(|p| {
        let (name, wasm) = (p.name, p.wasm());
        std::fs::write(here.dir.join(format!("{name}.wasm")), &wasm).unwrap();
        let digest = digest(&wasm);
        format!(r#"<Package Id="acme:{name}" Mode="wasm" Source="{name}.wasm" Digest="{digest}"/>"#)
    });
    let snapshot = |block: &str, policy: PackPolicy| {
        let text = format!(
            r#"<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:a="acme:a" xmlns:b="acme:b">
                 <Gooey.Packages{block}>{}</Gooey.Packages>
                 <Text>a says {{{{a:F}}}}</Text>
               </Gooey>"#,
            entries.concat()
        );
        std::fs::write(here.dir.join("page.gooey"), text).unwrap();
        let (out, err) = (
            MemoryOutputPipe::new(1 << 16),
            MemoryOutputPipe::new(1 << 16),
        );
        let options = PlayerOptions {
            args: ["gooey", "--snapshot", "20x2", "/page.gooey"]
                .map(String::from)
                .into(),
            env: vec![],
            dir: here.dir.clone(),
            processes: None,
            console_size: None,
            packs: policy,
            view: None,
            stdin: None,
            stdout: Some(Box::new(out.clone())),
            stderr: Some(Box::new(err.clone())),
        };
        // SAFETY: compiled above, and kept in memory.
        let code = unsafe { run_precompiled_player(&player, options) };
        let text = |pipe: MemoryOutputPipe| String::from_utf8_lossy(&pipe.contents()).into_owned();
        (code.unwrap(), text(out), text(err))
    };
    let grants = ["acme:a=pack:acme:b"];
    let (code, out, err) = snapshot("", allow(&grants));
    assert!(
        code == 0 && out.starts_with("a says 2\n"),
        "{code} {out:?} {err}"
    );

    let strict = PackPolicy {
        strict: true,
        ..allow(&grants)
    };
    for (block, policy) in [("", strict.clone()), (r#" Strict="true""#, allow(&grants))] {
        let (code, _, err) = snapshot(block, policy);
        assert!(
            code == 1 && err.contains("acme:b/api@0.1.0"),
            "{code} {err}"
        );
    }
    // The page has no way to turn it off.
    for block in [r#" Strict="false""#, r#" Strict="""#] {
        let (code, _, err) = snapshot(block, strict.clone());
        assert!(
            code == 1 && err.contains("can only turn strict mode on"),
            "{code} {err}"
        );
    }
    let (code, _, err) = snapshot("", allow(&["acme:b=pack:acme:a"]));
    let flag = "--allow acme:a=pack:acme:b";
    assert!(code == 1 && err.contains(flag), "{code} {err}");
}
