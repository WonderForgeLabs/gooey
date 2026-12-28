//! Packs run as functions: a call names a package and a function, and gets a
//! warm instance, or one that is started when none is warm
//! (`docs/specs/2026-12-24-functions-runtime.md` §3, §7). This is one node,
//! for functions without a key: nothing is kept for a caller or a key between
//! two calls (a warm instance keeps its own memory, unless [`Keep::clean`]),
//! and nothing reaches another machine.
//!
//! A page's packs and a node's are the same: the same files, digests, grants
//! and limits, loaded by the same [`PackHost`]. What differs is who calls and
//! how many at once. [`Node::call`] runs on its caller's thread, which needs
//! room for [`STACK`], and so does [`Node::new`]'s.

use std::collections::{HashMap, VecDeque};
use std::sync::atomic::{AtomicUsize, Ordering::Relaxed};
use std::sync::mpsc::{self, RecvTimeoutError};
use std::sync::{Arc, Condvar, Mutex, MutexGuard};
use std::thread::JoinHandle;
use std::time::{Duration, Instant};

use opentelemetry::Context;
use wasmtime::component::InstancePre;

use super::{
    ArgShape, Asker, CallFailure, Exports, FunctionInfo, Host, Live, LoadError, PackEvent,
    PackHost, PackLimits, PackState, Signature, Value, call_error, call_failure, cut, ticks,
};
use crate::grants::{Gate, Package};
use crate::telemetry::Telemetry;

/// What a thread that runs [`Node::call`] needs: as an event call's
/// (`events.rs`).
pub const STACK: usize = crate::events::STACK;

/// What a node holds and how long, beside each call's own
/// [`PackLimits`]. §3 and §7 of the design say what each is for.
#[derive(Clone, Debug)]
pub struct NodeLimits {
    /// Calls that run at once, of all packages.
    pub running: usize,
    /// Calls of one package that may wait for an instance. The next one is
    /// refused.
    pub waiting: usize,
    /// How long an instance is kept with nothing to do.
    pub idle: Duration,
    /// The memory of all instances. Past it, the one idle longest ends
    /// first. Those that run a call are each held to
    /// [`PackLimits::memory_bytes`] and not to this.
    pub memory_bytes: usize,
    /// Failures in a row after which a package is paused, those of instances
    /// that [`Keep::least`] starts among them. After a pause, one more
    /// failure with no answer between pauses it again.
    pub failures: u32,
    /// The first pause. Each one after it, with no answer between, is twice
    /// as long, up to `longest_pause`.
    pub pause: Duration,
    pub longest_pause: Duration,
    /// The time from which on a call that runs out of it counts as a failure
    /// of its package. One that had less, because its caller is in a hurry
    /// or it waited long for its turn, says nothing about the package.
    pub patience: Duration,
}

impl Default for NodeLimits {
    fn default() -> Self {
        NodeLimits {
            running: 64,
            waiting: 64,
            idle: Duration::from_secs(15 * 60),
            memory_bytes: 1 << 30,
            failures: 3,
            pause: Duration::from_secs(1),
            longest_pause: Duration::from_secs(60),
            // Of the 30 s that a call has when nobody says otherwise.
            patience: Duration::from_secs(20),
        }
    }
}

/// How one package's instances are kept.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Keep {
    /// Instances that are started before a call needs them, and stay
    /// however long they are idle and whatever memory the node uses.
    pub least: usize,
    /// Calls of the package that run at once, and so the instances that run
    /// one. With `clean`, `least` idle ones are there beside them.
    pub most: usize,
    /// Each call gets an instance that has run no other call.
    pub clean: bool,
}

impl Default for Keep {
    fn default() -> Self {
        Keep {
            least: 0,
            most: 8,
            clean: false,
        }
    }
}

/// A package for a node to serve, as a page declares one.
#[derive(Clone, Debug)]
pub struct Deployed {
    pub id: String,
    pub source: String,
    pub digest: String,
    pub keep: Keep,
}

/// One call.
#[derive(Clone, Debug)]
pub struct Call {
    /// Who calls, as whoever took the call knows it from the connection. The
    /// policy is asked whether it may, as it is for a package that calls
    /// another: `CALLER=pack:PACKAGE` grants it. A name that is also a
    /// package's Id would have what that package was granted.
    pub caller: String,
    pub package: String,
    pub function: String,
    pub args: Vec<Value>,
    /// The time for all of it: waiting, starting and running. It is never
    /// more than [`PackLimits::event_time`].
    pub time: Duration,
    /// The span it is a part of, whose trace its own parts join
    /// ([`crate::telemetry`]). `Context::new()` for one in no trace.
    pub within: Context,
}

/// Why a call has no answer.
#[derive(Clone, Debug)]
pub enum Failed {
    /// No such package here, or it has no such function.
    Unknown(String),
    /// The policy does not let this caller call the package.
    Refused(String),
    /// As many calls run and wait as may.
    Busy(String),
    /// The package failed too often, and is tried again after this.
    Paused(Duration),
    /// Its time was over before it had an instance.
    Waited,
    /// It ran, or was started, and failed.
    Ran(CallFailure),
}

/// Where a call's instance came from.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Instance {
    /// It was there, idle.
    Warm,
    /// It was started for the call.
    Started,
}

/// A call's end, and where its time went.
#[derive(Clone, Debug)]
pub struct Done {
    pub answer: Result<Value, Failed>,
    /// `None` when it ended before it had one.
    pub instance: Option<Instance>,
    /// Until it had its turn.
    pub waited: Duration,
    /// Starting an instance; zero for a warm one.
    pub started: Duration,
    /// Inside the package.
    pub ran: Duration,
    /// The fuel its own code used.
    pub fuel: Option<u64>,
}

/// What one package is doing.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Doing {
    pub id: String,
    /// Instances with nothing to do.
    pub warm: usize,
    /// Calls that run.
    pub busy: usize,
    /// Calls that wait.
    pub waiting: usize,
    pub paused: bool,
}

/// What a loaded package offers.
#[derive(Clone, Debug)]
pub struct Offered {
    pub id: String,
    pub digest: String,
    pub functions: Vec<FunctionInfo>,
    pub signatures: Vec<Signature>,
}

/// One machine's functions.
pub struct Node {
    inner: Arc<Inner>,
    sweeper: Option<JoinHandle<()>>,
    /// It ticks the engine's clock, and its drop ends the programs that
    /// packs run.
    host: Mutex<PackHost>,
}

struct Inner {
    packages: Vec<Served>,
    by_id: HashMap<String, usize>,
    gate: Gate,
    limits: PackLimits,
    node: NodeLimits,
    trace: Option<super::PackTrace>,
    telemetry: Telemetry,
    /// The memory of every instance, those that run included.
    memory: Arc<AtomicUsize>,
    pools: Mutex<Pools>,
    /// Told when the sweeper has something to do before its next look.
    sweep: Condvar,
}

/// A package's part that does not change.
struct Served {
    offered: Offered,
    package: Package,
    pre: InstancePre<PackState>,
    exports: Exports,
    asker: Asker,
    keep: Keep,
}

#[derive(Default)]
struct Pools {
    /// One for each of [`Inner::packages`].
    of: Vec<Pool>,
    /// Calls that run, of all packages.
    running: usize,
    /// In the order they came.
    queue: VecDeque<Waiter>,
    next: u64,
    /// [`Inner::fill`] may have something to start.
    short: bool,
    closed: bool,
}

#[derive(Default)]
struct Pool {
    /// The one used last is at the end, and is taken first, so that those a
    /// quieter hour does not need grow old.
    idle: Vec<Idle>,
    busy: usize,
    waiting: usize,
    /// Failures since the last answer.
    failures: u32,
    /// Pauses since the last answer.
    pauses: u32,
    paused: Option<Instant>,
}

impl Pool {
    /// The instances that are there for a later call: one that must start
    /// clean is not, once a call has it.
    fn kept(&self, keep: &Keep) -> usize {
        self.idle.len() + if keep.clean { 0 } else { self.busy }
    }
}

struct Idle {
    live: Live,
    since: Instant,
}

/// A call that waits for its turn.
struct Waiter {
    number: u64,
    at: usize,
    go: mpsc::Sender<Result<(), Duration>>,
}

/// A call's turn: it counts as running until this is dropped.
struct Turn<'a> {
    inner: &'a Inner,
    at: usize,
}

impl Drop for Turn<'_> {
    fn drop(&mut self) {
        let mut pools = self.inner.lock();
        pools.running -= 1;
        pools.of[self.at].busy -= 1;
        self.inner.pass_on(&mut pools);
    }
}

impl Node {
    /// Loads `packages`, in order: one that another calls goes before it, as
    /// in a page. It compiles what was not kept from an earlier run
    /// ([`super::PackPolicy::compiled`]), so that no call waits for the
    /// compiler. The error names the package that did not load.
    pub fn new(
        mut host: PackHost,
        packages: Vec<Deployed>,
        node: NodeLimits,
    ) -> Result<Node, (String, LoadError)> {
        let ids: Vec<String> = packages.iter().map(|p| p.id.clone()).collect();
        let first = ids.first().cloned().unwrap_or_default();
        host.declare(ids)
            .map_err(|e| (first, LoadError::Invalid(e)))?;
        let mut served = Vec::new();
        let mut by_id = HashMap::new();
        for p in packages {
            let functions = host
                .load(p.id.clone(), p.source, p.digest.clone())
                .map_err(|e| (p.id.clone(), e))?;
            let loaded = host.packs.get_mut(&p.id).expect("it was just loaded");
            // The one that described itself was started for a page, whose
            // calls may not wait.
            loaded.live = None;
            by_id.insert(p.id.clone(), served.len());
            served.push(Served {
                offered: Offered {
                    id: p.id,
                    digest: p.digest,
                    functions,
                    signatures: loaded.signatures.clone(),
                },
                package: loaded.asker.package.clone(),
                pre: loaded.pre.clone(),
                exports: loaded.exports,
                asker: loaded.asker.clone(),
                keep: Keep {
                    most: p.keep.most.max(p.keep.least).max(1),
                    ..p.keep
                },
            });
        }
        let inner = Arc::new(Inner {
            pools: Mutex::new(Pools {
                of: served.iter().map(|_| Pool::default()).collect(),
                ..Pools::default()
            }),
            packages: served,
            by_id,
            gate: host.gate.clone(),
            limits: host.policy.limits.clone(),
            node,
            trace: host.policy.trace.clone(),
            telemetry: host.policy.telemetry.clone(),
            memory: Arc::default(),
            sweep: Condvar::new(),
        });
        // The first call waits for no compiler, the policy's included.
        inner.gate.ready();
        let weak = Arc::downgrade(&inner);
        (inner.telemetry).watch(weak, Inner::doing, |n| n.memory.load(Relaxed));
        // Those that are wanted warm are, before the first call.
        inner.fill();
        let sweeper = {
            let inner = inner.clone();
            std::thread::Builder::new()
                .name("gooey-node-sweep".into())
                .stack_size(STACK)
                .spawn(move || inner.keep_sweeping())
                .expect("starting the node's sweeper")
        };
        Ok(Node {
            inner,
            sweeper: Some(sweeper),
            host: Mutex::new(host),
        })
    }

    /// What it serves, in the order it was given.
    pub fn offers(&self) -> impl Iterator<Item = &Offered> {
        self.inner.packages.iter().map(|p| &p.offered)
    }

    pub fn offer(&self, id: &str) -> Option<&Offered> {
        let at = *self.inner.by_id.get(id)?;
        Some(&self.inner.packages[at].offered)
    }

    /// Why `caller` may not call `package`, when it is here and the policy
    /// does not let it.
    pub(crate) fn refuses(&self, caller: &str, package: &str) -> Option<Failed> {
        let at = *self.inner.by_id.get(package)?;
        self.inner.allowed(caller, at).err()
    }

    /// The end of a call that does not get as far as [`Node::call`], counted
    /// as one that does.
    pub(crate) fn turn_away(&self, package: &str, function: &str, why: Failed) -> Done {
        let done = Done::not_run(why, Duration::ZERO);
        let telemetry = self.telemetry();
        if telemetry.is_on() {
            telemetry.count(self.named(package, function).as_deref(), &done);
        }
        done
    }

    /// `PACKAGE/FUNCTION`, when it is here.
    fn named(&self, package: &str, function: &str) -> Option<String> {
        let mut functions = self.offer(package)?.functions.iter();
        let here = functions.any(|f| f.name == function);
        here.then(|| format!("{package}/{function}"))
    }

    /// What each package is doing now.
    pub fn doing(&self) -> Vec<Doing> {
        self.inner.doing()
    }

    /// What [`super::PackPolicy::telemetry`] was.
    pub fn telemetry(&self) -> &Telemetry {
        &self.inner.telemetry
    }

    /// Ends the programs that packs run, and starts no more: for an end that
    /// does not wait for the calls that run, and so drops no node.
    pub(crate) fn end_programs(&self) {
        let host = self.host.lock();
        host.unwrap_or_else(|poisoned| poisoned.into_inner())
            .children
            .close();
    }

    /// The linear memory of all its instances, in bytes.
    pub fn memory(&self) -> usize {
        self.inner.memory.load(Relaxed)
    }

    /// Runs one call to its end, on this thread.
    pub fn call(&self, call: Call) -> Done {
        let request = self
            .inner
            .trace
            .as_ref()
            .map(|_| format!("{:?} {:?} from {:?}", call.function, call.args, call.caller));
        let id = self.inner.trace.as_ref().map(|_| call.package.clone());
        // Only a function that is there gives its name to a metric.
        let on = self.inner.telemetry.is_on();
        let counted = on.then(|| Counted {
            telemetry: &self.inner.telemetry,
            function: self.named(&call.package, &call.function),
        });
        let done = self.inner.call(call);
        if let (Some(trace), Some(request), Some(id)) = (&self.inner.trace, request, id) {
            trace.tell(&PackEvent {
                op: "function",
                id,
                request,
                answer: format!("{:?}", done.answer),
                fuel: done.fuel,
            });
        }
        // Last, so that a panic up to here is counted, and as nothing else.
        if let Some(counted) = counted {
            (counted.telemetry).count(counted.function.as_deref(), &done);
        }
        done
    }
}

/// A call to count. Nobody may be there for it when gooey panics in it, so
/// that is counted here.
struct Counted<'a> {
    telemetry: &'a Telemetry,
    function: Option<String>,
}

impl Drop for Counted<'_> {
    fn drop(&mut self) {
        if std::thread::panicking() {
            self.telemetry.count_crash(self.function.as_deref());
        }
    }
}

impl Drop for Node {
    fn drop(&mut self) {
        self.inner.lock().closed = true;
        self.inner.sweep.notify_all();
        if let Some(sweeper) = self.sweeper.take() {
            let _ = sweeper.join();
        }
    }
}

impl Done {
    pub(crate) fn not_run(failed: Failed, waited: Duration) -> Done {
        Done {
            answer: Err(failed),
            instance: None,
            waited,
            started: Duration::ZERO,
            ran: Duration::ZERO,
            fuel: None,
        }
    }
}

impl Inner {
    fn lock(&self) -> MutexGuard<'_, Pools> {
        self.pools
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner())
    }

    fn doing(&self) -> Vec<Doing> {
        let pools = self.lock();
        let now = Instant::now();
        (self.packages.iter().zip(&pools.of))
            .map(|(p, pool)| Doing {
                id: p.offered.id.clone(),
                warm: pool.idle.len(),
                busy: pool.busy,
                waiting: pool.waiting,
                paused: pool.paused.is_some_and(|until| until > now),
            })
            .collect()
    }

    fn call(&self, call: Call) -> Done {
        let came = Instant::now();
        let due = came + call.time.min(self.limits.event_time);
        let at = match self.find(&call) {
            Ok(at) => at,
            Err(failed) => return Done::not_run(failed, Duration::ZERO),
        };
        let turn = match self.turn(at, due, &call.within) {
            Ok(turn) => turn,
            Err(failed) => return Done::not_run(failed, came.elapsed()),
        };
        let waited = came.elapsed();
        let served = &self.packages[at];

        let warm = self.lock().of[at].idle.pop();
        // The next one starts now, and not when this call ends.
        if served.keep.clean && served.keep.least > 0 {
            self.look();
        }
        let mut done = Done {
            answer: Err(Failed::Waited),
            instance: Some(match warm {
                Some(_) => Instance::Warm,
                None => Instance::Started,
            }),
            waited,
            started: Duration::ZERO,
            ran: Duration::ZERO,
            fuel: None,
        };
        let had = due.saturating_duration_since(Instant::now());
        let live = match warm {
            Some(idle) => Ok(idle.live),
            None => {
                let began = Instant::now();
                let span = self.telemetry.work(&call.within, "start");
                let live = self.start(served, due);
                done.started = began.elapsed();
                if let (Some(span), Err(_)) = (&span, &live) {
                    span.failed("not_started");
                }
                live
            }
        };
        let mut live = match live {
            Ok(live) => live,
            Err(failure) => {
                self.failed(at, &failure, had);
                done.answer = Err(Failed::Ran(failure));
                return done;
            }
        };

        let began = Instant::now();
        let limits = &self.limits;
        let part = |live: &mut Live, name| {
            let part = self.telemetry.work(&call.within, name);
            if let Some(part) = &part {
                live.store.data_mut().span = part.context().clone();
            }
            part
        };
        let out = live.renew(limits, due, call.within.clone()).and_then(|()| {
            // A request is written once, like a call in a page, so it gets
            // the check that one gets when the page loads.
            let shapes = call.args.iter().enumerate().map(shape).collect();
            let check = {
                let _check = part(&mut live, "check");
                (live.check).call(&mut live.store, (call.function.clone(), shapes))?
            };
            match check {
                (Ok(()),) => {
                    let _run = part(&mut live, "run");
                    live.call(call.function, call.args, limits)
                }
                (Err(e),) => Ok(Err(CallFailure::Pack(call_error(e, limits)))),
            }
        });
        done.ran = began.elapsed();
        let left = live.store.get_fuel().ok();
        done.fuel = left.map(|left| limits.event_fuel.saturating_sub(left));
        match out {
            Ok(answer) => {
                self.answered(at);
                if !served.keep.clean {
                    self.give_back(at, live);
                }
                done.answer = answer.map_err(Failed::Ran);
            }
            Err(e) => {
                let failure = call_failure(&e, &live.aftermath(), limits);
                self.failed(at, &failure, had);
                done.answer = Err(Failed::Ran(failure));
            }
        }
        // Held until here: an instance that was given back is there for the
        // call whose turn this makes it.
        drop(turn);
        // And now it is counted once.
        self.make_room();
        if served.keep.least > 0 && done.answer.is_err() {
            self.look();
        }
        done
    }

    /// The package, when this caller may call it and it has the function.
    fn find(&self, call: &Call) -> Result<usize, Failed> {
        let shown = cut(&call.package, 128);
        let at = self.by_id.get(&call.package).copied();
        let Some(at) = at else {
            return Err(Failed::Unknown(format!("there is no package {shown:?}")));
        };
        self.allowed(&call.caller, at)?;
        let mut functions = self.packages[at].offered.functions.iter();
        if !functions.any(|f| f.name == call.function) {
            return Err(Failed::Unknown(format!(
                "{shown:?} has no function {:?}",
                cut(&call.function, 128)
            )));
        }
        Ok(at)
    }

    /// Whether the policy lets `caller` call package `at`.
    fn allowed(&self, caller: &str, at: usize) -> Result<(), Failed> {
        let package = &self.packages[at].package;
        let from = Package {
            id: caller.into(),
            digest: String::new(),
        };
        if self.gate.allows_pack(&from, package) {
            return Ok(());
        }
        Err(Failed::Refused(format!(
            "{:?} is not allowed to call the package {:?}",
            cut(caller, 128),
            cut(&package.id, 128)
        )))
    }

    /// Waits until a call of package `at` may run.
    fn turn(&self, at: usize, due: Instant, within: &Context) -> Result<Turn<'_>, Failed> {
        let (number, turn) = {
            let mut pools = self.lock();
            let now = Instant::now();
            if let Some(until) = pools.of[at].paused {
                if now < until {
                    return Err(Failed::Paused(until - now));
                }
                pools.of[at].paused = None;
            }
            // Those that wait go first.
            if pools.of[at].waiting == 0 && self.has_room(&pools, at) {
                pools.running += 1;
                pools.of[at].busy += 1;
                return Ok(Turn { inner: self, at });
            }
            let waiting = pools.of[at].waiting;
            if waiting >= self.node.waiting {
                return Err(Failed::Busy(format!(
                    "{} calls wait for this package already",
                    waiting
                )));
            }
            let (go, turn) = mpsc::channel();
            let number = pools.next;
            pools.next += 1;
            pools.of[at].waiting += 1;
            pools.queue.push_back(Waiter { number, at, go });
            (number, turn)
        };
        let _waits = self.telemetry.part(within, "wait", Vec::new);
        let left = due.saturating_duration_since(Instant::now());
        match turn.recv_timeout(left) {
            Ok(Ok(())) => return Ok(Turn { inner: self, at }),
            Ok(Err(pause)) => return Err(Failed::Paused(pause)),
            Err(RecvTimeoutError::Timeout | RecvTimeoutError::Disconnected) => {}
        }
        let mut pools = self.lock();
        let before = pools.queue.len();
        pools.queue.retain(|w| w.number != number);
        if pools.queue.len() < before {
            pools.of[at].waiting -= 1;
        } else if let Ok(Ok(())) = turn.try_recv() {
            // Its turn came at the same moment: pass it on.
            drop(pools);
            drop(Turn { inner: self, at });
        }
        Err(Failed::Waited)
    }

    fn has_room(&self, pools: &Pools, at: usize) -> bool {
        pools.running < self.node.running && pools.of[at].busy < self.packages[at].keep.most
    }

    /// Gives the calls that wait their turn, the first one first, for as long
    /// as there is room.
    fn pass_on(&self, pools: &mut Pools) {
        let mut i = 0;
        while i < pools.queue.len() && pools.running < self.node.running {
            let at = pools.queue[i].at;
            if !self.has_room(pools, at) {
                i += 1;
                continue;
            }
            let waiter = pools.queue.remove(i).expect("it is in the queue");
            pools.of[at].waiting -= 1;
            pools.running += 1;
            pools.of[at].busy += 1;
            if waiter.go.send(Ok(())).is_err() {
                pools.running -= 1;
                pools.of[at].busy -= 1;
            }
        }
    }

    /// An instance that no call has used yet.
    fn start(&self, served: &Served, due: Instant) -> Result<Live, CallFailure> {
        self.make_room();
        let mut state = PackState::new(&self.limits, served.asker.clone(), Some(due));
        state.limiter.node = self.memory.clone();
        let time = ticks(due.saturating_duration_since(Instant::now()));
        Live::start(&served.pre, &served.exports, state, &self.limits, time)
            .map_err(|(e, after)| call_failure(&e, &after, &self.limits))
    }

    fn give_back(&self, at: usize, mut live: Live) {
        live.store.data_mut().leave_trace();
        let since = Instant::now();
        self.lock().of[at].idle.push(Idle { live, since });
    }

    /// Ends the instances idle longest while the node is past its memory.
    fn make_room(&self) {
        while self.memory.load(Relaxed) > self.node.memory_bytes {
            let mut pools = self.lock();
            let oldest = (pools.of.iter().zip(&self.packages).enumerate())
                .filter(|(_, (pool, served))| {
                    !pool.idle.is_empty() && pool.kept(&served.keep) > served.keep.least
                })
                .min_by_key(|(_, (pool, _))| pool.idle[0].since)
                .map(|(at, _)| at);
            let Some(at) = oldest else { return };
            let ended = pools.of[at].idle.remove(0);
            // Its memory goes back outside the lock.
            drop(pools);
            drop(ended);
        }
    }

    fn answered(&self, at: usize) {
        let pool = &mut self.lock().of[at];
        (pool.failures, pool.pauses, pool.paused) = (0, 0, None);
    }

    /// Counts `failure`, of a call that had this much time for its instance,
    /// and pauses the package when it is one too many.
    fn failed(&self, at: usize, failure: &CallFailure, had: Duration) {
        let counts = match failure {
            CallFailure::Trapped(_) | CallFailure::OutOfFuel | CallFailure::OutOfMemory => true,
            CallFailure::TimedOut => had >= self.node.patience,
            _ => false,
        };
        if !counts {
            return;
        }
        let mut pools = self.lock();
        let now = Instant::now();
        let pool = &mut pools.of[at];
        pool.failures += 1;
        // Calls that ran side by side fail side by side: one pause for all.
        if pool.failures < self.node.failures || pool.paused.is_some_and(|until| now < until) {
            return;
        }
        let times = 1u32.checked_shl(pool.pauses).unwrap_or(u32::MAX);
        let pause = (self.node.pause.saturating_mul(times)).min(self.node.longest_pause);
        pool.pauses += 1;
        pool.paused = Some(now + pause);
        pool.waiting = 0;
        pools.queue.retain(|w| {
            if w.at == at {
                let _ = w.go.send(Err(pause));
            }
            w.at != at
        });
    }

    /// Has the sweeper look now, or again when it is at it.
    fn look(&self) {
        self.lock().short = true;
        self.sweep.notify_all();
    }

    /// Starts what [`Keep::least`] asks for and is not there. One that does
    /// not start is tried again at the next look.
    fn fill(&self) {
        for (at, served) in self.packages.iter().enumerate() {
            loop {
                {
                    let pools = self.lock();
                    let pool = &pools.of[at];
                    let paused = pool.paused.is_some_and(|until| Instant::now() < until);
                    if pools.closed || paused || pool.kept(&served.keep) >= served.keep.least {
                        break;
                    }
                }
                let limits = &self.limits;
                let due = Instant::now() + limits.call_deadline;
                let warmed = self.start(served, due).and_then(|mut live| {
                    // Some runtimes do half of their start in the first call.
                    match (live.renew(limits, due, Context::new()))
                        .and_then(|()| live.describe(limits))
                    {
                        Ok(_) => Ok(live),
                        Err(e) => Err(call_failure(&e, &live.aftermath(), limits)),
                    }
                });
                match warmed {
                    Ok(live) => {
                        let since = Instant::now();
                        self.lock().of[at].idle.push(Idle { live, since });
                    }
                    Err(failure) => {
                        // Nobody was in a hurry.
                        self.failed(at, &failure, Duration::MAX);
                        break;
                    }
                }
            }
        }
    }

    /// Ends what has been idle too long, until the node is dropped.
    fn keep_sweeping(&self) {
        let look = (self.node.idle / 4).clamp(Duration::from_millis(10), Duration::from_secs(5));
        loop {
            {
                let pools = self.lock();
                if pools.closed {
                    return;
                }
                let (mut pools, _) = self
                    .sweep
                    .wait_timeout_while(pools, look, |p| !p.short && !p.closed)
                    .unwrap_or_else(|poisoned| poisoned.into_inner());
                if pools.closed {
                    return;
                }
                pools.short = false;
            }
            drop(self.old());
            self.fill();
        }
    }

    /// Takes out the instances that have been idle too long.
    fn old(&self) -> Vec<Idle> {
        let mut pools = self.lock();
        let mut ended = Vec::new();
        for (pool, served) in pools.of.iter_mut().zip(&self.packages) {
            let spare = (pool.kept(&served.keep)).saturating_sub(served.keep.least);
            let old = (pool.idle.iter())
                .take_while(|idle| idle.since.elapsed() >= self.node.idle)
                .count();
            ended.extend(pool.idle.drain(..old.min(spare)));
        }
        ended
    }
}

/// An argument as the check of a page's call sees it: what a page can write
/// between backticks is that text, and anything else a value without one.
fn shape((i, value): (usize, &Value)) -> ArgShape {
    match value {
        Value::Text(s) => ArgShape::Literal(s.clone()),
        Value::Int(n) => ArgShape::Literal(n.to_string()),
        Value::Boolean(b) => ArgShape::Literal(b.to_string()),
        _ => ArgShape::Bound(format!("argument{}", i + 1)),
    }
}
