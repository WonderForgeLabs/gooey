//! Packs run as functions (`packs::node`,
//! `docs/specs/2026-12-24-functions-runtime.md` §3 and §7), each a small
//! component (`support/mini.rs`).

mod support;

use std::path::PathBuf;
use std::sync::atomic::{AtomicU32, Ordering};
use std::sync::{Arc, Barrier, Mutex};
use std::time::{Duration, Instant};

use gooey_host::Grant;
use gooey_host::packs::node::{
    Call, Deployed, Doing, Done, Failed, Instance, Keep, Node, NodeLimits, STACK,
};
use gooey_host::packs::{PackHost, PackLimits, PackPolicy, PackTrace};
use gooey_host::player::gooey::host::packs::{CallError, CallFailure, LoadError, Value};
use support::mini::{Pack, digest, pack};

/// What `worker`'s function does with its argument: any other number is how
/// many milliseconds it takes. It answers how many calls its instance has
/// had.
const TRAP: i64 = -1;
const FOREVER: i64 = -2;
const GROW: i64 = -3;

/// What `GROW` takes, in bytes.
const GROWN: usize = 160 << 16;

fn worker(name: &'static str) -> Pack {
    let mut pack = pack(name, &[]).run(
        r#"(local $until i64)
        (if (i64.eq (local.get 0) (i64.const -1)) (then unreachable))
        (if (i64.eq (local.get 0) (i64.const -2)) (then (loop $l (br $l))))
        (if (i64.eq (local.get 0) (i64.const -3))
          (then (drop (memory.grow (i32.const 160)))))
        (if (i64.gt_s (local.get 0) (i64.const 0)) (then
          (local.set $until (i64.add (call $now)
            (i64.mul (local.get 0) (i64.const 1000000))))
          (loop $l (br_if $l (i64.lt_u (call $now) (local.get $until))))))
        (i64.store (i32.const 1024) (i64.add (i64.load (i32.const 1024)) (i64.const 1)))
        (i64.load (i32.const 1024))"#,
    );
    pack.imports = r#"(import "wasi:clocks/monotonic-clock@0.2.0" (instance $clock
        (export "now" (func (result u64)))))
      (core func $now (canon lower (func $clock "now")))"#;
    pack.core_imports = r#"(import "uses" "now" (func $now (result i64)))"#;
    pack.core_with = r#"(export "now" (func $now))"#;
    pack
}

struct Files(PathBuf);

impl Drop for Files {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

struct Served {
    node: Arc<Node>,
    _files: Files,
}

/// A policy in which `test` may call each of `packs`.
fn policy(packs: &[Pack]) -> PackPolicy {
    let allow = |p: &Pack| Grant::parse(&format!("test=pack:acme:{}", p.name)).unwrap();
    PackPolicy {
        grants: packs.iter().map(allow).collect(),
        ..PackPolicy::default()
    }
}

fn load(
    policy: PackPolicy,
    limits: NodeLimits,
    packs: &[(Pack, Keep)],
) -> Result<Served, (String, LoadError)> {
    static NEXT: AtomicU32 = AtomicU32::new(0);
    let n = NEXT.fetch_add(1, Ordering::Relaxed);
    let dir = std::env::temp_dir().join(format!("gooey-node-{}-{n}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    let files = Files(dir.clone());
    let deployed = packs.iter().map(|(pack, keep)| {
        let (source, wasm) = (format!("{}.wasm", pack.name), pack.wasm());
        std::fs::write(dir.join(&source), &wasm).unwrap();
        Deployed {
            id: format!("acme:{}", pack.name),
            source,
            digest: digest(&wasm),
            keep: *keep,
        }
    });
    let deployed = deployed.collect();
    let node = Node::new(PackHost::new(dir, policy).unwrap(), deployed, limits)?;
    Ok(Served {
        node: Arc::new(node),
        _files: files,
    })
}

/// A node with one worker, `acme:w`, that `test` may call.
fn one(keep: Keep, limits: NodeLimits) -> Served {
    let packs = [(worker("w"), keep)];
    load(policy(&[worker("w")]), limits, &packs).unwrap()
}

fn asks(package: &str, n: i64) -> Call {
    Call {
        within: gooey_host::telemetry::Context::new(),
        caller: "test".into(),
        package: format!("acme:{package}"),
        function: "F".into(),
        args: vec![Value::Int(n)],
        time: Duration::from_secs(60),
    }
}

/// Runs `calls` side by side, and gives their ends in that order.
fn together(node: &Arc<Node>, calls: Vec<Call>) -> Vec<Done> {
    let start = Arc::new(Barrier::new(calls.len()));
    let threads: Vec<_> = calls
        .into_iter()
        .map(|call| {
            let (node, start) = (node.clone(), start.clone());
            in_thread(move || {
                start.wait();
                node.call(call)
            })
        })
        .collect();
    threads.into_iter().map(|t| t.join().unwrap()).collect()
}

fn in_thread<T: Send + 'static>(
    f: impl FnOnce() -> T + Send + 'static,
) -> std::thread::JoinHandle<T> {
    let thread = std::thread::Builder::new().stack_size(STACK);
    thread.spawn(f).unwrap()
}

#[track_caller]
fn gives(done: &Done, instance: Instance, want: i64) {
    assert!(
        matches!(done.answer, Ok(Value::Int(n)) if n == want) && done.instance == Some(instance),
        "{done:?}, want {want} from {instance:?}"
    );
}

/// Waits until `node` is as `what` says.
#[track_caller]
fn wait(node: &Node, what: impl Fn(&Doing) -> bool) {
    let end = Instant::now() + Duration::from_secs(60);
    while !what(&node.doing()[0]) {
        assert!(Instant::now() < end, "{:?}", node.doing());
        std::thread::sleep(Duration::from_millis(2));
    }
}

#[test]
fn a_warm_instance_is_used_again() {
    let served = one(Keep::default(), NodeLimits::default());
    let node = &served.node;
    // Loading a package leaves none warm.
    assert_eq!(node.doing()[0].warm, 0);
    let first = node.call(asks("w", 0));
    gives(&first, Instance::Started, 1);
    assert!(first.started > Duration::ZERO);
    assert_eq!(node.doing()[0].warm, 1);
    let second = node.call(asks("w", 0));
    gives(&second, Instance::Warm, 2);
    assert_eq!(second.started, Duration::ZERO);
    assert!(second.fuel > Some(0));
}

#[test]
fn a_call_that_finds_none_free_starts_one() {
    let served = one(Keep::default(), NodeLimits::default());
    let done = together(&served.node, vec![asks("w", 300), asks("w", 300)]);
    for d in &done {
        gives(d, Instance::Started, 1);
    }
    assert_eq!(served.node.doing()[0].warm, 2);
}

#[test]
fn those_past_the_most_wait_their_turn() {
    let keep = Keep {
        most: 1,
        ..Keep::default()
    };
    let served = one(keep, NodeLimits::default());
    let mut done = together(&served.node, (0..3).map(|_| asks("w", 100)).collect());
    done.sort_by_key(|d| d.waited);
    // One instance ran them all, one after the other.
    gives(&done[0], Instance::Started, 1);
    gives(&done[1], Instance::Warm, 2);
    gives(&done[2], Instance::Warm, 3);
    assert!(done[2].waited > done[1].waited, "{done:?}");
    assert!(done[1].waited > done[0].waited, "{done:?}");
}

/// The node's own limit holds across packages, and a call that waits for one
/// package does not hold up another's.
#[test]
fn a_node_runs_so_many_and_no_more() {
    let keep = Keep {
        most: 1,
        ..Keep::default()
    };
    let limits = NodeLimits {
        running: 2,
        ..NodeLimits::default()
    };
    let packs = ["w", "x", "y"].map(worker);
    let served = load(policy(&packs), limits, &packs.map(|p| (p, keep))).unwrap();
    let node = &served.node;
    let calls = vec![asks("w", 1000), asks("w", 1000), asks("x", 100)];
    let done = together(node, calls);
    // x ran beside the first w, whatever order they came in. Half a call's
    // time is far from both ends: the three do not come at one moment.
    let half = Duration::from_millis(500);
    assert!(done[2].waited < half, "{done:?}");

    let calls = vec![asks("w", 1000), asks("x", 1000), asks("y", 1000)];
    let mut waited: Vec<_> = together(node, calls).iter().map(|d| d.waited).collect();
    waited.sort();
    assert!(waited[2] > half, "{waited:?}");
    assert!(waited[1] < half, "{waited:?}");
}

#[test]
fn a_full_queue_is_refused_at_once() {
    let keep = Keep {
        most: 1,
        ..Keep::default()
    };
    let limits = NodeLimits {
        waiting: 1,
        ..NodeLimits::default()
    };
    let served = one(keep, limits);
    let node = served.node.clone();
    let runs = in_thread(move || node.call(asks("w", 2000)));
    wait(&served.node, |d| d.busy == 1);
    let node = served.node.clone();
    let waits = in_thread(move || node.call(asks("w", 0)));
    wait(&served.node, |d| d.waiting == 1);
    let began = Instant::now();
    let refused = served.node.call(asks("w", 0));
    assert!(
        matches!(&refused.answer, Err(Failed::Busy(m)) if m == "1 calls wait for this package already"),
        "{refused:?}"
    );
    assert!(began.elapsed() < Duration::from_secs(1));
    gives(&runs.join().unwrap(), Instance::Started, 1);
    gives(&waits.join().unwrap(), Instance::Warm, 2);
}

#[test]
fn one_deadline_is_for_waiting_and_running() {
    let keep = Keep {
        most: 1,
        ..Keep::default()
    };
    let served = one(keep, NodeLimits::default());
    let node = served.node.clone();
    let runs = in_thread(move || node.call(asks("w", 1500)));
    wait(&served.node, |d| d.busy == 1);
    let hurried = |n| Call {
        time: Duration::from_millis(200),
        ..asks("w", n)
    };
    let done = served.node.call(hurried(0));
    assert!(matches!(done.answer, Err(Failed::Waited)), "{done:?}");
    assert_eq!(done.instance, None);
    // It left the queue.
    assert_eq!(served.node.doing()[0].waiting, 0);
    gives(&runs.join().unwrap(), Instance::Started, 1);

    for _ in 0..4 {
        let began = Instant::now();
        let done = served.node.call(hurried(60_000));
        assert!(
            matches!(done.answer, Err(Failed::Ran(CallFailure::TimedOut))),
            "{done:?}"
        );
        assert!(began.elapsed() < Duration::from_secs(5));
    }
    // A caller in a hurry does not pause the package for the others.
    assert!(!served.node.doing()[0].paused);
}

#[test]
fn a_call_with_time_enough_that_runs_out_of_it_counts() {
    let limits = NodeLimits {
        patience: Duration::from_millis(500),
        pause: Duration::from_secs(30),
        ..NodeLimits::default()
    };
    let served = one(Keep::default(), limits);
    let paused_after = |ms| {
        for _ in 0..3 {
            let done = served.node.call(Call {
                time: Duration::from_millis(ms),
                ..asks("w", 60_000)
            });
            assert!(
                matches!(done.answer, Err(Failed::Ran(CallFailure::TimedOut))),
                "{done:?}"
            );
        }
        served.node.doing()[0].paused
    };
    assert!(!paused_after(400));
    assert!(paused_after(700));
}

#[test]
fn an_instance_that_fails_is_not_used_again() {
    let served = one(Keep::default(), NodeLimits::default());
    let node = &served.node;
    gives(&node.call(asks("w", 0)), Instance::Started, 1);
    let done = node.call(asks("w", TRAP));
    assert!(
        matches!(&done.answer, Err(Failed::Ran(CallFailure::Trapped(_)))),
        "{done:?}"
    );
    assert_eq!(done.instance, Some(Instance::Warm));
    assert_eq!(node.doing()[0].warm, 0);
    gives(&node.call(asks("w", 0)), Instance::Started, 1);
}

#[test]
fn a_package_that_keeps_failing_is_paused_and_tried_again() {
    let limits = NodeLimits {
        pause: Duration::from_secs(1),
        ..NodeLimits::default()
    };
    let served = one(Keep::default(), limits);
    let node = &served.node;
    let paused = |most: u64| {
        let done = node.call(asks("w", 0));
        match done.answer {
            Err(Failed::Paused(left)) => assert!(left <= Duration::from_millis(most), "{left:?}"),
            other => panic!("want paused, got {other:?}"),
        }
    };
    let fail = || {
        let done = node.call(asks("w", TRAP));
        assert!(matches!(done.answer, Err(Failed::Ran(_))), "{done:?}");
    };
    fail();
    fail();
    gives(&node.call(asks("w", 0)), Instance::Started, 1);
    // An answer starts the count again.
    fail();
    fail();
    fail();
    paused(1000);
    assert!(node.doing()[0].paused);
    wait(node, |d| !d.paused);
    // Twice as long the second time.
    fail();
    match node.call(asks("w", 0)).answer {
        Err(Failed::Paused(left)) => assert!(left > Duration::from_secs(1), "{left:?}"),
        other => panic!("want paused, got {other:?}"),
    }
    paused(2000);
    wait(node, |d| !d.paused);
    gives(&node.call(asks("w", 0)), Instance::Started, 1);
    fail();
    assert!(!node.doing()[0].paused);
}

/// Those that wait when a package is paused are told so, and not left there.
#[test]
fn a_pause_answers_those_that_wait() {
    let keep = Keep {
        most: 1,
        ..Keep::default()
    };
    let limits = NodeLimits {
        failures: 1,
        // Out of fuel or out of time, as fast as the machine is: both count.
        patience: Duration::from_secs(1),
        ..NodeLimits::default()
    };
    let served = one(keep, limits);
    let node = served.node.clone();
    let fails = in_thread(move || {
        let two = Call {
            time: Duration::from_secs(3),
            ..asks("w", FOREVER)
        };
        node.call(two)
    });
    wait(&served.node, |d| d.busy == 1);
    let node = served.node.clone();
    let waits = in_thread(move || node.call(asks("w", 0)));
    wait(&served.node, |d| d.waiting == 1);
    let failed = fails.join().unwrap();
    assert!(matches!(failed.answer, Err(Failed::Ran(_))), "{failed:?}");
    let waited = waits.join().unwrap();
    assert!(
        matches!(waited.answer, Err(Failed::Paused(_))),
        "{waited:?}"
    );
    assert_eq!(served.node.doing()[0].waiting, 0);
}

#[test]
fn an_idle_instance_ends_when_it_is_old() {
    let limits = NodeLimits {
        idle: Duration::from_millis(200),
        ..NodeLimits::default()
    };
    let served = one(Keep::default(), limits);
    gives(&served.node.call(asks("w", 0)), Instance::Started, 1);
    assert!(served.node.memory() > 0);
    wait(&served.node, |d| d.warm == 0);
    // Its memory went with it.
    let end = Instant::now() + Duration::from_secs(60);
    while served.node.memory() > 0 {
        assert!(Instant::now() < end, "{} bytes stay", served.node.memory());
        std::thread::sleep(Duration::from_millis(2));
    }
    gives(&served.node.call(asks("w", 0)), Instance::Started, 1);
}

#[test]
fn the_least_are_there_before_a_call_and_stay() {
    let keep = Keep {
        least: 2,
        ..Keep::default()
    };
    let limits = NodeLimits {
        idle: Duration::from_millis(50),
        memory_bytes: 0,
        ..NodeLimits::default()
    };
    let served = one(keep, limits);
    assert_eq!(served.node.doing()[0].warm, 2);
    gives(&served.node.call(asks("w", 0)), Instance::Warm, 1);
    // Longer than idle, and past the memory.
    std::thread::sleep(Duration::from_millis(300));
    assert_eq!(served.node.doing()[0].warm, 2);
    // One that failed is replaced.
    let done = served.node.call(asks("w", TRAP));
    assert_eq!(done.instance, Some(Instance::Warm));
    wait(&served.node, |d| d.warm == 2);
}

/// One that runs a call will be there for the next, so it is one of the least.
#[test]
fn past_the_memory_a_busy_one_is_one_of_the_least() {
    let keep = Keep {
        least: 1,
        ..Keep::default()
    };
    let limits = NodeLimits {
        memory_bytes: 0,
        ..NodeLimits::default()
    };
    let served = one(keep, limits);
    let node = served.node.clone();
    let long = in_thread(move || node.call(asks("w", 2000)));
    wait(&served.node, |d| d.busy == 1);
    gives(&served.node.call(asks("w", 0)), Instance::Started, 1);
    let doing = &served.node.doing()[0];
    assert_eq!((doing.busy, doing.warm), (1, 0), "{doing:?}");
    assert!(long.join().unwrap().answer.is_ok());
    assert_eq!(served.node.doing()[0].warm, 1);
}

#[test]
fn past_the_memory_the_one_idle_longest_ends_first() {
    let packs = ["w", "x"].map(worker);
    let limits = NodeLimits {
        // Room for one that has grown, and one that has not.
        memory_bytes: GROWN + (4 << 16),
        ..NodeLimits::default()
    };
    let packs_kept = packs.each_ref().map(|p| (worker(p.name), Keep::default()));
    let served = load(policy(&packs), limits, &packs_kept).unwrap();
    let node = &served.node;
    let warm = || node.doing().iter().map(|d| d.warm).collect::<Vec<_>>();
    gives(&node.call(asks("w", GROW)), Instance::Started, 1);
    gives(&node.call(asks("x", 0)), Instance::Started, 1);
    assert_eq!(warm(), [1, 1]);
    assert!(node.memory() > GROWN, "{}", node.memory());
    gives(&node.call(asks("x", GROW)), Instance::Warm, 2);
    assert_eq!(warm(), [0, 1]);
    assert!(node.memory() < 2 * GROWN, "{}", node.memory());
}

#[test]
fn a_clean_package_gives_each_call_a_new_instance() {
    let keep = Keep {
        least: 1,
        clean: true,
        ..Keep::default()
    };
    let served = one(keep, NodeLimits::default());
    // The spare one has run no call either, and is replaced.
    for _ in 0..3 {
        wait(&served.node, |d| d.warm == 1);
        gives(&served.node.call(asks("w", 0)), Instance::Warm, 1);
    }
    // While the call still runs.
    wait(&served.node, |d| d.warm == 1);
    let node = served.node.clone();
    let runs = in_thread(move || node.call(asks("w", 1500)));
    wait(&served.node, |d| d.busy == 1 && d.warm == 1);
    gives(&runs.join().unwrap(), Instance::Warm, 1);

    let served = one(Keep { least: 0, ..keep }, NodeLimits::default());
    for _ in 0..2 {
        gives(&served.node.call(asks("w", 0)), Instance::Started, 1);
        assert_eq!(served.node.doing()[0].warm, 0);
    }
}

#[test]
fn only_who_was_granted_it_may_call() {
    let packs = ["w", "x"].map(worker);
    let only_w = policy(&packs[..1]);
    let kept = packs.map(|p| (p, Keep::default()));
    let served = load(only_w, NodeLimits::default(), &kept).unwrap();
    gives(&served.node.call(asks("w", 0)), Instance::Started, 1);
    let refused = |call: Call, want: &str| {
        let done = served.node.call(call);
        assert!(
            matches!(&done.answer, Err(Failed::Refused(m)) if m == want),
            "{done:?}"
        );
        assert_eq!(done.instance, None);
    };
    refused(
        asks("x", 0),
        r#""test" is not allowed to call the package "acme:x""#,
    );
    let other = Call {
        caller: "other".into(),
        ..asks("w", 0)
    };
    refused(
        other,
        r#""other" is not allowed to call the package "acme:w""#,
    );
}

#[test]
fn what_is_not_there_is_unknown() {
    let served = one(Keep::default(), NodeLimits::default());
    let unknown = |call: Call, want: &str| {
        let done = served.node.call(call);
        assert!(
            matches!(&done.answer, Err(Failed::Unknown(m)) if m == want),
            "{done:?}"
        );
    };
    unknown(asks("nope", 0), r#"there is no package "acme:nope""#);
    let other = Call {
        function: "G".into(),
        ..asks("w", 0)
    };
    unknown(other, r#""acme:w" has no function "G""#);
}

#[test]
fn a_package_that_does_not_load_is_named() {
    let (a, b) = (pack("a", &["b"]), pack("b", &[]));
    // a uses b, and nobody allowed it.
    let kept = [(b, Keep::default()), (a, Keep::default())];
    let error = load(PackPolicy::default(), NodeLimits::default(), &kept);
    let Err((id, LoadError::Refused(_))) = error else {
        panic!("it loaded");
    };
    assert_eq!(id, "acme:a");
}

/// The pack's `check` runs before each call, as it does when a page loads: a
/// call that it refuses does not run, and its instance stays.
#[test]
fn a_call_that_the_pack_refuses_does_not_run() {
    // It lets through one argument that is one character long, and answers
    // with what it was told of any other: a text that is known as
    // `bad-arguments`, and a value that is not as `failed`.
    let picky = || Pack {
        check: r#"(if (result i32) (i32.eq (i32.load offset=8 (local.get 2)) (i32.const 1))
          (then (i32.const 256))
          (else
            (i32.store8 (i32.const 272) (i32.const 1))
            (i32.store8 (i32.const 276)
              (i32.add (i32.const 1) (i32.load8_u (local.get 2))))
            (i32.store (i32.const 280) (i32.load offset=4 (local.get 2)))
            (i32.store (i32.const 284) (i32.load offset=8 (local.get 2)))
            (i32.const 272)))"#,
        ..worker("w")
    };
    // One failure would pause it.
    let limits = NodeLimits {
        failures: 1,
        ..NodeLimits::default()
    };
    let served = load(policy(&[picky()]), limits, &[(picky(), Keep::default())]).unwrap();
    let with = |value: Value| Call {
        args: vec![value],
        ..asks("w", 0)
    };
    gives(&served.node.call(asks("w", 0)), Instance::Started, 1);
    for (value, want) in [
        (Value::Int(-1), CallError::BadArguments("-1".into())),
        (
            Value::Text("some".into()),
            CallError::BadArguments("some".into()),
        ),
        (Value::Boolean(true), CallError::BadArguments("true".into())),
        (Value::Float(0.5), CallError::Failed("argument1".into())),
    ] {
        let done = served.node.call(with(value));
        assert!(
            matches!(&done.answer, Err(Failed::Ran(CallFailure::Pack(e)))
                if format!("{e:?}") == format!("{want:?}")),
            "{done:?}, want {want:?}"
        );
        assert_eq!(done.instance, Some(Instance::Warm));
    }
    // It counts its calls, and had none of those.
    gives(&served.node.call(asks("w", 0)), Instance::Warm, 2);
}

/// A pack that waits as many milliseconds as its argument, or until its call
/// must end, and answers its argument.
fn sleeper(name: &'static str) -> Pack {
    let mut pack = pack(name, &[]).run(
        r#"(local $timer i32)
        (local.set $timer (call $after (i64.mul (local.get 0) (i64.const 1000000))))
        (call $block (local.get $timer))
        (call $drop (local.get $timer))
        (local.get 0)"#,
    );
    pack.imports = r#"(import "wasi:io/poll@0.2.0" (instance $poll
        (export "pollable" (type $pollable (sub resource)))
        (export "[method]pollable.block" (func (param "self" (borrow $pollable))))))
      (alias export $poll "pollable" (type $pollable))
      (import "wasi:clocks/monotonic-clock@0.2.0" (instance $clock
        (alias outer 1 $pollable (type $outer))
        (export "pollable" (type $timer (eq $outer)))
        (export "subscribe-duration" (func (param "when" u64) (result (own $timer))))))
      (core func $after (canon lower (func $clock "subscribe-duration")))
      (core func $block (canon lower (func $poll "[method]pollable.block")))
      (core func $drop (canon resource.drop $pollable))"#;
    pack.core_imports = r#"(import "uses" "after" (func $after (param i64) (result i32)))
      (import "uses" "block" (func $block (param i32)))
      (import "uses" "drop" (func $drop (param i32)))"#;
    pack.core_with = r#"(export "after" (func $after)) (export "block" (func $block))
      (export "drop" (func $drop))"#;
    pack
}

/// The package that a warm instance calls was there for its earlier calls
/// too, and waits as long as this one may.
#[test]
fn what_a_function_calls_has_the_later_calls_deadline() {
    let packs = || {
        let through = pack("a", &["b"]).run("(call $b (local.get 0))");
        [sleeper("b"), through]
    };
    let mut policy = policy(&packs());
    policy
        .grants
        .push(Grant::parse("acme:a=pack:acme:b").unwrap());
    let kept = packs().map(|p| (p, Keep::default()));
    let served = load(policy, NodeLimits::default(), &kept).unwrap();
    let short = Duration::from_secs(2);
    let first = served.node.call(Call {
        time: short,
        ..asks("a", 0)
    });
    gives(&first, Instance::Started, 0);
    // That call's time is over.
    std::thread::sleep(short);
    let second = served.node.call(asks("a", 500));
    gives(&second, Instance::Warm, 500);
    assert!(second.ran >= Duration::from_millis(500), "{second:?}");
}

/// A pack that calls another: the one it calls stays warm with it.
#[test]
fn a_function_calls_another_package() {
    let packs = || [worker("b"), pack("a", &["b"])];
    let mut policy = policy(&packs());
    policy
        .grants
        .push(Grant::parse("acme:a=pack:acme:b").unwrap());
    let kept = packs().map(|p| (p, Keep::default()));
    let served = load(policy, NodeLimits::default(), &kept).unwrap();
    // a is 1 + b, and b counts its calls.
    gives(&served.node.call(asks("a", 0)), Instance::Started, 2);
    gives(&served.node.call(asks("a", 0)), Instance::Warm, 3);
    let memory = served.node.memory();
    gives(&served.node.call(asks("b", 0)), Instance::Started, 1);
    // Both of a's instances count.
    assert_eq!(served.node.memory(), memory / 2 * 3);
}

#[test]
fn the_trace_is_told_of_a_call() {
    let lines: Arc<Mutex<Vec<String>>> = Arc::default();
    let into = lines.clone();
    let policy = PackPolicy {
        trace: Some(PackTrace::new(move |e| {
            into.lock().unwrap().push(e.to_string());
        })),
        ..policy(&[worker("w")])
    };
    let kept = [(worker("w"), Keep::default())];
    let served = load(policy, NodeLimits::default(), &kept).unwrap();
    served.node.call(asks("w", 0));
    let lines = lines.lock().unwrap();
    let call = lines.last().unwrap();
    assert!(
        call.starts_with(
            r#"function "acme:w" "F" [Value::Int(0)] from "test" -> Ok(Value::Int(1)) fuel="#
        ),
        "{call}"
    );
    assert!(
        lines.contains(&r#"grant "test" pack Some("acme:w") -> allowed"#.to_string()),
        "{lines:?}"
    );
}

/// Many threads, short waits, failures and small limits at once: every call
/// ends, and the counts come back to nothing.
#[test]
fn nothing_is_lost_under_load() {
    let keep = Keep {
        most: 3,
        ..Keep::default()
    };
    let limits = NodeLimits {
        running: 4,
        waiting: 8,
        pause: Duration::from_millis(5),
        idle: Duration::from_millis(20),
        memory_bytes: 5 << 17,
        ..NodeLimits::default()
    };
    let packs = ["w", "x"].map(worker);
    let served = load(policy(&packs), limits, &packs.map(|p| (p, keep))).unwrap();
    let threads: Vec<_> = (0..16)
        .map(|t: i64| {
            let node = served.node.clone();
            in_thread(move || {
                let mut answered = 0;
                for i in 0..100 {
                    let n = if (t + i) % 13 == 0 { TRAP } else { (t * i) % 3 };
                    let call = Call {
                        time: Duration::from_millis(if i % 7 == 0 { 2 } else { 60_000 }),
                        ..asks(if (t + i) % 2 == 0 { "w" } else { "x" }, n)
                    };
                    answered += i64::from(node.call(call).answer.is_ok());
                }
                answered
            })
        })
        .collect();
    let answered: i64 = threads.into_iter().map(|t| t.join().unwrap()).sum();
    assert!(answered > 0);
    for doing in served.node.doing() {
        assert_eq!((doing.busy, doing.waiting), (0, 0), "{doing:?}");
    }
    // And it still answers.
    std::thread::sleep(Duration::from_millis(200));
    let done = served.node.call(asks("w", 0));
    assert!(
        matches!(done.answer, Ok(_) | Err(Failed::Paused(_))),
        "{done:?}"
    );
}

/// The limits of a pack's own call hold here: its fuel.
#[test]
fn a_call_has_the_fuel_of_an_event_call() {
    let policy = PackPolicy {
        limits: PackLimits {
            event_fuel: 100_000,
            ..PackLimits::default()
        },
        ..policy(&[worker("w")])
    };
    let kept = [(worker("w"), Keep::default())];
    let served = load(policy, NodeLimits::default(), &kept).unwrap();
    for _ in 0..2 {
        gives_out(&served.node.call(asks("w", FOREVER)));
    }
    // Each call has all of it.
    for want in 1..20 {
        let done = served.node.call(asks("w", 0));
        assert!(matches!(done.answer, Ok(Value::Int(n)) if n == want));
    }
}

#[track_caller]
fn gives_out(done: &Done) {
    assert!(
        matches!(done.answer, Err(Failed::Ran(CallFailure::OutOfFuel))),
        "{done:?}"
    );
    assert_eq!(done.fuel, Some(100_000));
}
