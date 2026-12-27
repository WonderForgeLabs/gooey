//! `gooey:host/packs` (`hosts/wit/packs.wit`): the WASM packages a document
//! declares in `<Gooey.Packages>`. The host reads, checks, limits and runs
//! each pack in a store of its own; the player only names them
//! (`docs/specs/2026-12-21-gooey-packs-wasm.md` §7).
//!
//! A pack links only [`RUNTIME_IMPORTS`], over a context that grants
//! nothing, the capabilities its package was granted ([`crate::grants`]),
//! and the packages it may call (`calls`), and runs under fuel, an epoch
//! deadline and a store limiter. The hostcall fuel bounds what is copied out
//! of its memory.

mod absent;
mod calls;
pub mod node;

use std::collections::{HashMap, HashSet};
use std::io::Read;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicUsize, Ordering::Relaxed};
use std::sync::mpsc::{self, RecvTimeoutError};
use std::sync::{Arc, Mutex, MutexGuard};
use std::thread::JoinHandle;
use std::time::{Duration, Instant};

use opentelemetry::Context;
use sha2::{Digest, Sha256};
use wasmtime::component::{
    Component, ComponentExportIndex, HasData, HasSelf, Instance, InstancePre, Linker, Resource,
    ResourceTable, TypedFunc,
};
use wasmtime::{Config, Engine, ResourceLimiter, Store, Trap};
use wasmtime_wasi::cli::{WasiCli, WasiCliView as _};
use wasmtime_wasi::clocks::{WasiClocks, WasiClocksCtxView, WasiClocksView as _};
use wasmtime_wasi::filesystem::{WasiFilesystem, WasiFilesystemView as _};
use wasmtime_wasi::p2::bindings::{cli, clocks, filesystem, random, sync};
use wasmtime_wasi::p2::{DynOutputStream, DynPollable, OutputStream, Pollable, StreamResult};
use wasmtime_wasi::random::WasiRandom;
use wasmtime_wasi::{I32Exit, WasiCtx, WasiCtxBuilder, WasiCtxView, WasiView};
use wasmtime_wasi_http::{WasiHttpCtx, WasiHttpCtxView, WasiHttpView};
use wasmtime_wasi_io::bytes::Bytes;

use crate::commands::{Children, Command};
use crate::compiled::CompiledPacks;
use crate::events::Events;
use crate::grants::{ARGUMENT_BYTES, Capability, DEFAULT_POLICY, Gate, Grant, Package};
use crate::outbound::Outbound;
use crate::player::gooey::host::packs::{
    ArgShape, CallError, CallFailure, DigestMismatch, FinishedCall, FunctionInfo, Host, LoadError,
    Value,
};
use crate::player::gooey::pack::types::{Positions, Signature};
use crate::process::host_dir;
use crate::remote::{
    PublicRegistry, Remote, SourceUrl, cache_entry, cache_entry_name, cache_escape, cache_root,
    remove_entry, rewrite_error,
};
use crate::telemetry::Telemetry;
use oci_client::Reference;

/// The pack world's bindings. `with` maps `gooey:pack/types` to the
/// player's copy, so one `Value` type serves both sides: the player's
/// arguments reach the pack's export with no conversion.
mod pack {
    wasmtime::component::bindgen!({
        path: "../../wit",
        world: "gooey:pack/pack@0.1.0",
        with: { "gooey:pack/types": crate::player::gooey::pack::types },
    });
}

/// The bindings of the capabilities a pack may import
/// (`hosts/wit/capabilities.wit`).
mod capable {
    wasmtime::component::bindgen!({
        path: "../../wit",
        world: "gooey:host/capable-pack@0.1.0",
        with: { "gooey:pack/types": crate::player::gooey::pack::types },
    });
}
use capable::gooey::host::{commands, environment, files};

/// What one pack may use. Each limit is per pack and per run unless it
/// says otherwise.
#[derive(Clone, Debug)]
pub struct PackLimits {
    /// Fuel for each describe, check or call (Ruling 3).
    pub call_fuel: u64,
    /// Fuel for starting an instance.
    pub start_fuel: u64,
    /// Wall-clock backstop for a start, describe, check or call.
    pub call_deadline: Duration,
    /// Fuel for one event call. It holds up no page, so it gets more.
    pub event_fuel: u64,
    /// The time one event call may take, waiting included.
    pub event_time: Duration,
    /// How many event calls of one pack may run at once.
    pub events: usize,
    /// Total wall time one pack may spend in starts, describes, checks
    /// and calls in a run, event calls aside (Ruling 6).
    pub call_time: Duration,
    /// The total of all linear memories in one instance's store.
    pub memory_bytes: usize,
    /// Per store: core instances, memories, tables, and elements per table.
    pub instances: usize,
    pub memories: usize,
    pub tables: usize,
    pub table_elements: usize,
    /// The largest pack file the host reads.
    pub component_bytes: u64,
    /// WASM packages one run may load.
    pub packages: usize,
    /// How many packages deep a call may go, the first one included, when
    /// packages call each other. Each one is on the thread's stack.
    pub chain: usize,
    /// Functions one describe may list, and the longest name.
    pub functions: usize,
    pub name_bytes: usize,
    /// The largest text, json or image result.
    pub result_bytes: usize,
    /// The longest message passed on (cut, not refused).
    pub message_bytes: usize,
    /// The most bytes one get-random-bytes call returns.
    pub random_bytes: u64,
    /// The stderr kept per call, for trap messages.
    pub stderr_bytes: usize,
    /// Failing calls (trapped, out of fuel, out of memory, timed out)
    /// after which the host disables a pack for the run.
    pub failures: u32,
    /// The time to connect to a pack server
    /// (`docs/specs/2026-12-22-gooey-pack-registry.md`).
    pub fetch_connect: Duration,
    /// The time one whole fetch of a pack may take.
    pub fetch_time: Duration,
}

impl Default for PackLimits {
    fn default() -> Self {
        PackLimits {
            call_fuel: 100_000_000,
            start_fuel: 100_000_000,
            call_deadline: Duration::from_secs(2),
            event_fuel: 2_000_000_000,
            event_time: Duration::from_secs(60),
            events: 8,
            call_time: Duration::from_secs(10),
            memory_bytes: 64 << 20,
            instances: 64,
            memories: 8,
            tables: 16,
            table_elements: 1 << 20,
            component_bytes: 32 << 20,
            packages: 16,
            chain: 8,
            functions: 256,
            name_bytes: 64,
            result_bytes: 1 << 20,
            message_bytes: 1024,
            random_bytes: 4096,
            stderr_bytes: 4096,
            failures: 3,
            fetch_connect: Duration::from_secs(10),
            fetch_time: Duration::from_secs(60),
        }
    }
}

/// What the host lets a document's WASM packs do. By default a pack loads
/// and reaches nothing but its own memory.
#[derive(Clone, Debug)]
pub struct PackPolicy {
    /// `false` refuses every load with `load-error::refused`.
    pub wasm: bool,
    /// Strict mode: a pack calls no other pack, whatever was granted. A page
    /// can turn it on for itself (`strict` in `hosts/wit/packs.wit`), and
    /// nothing in a page turns it off.
    pub strict: bool,
    pub limits: PackLimits,
    /// The capabilities given to packages. Only who starts the host adds
    /// one: nothing in a document does.
    pub grants: Vec<Grant>,
    /// The Open Policy Agent policy that decides from the grants what a
    /// pack may do, compiled to WebAssembly. It is not asked about a
    /// resource longer than 4096 bytes: the host refuses that one itself.
    pub decider: Arc<[u8]>,
    /// `false` refuses every `gooey://` source with `load-error::refused`
    /// (`docs/specs/2026-12-22-gooey-pack-registry.md`).
    pub remote: bool,
    /// Read [`PackPolicy::stores`] and the pack cache only: a miss is
    /// `load-error::not-found`.
    pub offline: bool,
    /// The registries fetched over http: `host` or `host:port`, as
    /// [`crate::remote::SourceUrl::registry`] writes them; one without a
    /// port matches any port.
    pub insecure_registries: Vec<String>,
    /// The registries that give any guest a token and send a pack's bytes
    /// from another host. By default GitHub's; empty for none.
    pub public_registries: Vec<PublicRegistry>,
    /// Directories of packs that came with the machine, each laid out as the
    /// pack cache is (`sha256/<hex>`). A `gooey://` source is looked for in
    /// each, in order, before the cache and before any request. They are
    /// only read: an entry with other bytes than its digest is passed over
    /// and stays where it is.
    pub stores: Vec<PathBuf>,
    /// The pack cache's root; `None` asks
    /// [`crate::remote::default_cache_dir`].
    pub cache_dir: Option<PathBuf>,
    /// The packs' compiled code, kept between runs; `None` compiles them in
    /// each run.
    pub compiled: Option<CompiledPacks>,
    /// Told of every crossing into a pack; `None` tells no one.
    pub trace: Option<PackTrace>,
    /// Where a node ([`node::Node`]) sends its traces and metrics. A page has
    /// none. Whoever sets it keeps a clone for as long as the node is there,
    /// and calls [`Telemetry::stop`] after it.
    pub telemetry: Telemetry,
}

/// Where [`PackEvent`]s go. It runs inside the host call, most often on
/// the player's thread, so a slow one slows the page; a `grant` decided
/// during an event call comes on that call's thread.
#[derive(Clone)]
pub struct PackTrace(Arc<dyn Fn(&PackEvent) + Send + Sync>);

impl PackTrace {
    pub(crate) fn tell(&self, event: &PackEvent) {
        (self.0)(event);
    }

    pub fn new(f: impl Fn(&PackEvent) + Send + Sync + 'static) -> PackTrace {
        PackTrace(Arc::new(f))
    }
}

impl std::fmt::Debug for PackTrace {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("PackTrace")
    }
}

/// One `gooey:host/packs` call the player made, after it was answered, or
/// one decision on what a pack may do.
/// Its `Display` is one line: every text in it is quoted with its
/// controls escaped, so a pack cannot forge a line.
#[derive(Clone, Debug)]
pub struct PackEvent {
    /// `load`, `check`, `call`, `event` (a call for an event, told when
    /// it ends), `pack` (a call from another pack), `function` (a call of a
    /// [`node::Node`]) or `grant`.
    pub op: &'static str,
    /// The package's document `Id`.
    pub id: String,
    /// `load`: the source and digest. `check`, `call` and `event`: the
    /// function and its arguments. `pack`: those, and the package that
    /// calls. `function`: those, and who calls. `grant`: the capability and
    /// the resource.
    pub request: String,
    /// The answer, as `Debug` prints it; for `grant`, `allowed` or
    /// `refused`.
    pub answer: String,
    /// The fuel wasmtime counted for the pack's own code in this check,
    /// call or event. `None` when no pack code ran, or it was given up on.
    pub fuel: Option<u64>,
}

impl std::fmt::Display for PackEvent {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(
            f,
            "{} {:?} {} -> {}",
            self.op, self.id, self.request, self.answer
        )?;
        match self.fuel {
            Some(n) => write!(f, " fuel={n}"),
            None => Ok(()),
        }
    }
}

impl Default for PackPolicy {
    fn default() -> Self {
        PackPolicy {
            wasm: true,
            strict: false,
            limits: PackLimits::default(),
            grants: Vec::new(),
            decider: DEFAULT_POLICY.into(),
            remote: false,
            offline: false,
            insecure_registries: Vec::new(),
            public_registries: vec![PublicRegistry::github()],
            stores: Vec::new(),
            cache_dir: None,
            compiled: None,
            trace: None,
            telemetry: Telemetry::default(),
        }
    }
}

/// The WASI interfaces a pack may import, without their versions: the
/// set a Go pack's runtime imports (spec §2).
pub const RUNTIME_IMPORTS: &[&str] = &[
    "wasi:cli/environment",
    "wasi:cli/exit",
    "wasi:cli/stdin",
    "wasi:cli/stdout",
    "wasi:cli/stderr",
    "wasi:cli/terminal-input",
    "wasi:cli/terminal-output",
    "wasi:cli/terminal-stdin",
    "wasi:cli/terminal-stdout",
    "wasi:cli/terminal-stderr",
    "wasi:io/error",
    "wasi:io/poll",
    "wasi:io/streams",
    "wasi:clocks/monotonic-clock",
    "wasi:clocks/wall-clock",
    "wasi:filesystem/types",
    "wasi:filesystem/preopens",
    "wasi:random/random",
];

/// What strict mode refuses beside those, and a pack may import otherwise:
/// they reach nothing. Rust's `HashMap` and Python seed their hashes with it.
pub const HARMLESS_IMPORTS: &[&str] = &["wasi:random/insecure", "wasi:random/insecure-seed"];

/// The type-only interface every pack imports.
pub const TYPES_IMPORT: &str = "gooey:pack/types@0.1.0";

/// Why an import list fails [`check_imports`].
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum ImportProblem<'a> {
    /// A `gooey:pack/…` import at a version other than 0.1.0: the version.
    OtherContract(&'a str),
    /// An import the host does not grant a pack: its name, with its
    /// version.
    Forbidden(&'a str),
}

/// What a component's imports need of the host.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Needs<'a> {
    /// Each capability once, in import order.
    pub capabilities: Vec<Capability>,
    /// The interfaces another package has to offer.
    pub packs: Vec<&'a str>,
    /// The `wasi` interfaces this host does not give a pack. A call into one
    /// ends the pack's call.
    pub absent: Vec<&'a str>,
}

/// Reads a component's imports, in import order, against what a pack may
/// import (spec §7.2 step 9), and returns what they need. A name passes when
/// it is [`TYPES_IMPORT`] exactly, a [`RUNTIME_IMPORTS`] entry followed by
/// `@0.2.` and digits, a capability's interface ([`Capability::of_import`]),
/// or, when not `strict`, one of [`HARMLESS_IMPORTS`], another `wasi`
/// interface, which has nothing behind it, or an interface of neither
/// `gooey` nor `wasi`, which is for another package to offer. The first that
/// does not is the error: a `gooey:pack/…` import at another version is
/// [`ImportProblem::OtherContract`], anything else
/// [`ImportProblem::Forbidden`].
pub fn check_imports<'a>(
    imports: impl IntoIterator<Item = &'a str>,
    strict: bool,
) -> Result<Needs<'a>, ImportProblem<'a>> {
    let mut needs = Needs::default();
    for name in imports {
        if name == TYPES_IMPORT || is_runtime_import(name) {
            continue;
        }
        if let Some(capability) = Capability::of_import(name) {
            if !needs.capabilities.contains(&capability) {
                needs.capabilities.push(capability);
            }
            continue;
        }
        if !strict && matches_import(HARMLESS_IMPORTS, name) {
            continue;
        }
        if !strict && name.starts_with("wasi:") {
            needs.absent.push(name);
            continue;
        }
        if !strict && is_another_packs(name) {
            needs.packs.push(name);
            continue;
        }
        if let Some((_, version)) = name
            .strip_prefix("gooey:pack/")
            .and_then(|rest| rest.split_once('@'))
            && version != "0.1.0"
        {
            return Err(ImportProblem::OtherContract(version));
        }
        return Err(ImportProblem::Forbidden(name));
    }
    Ok(needs)
}

/// Whether `name` is an interface another package may offer: a namespace, a
/// package and an interface, in a namespace the host does not answer for.
fn is_another_packs(name: &str) -> bool {
    let Some((namespace, rest)) = name.split_once(':') else {
        return false;
    };
    rest.contains('/') && !matches!(namespace, "gooey" | "wasi")
}

fn is_runtime_import(name: &str) -> bool {
    matches_import(RUNTIME_IMPORTS, name)
}

/// Whether `name` is one of `list` at a 0.2 version.
fn matches_import(list: &[&str], name: &str) -> bool {
    list.iter().any(|r| {
        name.strip_prefix(r)
            .and_then(|v| v.strip_prefix("@0.2."))
            .is_some_and(|patch| !patch.is_empty() && patch.bytes().all(|b| b.is_ascii_digit()))
    })
}

/// The export every pack has (spec §3).
const FUNCTIONS_EXPORT: &str = "gooey:pack/functions@0.1.0";
/// The interface a pack may export beside it: its functions' types.
const SIGNATURES_EXPORT: &str = "gooey:pack/signatures@0.1.0";
/// Parameters one signature may list.
const PARAMETERS: usize = 32;
/// How often the ticker advances the pack engine's epoch.
const TICK: Duration = Duration::from_millis(10);
/// What the stderr sink tells a pack it may write at once. It accepts any
/// amount; this only sizes the pack's writes.
const STDERR_WRITE: usize = 64 << 10;

/// The host's packs: the state `gooey:host/packs` needs.
pub struct PackHost {
    /// The host directory that is the player's `/`.
    root: PathBuf,
    policy: PackPolicy,
    /// Decides what each pack may do.
    gate: Gate,
    engine: Engine,
    linker: Linker<PackState>,
    /// Started at the first load that starts an instance.
    ticker: Option<Ticker>,
    /// One compile per digest per run (spec §7.2 step 8).
    components: HashMap<String, Component>,
    /// Every digest compiled this run, whether its load succeeded or
    /// not: what `packages` bounds besides the loaded packs (Ruling 17).
    compiled: HashSet<String>,
    /// The loaded packs, by document `Id`: also those of a page that has
    /// changed since.
    packs: HashMap<String, Loaded>,
    /// The `Id`s of the page as it is now, in its order.
    declared: Vec<String>,
    /// The event calls that are running.
    events: Events<Answer>,
    /// The programs they run.
    children: Children,
    /// The fetches of `gooey://` sources, made at the first one.
    remote: Option<Remote>,
}

/// A program a pack runs does not outlive the page.
impl Drop for PackHost {
    fn drop(&mut self) {
        self.children.close();
    }
}

impl PackHost {
    /// `root` is the host directory that is the player's `/`.
    pub fn new(root: PathBuf, policy: PackPolicy) -> wasmtime::Result<PackHost> {
        let engine = pack_engine()?;
        let linker = pack_linker(&engine)?;
        let gate = Gate::new(
            policy.grants.clone(),
            policy.decider.clone(),
            policy.trace.clone(),
        );
        Ok(PackHost {
            root,
            policy,
            gate,
            engine,
            linker,
            ticker: None,
            components: HashMap::new(),
            compiled: HashSet::new(),
            packs: HashMap::new(),
            declared: Vec::new(),
            events: Events::new(),
            children: Children::new(),
            remote: None,
        })
    }

    /// Spec §7.2 step 4's remote branch, (a) to (g): the bytes of a
    /// `gooey://` source, from a store, or from the cache or fetched into
    /// it, checked against `digest`.
    fn remote_pack(&mut self, source: &str, digest: &str) -> Result<Vec<u8>, LoadError> {
        self.remote_pack_in(cache_root(&self.policy), source, digest)
    }

    /// [`remote_pack`](Self::remote_pack) with the cache at `root`, or none.
    fn remote_pack_in(
        &mut self,
        root: Option<PathBuf>,
        source: &str,
        digest: &str,
    ) -> Result<Vec<u8>, LoadError> {
        let policy = &self.policy;
        let limit = policy.limits.component_bytes;
        if !policy.remote {
            return Err(LoadError::Refused(format!(
                "{source}: this host does not fetch packs from a server"
            )));
        }
        let url = SourceUrl::parse(source).ok_or_else(|| {
            LoadError::Refused(format!(
                "{source}: a pack's gooey:// Source must be gooey://<host>[:<port>]/<name>"
            ))
        })?;
        let reference = Reference::with_digest(url.registry(), url.name.clone(), digest.into());
        if let Some(m) = rewrite_error(source, &url, &reference) {
            return Err(LoadError::Invalid(m));
        }
        let entry_name = cache_entry_name(digest);
        let mut passed_over = Vec::new();
        for store in &policy.stores {
            let entry = cache_entry(store, digest);
            match read_pack(store, &entry, Place::Store(&entry_name), limit) {
                Ok(bytes) => {
                    let actual = sha256(&bytes);
                    if actual == digest {
                        return Ok(bytes);
                    }
                    // Not run, and not removed: a store is somebody else's.
                    passed_over.push((store, format!("{entry_name} has digest {actual}")));
                }
                Err(LoadError::NotFound(_)) => {}
                Err(e) => passed_over.push((store, load_text(e))),
            }
        }
        let miss = |cache| {
            LoadError::NotFound(offline_miss(
                source,
                digest,
                !policy.stores.is_empty(),
                cache,
                &passed_over,
            ))
        };
        let Some(root) = root else {
            // Offline nothing would be kept, so the lack of a place to keep
            // it is not what is wrong.
            return Err(if policy.offline && !policy.stores.is_empty() {
                miss(false)
            } else {
                LoadError::Invalid(format!(
                    "{source}: there is no user cache directory to keep packs in"
                ))
            });
        };
        if let Some(m) = cache_escape(&root, source) {
            return Err(LoadError::Invalid(m));
        }
        let entry = cache_entry(&root, digest);
        let place = Place::Cache(&entry_name);
        match read_pack(&root, &entry, place, limit) {
            Ok(bytes) if sha256(&bytes) == digest => return Ok(bytes),
            // Nothing to remove; a concurrent fetch may have just put a
            // good entry there.
            Err(LoadError::NotFound(_)) => {}
            // A corrupted or refused entry is fetched again.
            _ => remove_entry(&root, digest),
        }
        if policy.offline {
            return Err(miss(true));
        }
        let remote =
            match &mut self.remote {
                Some(remote) => remote,
                empty => empty.insert(Remote::new().map_err(|e| {
                    LoadError::Invalid(format!("{source}: cannot start a fetch: {e}"))
                })?),
            };
        let entry = remote.fetch(policy, &url, source, digest, &root)?;
        let bytes = read_pack(&root, &entry, place, limit).map_err(|e| {
            LoadError::Invalid(format!(
                "{source}: cannot read the pack cache: {}",
                load_text(e)
            ))
        })?;
        let actual = sha256(&bytes);
        if actual != digest {
            return Err(LoadError::DigestMismatch(DigestMismatch {
                declared: digest.to_string(),
                actual,
            }));
        }
        Ok(bytes)
    }

    /// Tells the policy's trace, if it has one, of one answered call.
    /// `request` is not run without one.
    fn tell<T: std::fmt::Debug, E: std::fmt::Debug>(
        &self,
        op: &'static str,
        id: &str,
        request: Option<String>,
        answer: &Result<T, E>,
    ) {
        let (Some(trace), Some(request)) = (&self.policy.trace, request) else {
            return;
        };
        let fuel = match op {
            "check" | "call" => self.packs.get(id).and_then(|p| p.fuel),
            _ => None,
        };
        trace.tell(&PackEvent {
            op,
            id: id.into(),
            request,
            answer: format!("{answer:?}"),
            fuel,
        });
    }

    /// The epoch ticks in `call_deadline`.
    fn deadline_ticks(&self) -> u64 {
        ticks(self.policy.limits.call_deadline)
    }
}

/// The offline row. It names the places that were looked in, and with them
/// each store whose entry was passed over and why: with no request to make,
/// that entry is why the page does not load.
fn offline_miss(
    source: &str,
    digest: &str,
    stores: bool,
    cache: bool,
    passed_over: &[(&PathBuf, String)],
) -> String {
    let places = match (stores, cache) {
        (true, true) => "a pack store or the pack cache",
        (true, false) => "a pack store",
        (false, _) => "the pack cache",
    };
    let mut m = format!("{source}: {digest} is not in {places}, and gooey is offline");
    for (store, why) in passed_over {
        m.push_str(&format!("; in {}, {why}", store.display()));
    }
    m
}

/// The epoch ticks in `time`, at least one.
fn ticks(time: Duration) -> u64 {
    let ticks = time.as_nanos().div_ceil(TICK.as_nanos());
    u64::try_from(ticks).unwrap_or(u64::MAX).max(1)
}

/// Gives `store` `ticks` from now.
fn set_time(store: &mut Store<PackState>, ticks: u64) {
    const YEAR: Duration = Duration::from_secs(365 * 24 * 60 * 60);
    store.set_epoch_deadline(ticks);
    let time = TICK.saturating_mul(u32::try_from(ticks).unwrap_or(u32::MAX));
    store.data_mut().until = Instant::now() + time.min(YEAR);
}

impl Host for PackHost {
    fn strict(&mut self) -> Result<(), String> {
        if let Some(id) = (self.packs.iter())
            .filter_map(|(id, pack)| pack.loose.then_some(id))
            .min()
        {
            return Err(format!(
                "package \"{id}\" is loaded, and strict mode refuses it; restart gooey to load \
                 the page in strict mode"
            ));
        }
        self.policy.strict = true;
        Ok(())
    }

    fn declare(&mut self, ids: Vec<String>) -> Result<(), String> {
        self.declare_packs(ids)
    }

    fn load(
        &mut self,
        id: String,
        source: String,
        digest: String,
    ) -> Result<Vec<FunctionInfo>, LoadError> {
        let request = self
            .policy
            .trace
            .is_some()
            .then(|| format!("{source:?} {digest:?}"));
        let answer = self.load_pack(id.clone(), source, digest);
        self.tell("load", &id, request, &answer);
        answer
    }

    fn signatures(&mut self, id: String) -> Vec<Signature> {
        let pack = self.packs.get(&id);
        pack.map(|p| p.signatures.clone()).unwrap_or_default()
    }

    fn check(&mut self, id: String, name: String, args: Vec<ArgShape>) -> Result<(), CallFailure> {
        let request = self
            .policy
            .trace
            .is_some()
            .then(|| format!("{name:?} {args:?}"));
        let answer = self.check_pack(&id, name, args);
        self.tell("check", &id, request, &answer);
        answer
    }

    fn call(&mut self, id: String, name: String, args: Vec<Value>) -> Result<Value, CallFailure> {
        let request = self
            .policy
            .trace
            .is_some()
            .then(|| format!("{name:?} {args:?}"));
        let answer = self.call_pack(&id, name, args);
        self.tell("call", &id, request, &answer);
        answer
    }

    fn start(&mut self, id: String, name: String, args: Vec<Value>) -> Result<u64, CallFailure> {
        let request = match self.policy.trace {
            Some(_) => format!("{name:?} {args:?}"),
            None => String::new(),
        };
        let started = self.start_event(&id, name, args, request.clone());
        if started.is_err() {
            self.tell("event", &id, Some(request), &started);
        }
        started
    }

    fn finished(&mut self) -> Vec<FinishedCall> {
        let done = self.events.finished();
        done.into_iter()
            .map(|done| {
                let (answer, fuel) = done.answer.unwrap_or((Err(CallFailure::TimedOut), None));
                if let (Err(e), Some(pack)) = (&answer, self.packs.get_mut(&done.id)) {
                    pack.count(e);
                }
                if let Some(trace) = &self.policy.trace {
                    trace.tell(&PackEvent {
                        op: "event",
                        id: done.id,
                        request: done.request,
                        answer: format!("{answer:?}"),
                        fuel,
                    });
                }
                FinishedCall {
                    call: done.call,
                    answer,
                }
            })
            .collect()
    }
}

impl PackHost {
    /// Spec §7.2's steps, in order; each failure is spec §6.2's host row.
    fn load_pack(
        &mut self,
        id: String,
        source: String,
        digest: String,
    ) -> Result<Vec<FunctionInfo>, LoadError> {
        let limits = &self.policy.limits;
        if !self.policy.wasm {
            return Err(LoadError::Refused(
                "this host does not grant WASM packages".into(),
            ));
        }
        let new_component = !self.compiled.contains(&digest);
        if self.packs.len() >= limits.packages
            || (new_component && self.compiled.len() >= limits.packages)
        {
            return Err(LoadError::Invalid(format!(
                "a document may load at most {} WASM packages",
                limits.packages
            )));
        }
        if !is_digest(&digest) {
            return Err(LoadError::Invalid(format!(
                "digest {digest} must be sha256: and 64 lowercase hex digits"
            )));
        }
        let bytes = if source.starts_with("gooey://") {
            self.remote_pack(&source, &digest)?
        } else {
            let path = is_relative_source(&source)
                .then(|| host_dir(&self.root, &format!("/{source}")))
                .flatten()
                .ok_or_else(|| {
                    LoadError::Refused(format!(
                        "{source}: a pack's Source must be a path relative to the document's root"
                    ))
                })?;
            let bytes = read_pack(
                &self.root,
                &path,
                Place::Document(&source),
                limits.component_bytes,
            )?;
            let actual = sha256(&bytes);
            if actual != digest {
                return Err(LoadError::DigestMismatch(DigestMismatch {
                    declared: digest,
                    actual,
                }));
            }
            bytes
        };
        let limits = &self.policy.limits;

        let component = match self.components.get(&digest) {
            Some(c) => c.clone(),
            None => {
                self.compiled.insert(digest.clone());
                let c = match &self.policy.compiled {
                    Some(kept) => kept.component(&self.engine, &digest, &bytes),
                    None => Component::from_binary(&self.engine, &bytes),
                };
                let c = c.map_err(|e| {
                    LoadError::Invalid(format!("{source} is not a WebAssembly component: {e:#}"))
                })?;
                self.components.insert(digest.clone(), c.clone());
                c
            }
        };
        let encoding = other_string_encoding(&bytes).map_err(|e| {
            LoadError::Invalid(format!("{source} is not a WebAssembly component: {e}"))
        })?;
        if let Some(encoding) = encoding {
            return Err(LoadError::Invalid(format!(
                "{source} uses {encoding} strings; a pack must use utf8"
            )));
        }
        drop(bytes);
        let ty = component.component_type();
        let imports = || ty.imports(&self.engine).map(|(name, _)| name);
        let loose = check_imports(imports(), true).is_err();
        let Needs {
            capabilities: needs,
            packs: mut uses,
            absent,
        } = match check_imports(imports(), self.policy.strict) {
            Ok(needs) => needs,
            Err(ImportProblem::OtherContract(v)) => {
                return Err(LoadError::Invalid(format!(
                    "{source} is built for gooey:pack@{v}; this host runs gooey:pack@0.1.0"
                )));
            }
            Err(ImportProblem::Forbidden(name)) => {
                return Err(LoadError::ForbiddenImport(name.into()));
            }
        };
        // Before the pack is linked or run: one that was not granted what
        // it imports never starts.
        let mut asker = Asker {
            package: Package {
                id: id.clone(),
                digest: digest.clone(),
            },
            gate: self.gate.clone(),
            files: None,
            commands: Vec::new(),
            children: self.children.clone(),
        };
        for &capability in &needs {
            if !asker.gate.allows(&asker.package, capability, None) {
                return Err(LoadError::Refused(format!(
                    "{source} {}, which this package is not allowed to do; to allow it, start gooey with {}",
                    capability.does(),
                    asker.package.flag(capability.spelled()),
                )));
            }
        }
        if needs.contains(&Capability::Fs) {
            asker.files = Some(asker.directory().map_err(|e| {
                LoadError::Refused(format!("{source} {}: {e}", Capability::Fs.does()))
            })?);
        }
        if needs.contains(&Capability::Exec) {
            asker.commands = asker.gate.commands(&asker.package).map_err(|name| {
                LoadError::Refused(format!(
                    "{source} {}: it is allowed two commands named {name:?}",
                    Capability::Exec.does()
                ))
            })?;
        }
        // An interface of types alone asks for nothing.
        uses.retain(|name| calls::has_functions(&self.engine, &ty, name));
        let linked = match (&uses[..], &absent[..]) {
            ([], []) => None,
            _ => {
                let mut linked = self.link_packs(&source, &asker.package, &component, &uses)?;
                absent::link(&self.engine, &ty, &absent, &mut linked.linker)
                    .map_err(|e| LoadError::Invalid(format!("{source} cannot be linked: {e:#}")))?;
                Some(linked)
            }
        };
        let (linker, depth, calls) = match &linked {
            Some(linked) => (&linked.linker, linked.depth, linked.calls.clone()),
            None => (&self.linker, 1, Vec::new()),
        };
        let pre = linker
            .instantiate_pre(&component)
            .map_err(|e| LoadError::Invalid(format!("{source} cannot be linked: {e:#}")))?;
        let no_export = |e: String| {
            LoadError::Invalid(format!("{source} does not export {FUNCTIONS_EXPORT}: {e}"))
        };
        let pre = pack::PackPre::new(pre)
            .map_err(|e| no_export(format!("{e:#}")))?
            .instance_pre()
            .clone();
        let exports = Exports::of(&component).ok_or_else(|| no_export("no such export".into()))?;

        let ticks = self.deadline_ticks();
        let engine = &self.engine;
        self.ticker.get_or_insert_with(|| Ticker::start(engine));
        let began = Instant::now();
        let state = PackState::new(limits, asker.clone(), None);
        let mut live = Live::start(&pre, &exports, state, limits, ticks)
            .map_err(|(e, after)| load_failure(&source, &e, &after, limits))?;
        live.prepare(limits, ticks)
            .map_err(|e| load_failure(&source, &e, &live.aftermath(), limits))?;
        let functions = live
            .describe(limits)
            .map_err(|e| load_failure(&source, &e, &live.aftermath(), limits))?
            .map_err(|rule| LoadError::Invalid(format!("{source}: describe: {rule}")))?;
        let signatures = match exports.signatures {
            None => Vec::new(),
            Some(export) => {
                let typed = live
                    .instance
                    .get_typed_func(&mut live.store, export)
                    .map_err(|e| {
                        LoadError::Invalid(format!("{source}: {SIGNATURES_EXPORT}: {e:#}"))
                    })?;
                live.prepare(limits, ticks)
                    .and_then(|()| live.signatures(&typed, &functions, limits))
                    .map_err(|e| load_failure(&source, &e, &live.aftermath(), limits))?
                    .map_err(|rule| LoadError::Invalid(format!("{source}: signatures: {rule}")))?
            }
        };
        let time = began.elapsed();

        // Last, as spec §7.2 step 12 orders it, so a bad file is reported
        // before a repeated Id. The work above is bounded: the markup
        // refuses a repeated Id first, and `packages` caps new compiles.
        if self.packs.contains_key(&id) {
            return Err(LoadError::Invalid(format!(
                "package \"{id}\" is already loaded"
            )));
        }
        let mut loaded = Loaded {
            pre,
            exports,
            signatures,
            asker,
            needs,
            depth,
            loose,
            calls,
            live: None,
            failures: 0,
            time,
            fuel: None,
        };
        loaded.keep(live, limits);
        self.packs.insert(id, loaded);
        Ok(functions)
    }

    fn check_pack(
        &mut self,
        id: &str,
        name: String,
        args: Vec<ArgShape>,
    ) -> Result<(), CallFailure> {
        let ticks = self.deadline_ticks();
        let limits = &self.policy.limits;
        let Some(pack) = self.packs.get_mut(id) else {
            return Err(CallFailure::NotLoaded(id.into()));
        };
        pack.run(id, limits, ticks, |live| {
            let (result,) = live.check.call(&mut live.store, (name, args))?;
            Ok(match result {
                Ok(()) => Ok(()),
                Err(e) => Err(CallFailure::Pack(call_error(e, limits))),
            })
        })
    }

    fn call_pack(
        &mut self,
        id: &str,
        name: String,
        args: Vec<Value>,
    ) -> Result<Value, CallFailure> {
        let ticks = self.deadline_ticks();
        let limits = &self.policy.limits;
        let Some(pack) = self.packs.get_mut(id) else {
            return Err(CallFailure::NotLoaded(id.into()));
        };
        pack.run(id, limits, ticks, |live| live.call(name, args, limits))
    }

    /// Runs a function on an instance and a thread of its own, so it may
    /// wait while the page goes on and other calls run.
    fn start_event(
        &mut self,
        id: &str,
        name: String,
        args: Vec<Value>,
        request: String,
    ) -> Result<u64, CallFailure> {
        let limits = &self.policy.limits;
        let Some(pack) = self.packs.get(id) else {
            return Err(CallFailure::NotLoaded(id.into()));
        };
        pack.enabled(id, limits)?;
        let running = self.events.running(id);
        if running >= limits.events {
            return Err(CallFailure::Busy(format!(
                "package \"{id}\" has {running} calls running, the most it may have at once"
            )));
        }
        let (pre, exports, asker) = (pack.pre.clone(), pack.exports, pack.asker.clone());
        let limits = limits.clone();
        let time = limits.event_time;
        // The call's own deadline comes first; this one is for a thread
        // that is stuck where the deadline cannot reach it.
        self.events
            .start(id.into(), request, time + EVENT_GRACE, move || {
                event_call(&pre, &exports, &asker, &limits, name, args)
            })
            .map_err(|e| CallFailure::Busy(format!("cannot start a thread for the call: {e}")))
    }
}

/// An event call's answer, and the fuel it used.
type Answer = (Result<Value, CallFailure>, Option<u64>);

/// How long one program a pack runs may take: handlers/exec's
/// `DefaultTimeout`, and inside `event_time`, so the pack is there to say so.
const COMMAND_TIME: Duration = Duration::from_secs(30);

/// How long past its time an event call has to end by itself.
const EVENT_GRACE: Duration = Duration::from_secs(2);

/// One event call, start to end, on an instance of its own.
fn event_call(
    pre: &InstancePre<PackState>,
    exports: &Exports,
    asker: &Asker,
    limits: &PackLimits,
    name: String,
    args: Vec<Value>,
) -> Answer {
    let due = Instant::now() + limits.event_time;
    let mut live = match Live::start(
        pre,
        exports,
        PackState::new(limits, asker.clone(), Some(due)),
        limits,
        ticks(limits.event_time),
    ) {
        Ok(live) => live,
        Err((e, after)) => return (Err(call_failure(&e, &after, limits)), None),
    };
    live.store.data().stderr.clear();
    let out = live
        .store
        .set_fuel(limits.event_fuel)
        .and_then(|()| live.call(name, args, limits));
    let left = live.store.get_fuel().ok();
    let fuel = left.map(|left| limits.event_fuel.saturating_sub(left));
    let answer = out.unwrap_or_else(|e| Err(call_failure(&e, &live.aftermath(), limits)));
    (answer, fuel)
}

/// The text of a load error that `read_pack` gives.
fn load_text(e: LoadError) -> String {
    match e {
        LoadError::Refused(m)
        | LoadError::NotFound(m)
        | LoadError::Invalid(m)
        | LoadError::ForbiddenImport(m)
        | LoadError::Trapped(m) => m,
        LoadError::DigestMismatch(d) => format!("has digest {}", d.actual),
    }
}

/// `sha256:` and 64 lowercase hex digits.
fn is_digest(d: &str) -> bool {
    d.strip_prefix("sha256:").is_some_and(|hex| {
        hex.len() == 64 && hex.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
    })
}

pub(crate) fn sha256(bytes: &[u8]) -> String {
    let mut out = String::from("sha256:");
    for b in Sha256::digest(bytes) {
        out.push_str(&format!("{b:02x}"));
    }
    out
}

/// Slash-separated and relative, with no empty, `.` or `..` element: a
/// leading `/` makes an empty first element.
fn is_relative_source(source: &str) -> bool {
    source
        .split('/')
        .all(|part| !matches!(part, "" | "." | ".."))
}

/// What a [`read_pack`] reads, as its messages name it.
#[derive(Clone, Copy)]
pub(crate) enum Place<'a> {
    /// A document's `Source`, under the document's root.
    Document(&'a str),
    /// A cache entry, `sha256/<hex>`, under the cache root.
    Cache(&'a str),
    /// An entry of a store, `sha256/<hex>`, under the store's directory.
    Store(&'a str),
}

impl Place<'_> {
    fn file(&self) -> &str {
        match self {
            Place::Document(name) | Place::Cache(name) | Place::Store(name) => name,
        }
    }

    fn root(&self) -> &'static str {
        match self {
            Place::Document(_) => "the document's root",
            Place::Cache(_) => "the cache root",
            Place::Store(_) => "the pack store",
        }
    }

    fn outside(&self) -> String {
        match self {
            Place::Document(source) => {
                format!("{source}: a pack's Source must name a file inside the document's root")
            }
            Place::Cache(entry) => format!("{entry}: it leads outside the cache root"),
            Place::Store(entry) => format!("{entry}: it leads outside the pack store"),
        }
    }
}

/// How often [`read_pack`] looks at a cache entry that another file
/// replaces while it opens it.
const CACHE_LOOKS: usize = 8;

/// Spec §7.2 steps 5 and 6: `path` resolved under the canonical root, a
/// regular file, read once and no further than `limit` bytes.
pub(crate) fn read_pack(
    root: &Path,
    path: &Path,
    place: Place<'_>,
    limit: u64,
) -> Result<Vec<u8>, LoadError> {
    read_pack_between(root, path, place, limit, || {})
}

/// [`read_pack`], with `between` run after each check and before the open
/// it is for: the tests change the file there.
fn read_pack_between(
    root: &Path,
    path: &Path,
    place: Place<'_>,
    limit: u64,
    mut between: impl FnMut(),
) -> Result<Vec<u8>, LoadError> {
    let name = place.file();
    let io = |e: std::io::Error| match e.kind() {
        std::io::ErrorKind::NotFound => {
            LoadError::NotFound(format!("{name}: no such file in {}", place.root()))
        }
        _ => LoadError::Invalid(format!("{name}: {e}")),
    };
    let not_regular = || LoadError::Invalid(format!("{name} is not a regular file"));
    let too_large = |n: u64| {
        LoadError::Invalid(format!(
            "{name} is {n} bytes; a pack may be at most {limit}"
        ))
    };

    let root = root.canonicalize().map_err(io)?;
    // Two hosts that fetch one digest at once each rename their own copy
    // over the entry, so for a cache entry a replaced file is ordinary and
    // the new one is looked at from the start. In a document's directory
    // it is an error at once.
    let looks = match place {
        Place::Document(_) => 1,
        Place::Cache(_) | Place::Store(_) => CACHE_LOOKS,
    };
    let mut look = 0;
    let (file, meta) = loop {
        let path = path.canonicalize().map_err(io)?;
        if !path.starts_with(&root) {
            return Err(LoadError::Refused(place.outside()));
        }
        let meta = std::fs::metadata(&path).map_err(io)?;
        if !meta.is_file() {
            return Err(not_regular());
        }
        if meta.len() > limit {
            return Err(too_large(meta.len()));
        }
        between();
        let file = open_pack(&root, &path).map_err(io)?;
        // What was opened is what is read: a file swapped in after the
        // check above is checked again here, and must be the file checked,
        // which is inside the root.
        let opened = file.metadata().map_err(io)?;
        if !opened.is_file() {
            return Err(not_regular());
        }
        if same_file(&meta, &opened) {
            break (file, opened);
        }
        look += 1;
        if look == looks {
            return Err(io(std::io::Error::other(
                "the file changed between its check and its open",
            )));
        }
    };
    let mut bytes = Vec::new();
    file.take(limit.saturating_add(1))
        .read_to_end(&mut bytes)
        .map_err(io)?;
    let read = bytes.len() as u64;
    if read > limit {
        return Err(too_large(meta.len().max(read)));
    }
    Ok(bytes)
}

/// Opens `path`, which is under `root` (both canonical), for reading. On
/// unix it walks from `root` one component at a time with `openat` and
/// `O_NOFOLLOW`, so a directory or the file swapped for a symlink after
/// the containment check is refused, not followed, and a FIFO swapped in
/// does not block the open. Elsewhere it opens `path` as it is.
#[cfg(unix)]
fn open_pack(root: &Path, path: &Path) -> std::io::Result<std::fs::File> {
    use std::ffi::CString;
    use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
    use std::os::unix::ffi::OsStrExt;

    let rel = path
        .strip_prefix(root)
        .map_err(|_| std::io::Error::other("the path is not under the root"))?;
    let parts: Vec<_> = rel.components().collect();
    let mut at = std::fs::File::open(root)?;
    for (i, part) in parts.iter().enumerate() {
        let name = CString::new(part.as_os_str().as_bytes())?;
        let last = if i + 1 == parts.len() {
            libc::O_NONBLOCK
        } else {
            libc::O_DIRECTORY
        };
        let flags = libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_CLOEXEC | last;
        // SAFETY: `at` is an open directory and `name` a NUL-terminated
        // string that outlives the call.
        let fd = unsafe { libc::openat(at.as_raw_fd(), name.as_ptr(), flags) };
        if fd < 0 {
            return Err(std::io::Error::last_os_error());
        }
        // SAFETY: `fd` was just opened and nothing else owns it.
        at = std::fs::File::from(unsafe { OwnedFd::from_raw_fd(fd) });
    }
    Ok(at)
}

#[cfg(not(unix))]
fn open_pack(_root: &Path, path: &Path) -> std::io::Result<std::fs::File> {
    std::fs::File::open(path)
}

/// Whether `a` and `b` are one file: on unix the same device and inode.
#[cfg(unix)]
fn same_file(a: &std::fs::Metadata, b: &std::fs::Metadata) -> bool {
    use std::os::unix::fs::MetadataExt;
    a.dev() == b.dev() && a.ino() == b.ino()
}

#[cfg(not(unix))]
fn same_file(_: &std::fs::Metadata, _: &std::fs::Metadata) -> bool {
    true
}

/// The pack engine (spec §7.4). The player's engine is separate.
fn pack_engine() -> wasmtime::Result<Engine> {
    let mut config = Config::new();
    config
        .consume_fuel(true)
        .epoch_interruption(true)
        .wasm_backtrace_max_frames(None)
        .wasm_gc(false)
        .wasm_function_references(false)
        .wasm_threads(false)
        .wasm_stack_switching(false)
        // These two keep `task.return`, `stream.*`, `future.*` and
        // `error-context.*` from compiling, so `other_string_encoding` need
        // not read their string options. Turning either on means extending
        // that scan.
        .wasm_component_model_async(false)
        .wasm_component_model_error_context(false)
        .wasm_memory64(false)
        // A memory image up to this size is mapped at each start, and a
        // larger one that is mostly zeros is copied: C#'s, of a pack saved
        // already started, is 24 MiB with 2 in use, and copying it took half
        // of the first call. It is kept whole beside the code.
        .memory_guaranteed_dense_image_size(32 << 20);
    Engine::new(&config)
}

/// Spec §7.3: the [`RUNTIME_IMPORTS`] interfaces and no others, linked
/// one by one as `wasmtime_wasi::p2::add_to_linker_with_options_sync`
/// links them, without its sockets lines. `wasi:clocks/monotonic-clock`
/// is [`ClockView`], whose clock never waits, and `wasi:cli/stderr` gives
/// the store's [`StderrSink`].
fn pack_linker(engine: &Engine) -> wasmtime::Result<Linker<PackState>> {
    type T = PackState;
    let mut linker = Linker::new(engine);
    let l = &mut linker;
    cli::environment::add_to_linker::<T, WasiCli>(l, T::cli)?;
    cli::exit::add_to_linker::<T, WasiCli>(l, T::cli)?;
    cli::stdin::add_to_linker::<T, WasiCli>(l, T::cli)?;
    cli::stdout::add_to_linker::<T, WasiCli>(l, T::cli)?;
    cli::stderr::add_to_linker::<T, PackStderr>(l, |s| StderrView {
        table: &mut s.table,
        sink: &s.stderr,
    })?;
    cli::terminal_input::add_to_linker::<T, WasiCli>(l, T::cli)?;
    cli::terminal_output::add_to_linker::<T, WasiCli>(l, T::cli)?;
    cli::terminal_stdin::add_to_linker::<T, WasiCli>(l, T::cli)?;
    cli::terminal_stdout::add_to_linker::<T, WasiCli>(l, T::cli)?;
    cli::terminal_stderr::add_to_linker::<T, WasiCli>(l, T::cli)?;
    wasmtime_wasi_io::bindings::wasi::io::error::add_to_linker::<T, HasIo>(l, |s| &mut s.table)?;
    sync::io::poll::add_to_linker::<T, HasIo>(l, |s| &mut s.table)?;
    sync::io::streams::add_to_linker::<T, HasIo>(l, |s| &mut s.table)?;
    clocks::monotonic_clock::add_to_linker::<T, PackClock>(l, |s| ClockView {
        due: s.due,
        clocks: s.clocks(),
    })?;
    clocks::wall_clock::add_to_linker::<T, WasiClocks>(l, T::clocks)?;
    sync::filesystem::types::add_to_linker::<T, WasiFilesystem>(l, T::filesystem)?;
    filesystem::preopens::add_to_linker::<T, WasiFilesystem>(l, T::filesystem)?;
    random::random::add_to_linker::<T, WasiRandom>(l, |s| s.ctx.random())?;
    random::insecure::add_to_linker::<T, WasiRandom>(l, |s| s.ctx.random())?;
    random::insecure_seed::add_to_linker::<T, WasiRandom>(l, |s| s.ctx.random())?;
    // Capabilities: linked here for every pack, and reached only by one
    // that `load` let past its grants.
    environment::add_to_linker::<T, HasSelf<T>>(l, |s| s)?;
    files::add_to_linker::<T, HasSelf<T>>(l, |s| s)?;
    commands::add_to_linker::<T, HasSelf<T>>(l, |s| s)?;
    wasmtime_wasi_http::p2::add_only_http_to_linker_sync(l)?;
    Ok(linker)
}

/// `wasi:clocks/monotonic-clock`'s host: the real clock. In a call the page
/// waits for, its subscriptions are ready at once (spec §7.3); in an event
/// call they wait, no longer than the call may run.
struct PackClock;

impl HasData for PackClock {
    type Data<'a> = ClockView<'a>;
}

struct ClockView<'a> {
    /// When this event call must end; `None` for any other call.
    due: Option<Instant>,
    clocks: WasiClocksCtxView<'a>,
}

impl clocks::monotonic_clock::Host for ClockView<'_> {
    fn now(&mut self) -> wasmtime::Result<u64> {
        clocks::monotonic_clock::Host::now(&mut self.clocks)
    }

    fn resolution(&mut self) -> wasmtime::Result<u64> {
        clocks::monotonic_clock::Host::resolution(&mut self.clocks)
    }

    fn subscribe_instant(&mut self, when: u64) -> wasmtime::Result<Resource<DynPollable>> {
        let now = self.now()?;
        self.subscribe_duration(when.saturating_sub(now))
    }

    fn subscribe_duration(&mut self, when: u64) -> wasmtime::Result<Resource<DynPollable>> {
        let Some(due) = self.due else {
            return ready_now(self.clocks.table);
        };
        let left = due.saturating_duration_since(Instant::now());
        let when = when.min(u64::try_from(left.as_nanos()).unwrap_or(u64::MAX));
        clocks::monotonic_clock::Host::subscribe_duration(&mut self.clocks, when)
    }
}

/// A pollable that is ready at once: what a pack's clock subscription
/// gets, so `time.Sleep` spins on fuel instead of waiting.
fn ready_now(table: &mut ResourceTable) -> wasmtime::Result<Resource<DynPollable>> {
    let ready = table.push(Ready)?;
    wasmtime_wasi::p2::subscribe(table, ready)
}

struct Ready;

#[wasmtime_wasi::async_trait]
impl Pollable for Ready {
    async fn ready(&mut self) {}
}

/// `wasmtime-wasi`'s private `HasIo`: the `wasi:io` interfaces' host is the
/// resource table.
struct HasIo;

impl HasData for HasIo {
    type Data<'a> = &'a mut ResourceTable;
}

/// `wasi:cli/stderr`'s host: it hands out the store's [`StderrSink`].
struct PackStderr;

impl HasData for PackStderr {
    type Data<'a> = StderrView<'a>;
}

struct StderrView<'a> {
    table: &'a mut ResourceTable,
    sink: &'a StderrSink,
}

impl cli::stderr::Host for StderrView<'_> {
    fn get_stderr(&mut self) -> wasmtime::Result<Resource<DynOutputStream>> {
        let stream: DynOutputStream = Box::new(self.sink.clone());
        Ok(self.table.push(stream)?)
    }
}

/// A pack's stderr (spec §7.3): keeps the first `limit` bytes written since
/// it was last cleared and drops the rest. It never reports `Closed` and
/// never traps.
#[derive(Clone)]
struct StderrSink(Arc<Mutex<Kept>>);

struct Kept {
    bytes: Vec<u8>,
    limit: usize,
}

impl StderrSink {
    fn new(limit: usize) -> StderrSink {
        StderrSink(Arc::new(Mutex::new(Kept {
            bytes: Vec::new(),
            limit,
        })))
    }

    fn kept(&self) -> MutexGuard<'_, Kept> {
        self.0
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner())
    }

    fn clear(&self) {
        self.kept().bytes.clear();
    }

    /// The first line written that is not blank, without its line ending.
    fn first_line(&self) -> Option<String> {
        let kept = self.kept();
        String::from_utf8_lossy(&kept.bytes)
            .lines()
            .map(str::trim_end)
            .find(|line| !line.trim().is_empty())
            .map(str::to_owned)
    }
}

#[wasmtime_wasi::async_trait]
impl Pollable for StderrSink {
    async fn ready(&mut self) {}
}

impl OutputStream for StderrSink {
    fn write(&mut self, bytes: Bytes) -> StreamResult<()> {
        let mut kept = self.kept();
        let room = kept.limit.saturating_sub(kept.bytes.len());
        kept.bytes
            .extend_from_slice(&bytes[..bytes.len().min(room)]);
        Ok(())
    }

    fn flush(&mut self) -> StreamResult<()> {
        Ok(())
    }

    fn check_write(&mut self) -> StreamResult<usize> {
        Ok(STDERR_WRITE)
    }
}

/// Advances the pack engine's epoch every [`TICK`] until dropped.
struct Ticker {
    stop: Option<mpsc::Sender<()>>,
    thread: Option<JoinHandle<()>>,
}

impl Ticker {
    fn start(engine: &Engine) -> Ticker {
        let (stop, stopped) = mpsc::channel::<()>();
        let engine = engine.clone();
        let thread = std::thread::Builder::new()
            .name("gooey-pack-epoch".into())
            .spawn(move || {
                while let Err(RecvTimeoutError::Timeout) = stopped.recv_timeout(TICK) {
                    engine.increment_epoch();
                }
            })
            .expect("starting the pack epoch thread");
        Ticker {
            stop: Some(stop),
            thread: Some(thread),
        }
    }
}

impl Drop for Ticker {
    fn drop(&mut self) {
        drop(self.stop.take());
        if let Some(thread) = self.thread.take() {
            let _ = thread.join();
        }
    }
}

/// One instance's store data.
struct PackState {
    ctx: WasiCtx,
    table: ResourceTable,
    limiter: Limiter,
    stderr: StderrSink,
    /// The most bytes of a program's stream a pack is given.
    output_bytes: usize,
    asker: Asker,
    /// When this event call must end. `None` in an instance whose calls
    /// the page waits for, where nothing may wait.
    due: Option<Instant>,
    /// When the time of the running start or call is over ([`set_time`]).
    until: Instant,
    /// The packs this instance called, by `Id`.
    callees: HashMap<String, calls::Callable>,
    /// The span of the call that runs, which those it makes are below.
    span: Context,
    /// `files.root`'s answer.
    files: Result<String, String>,
    http: WasiHttpCtx,
    outbound: Outbound,
}

impl WasiHttpView for PackState {
    fn http(&mut self) -> WasiHttpCtxView<'_> {
        WasiHttpCtxView {
            hooks: &mut self.outbound,
            table: &mut self.table,
            ctx: &mut self.http,
        }
    }
}

/// Whose instance a store holds, and who decides what it may do.
#[derive(Clone)]
struct Asker {
    package: Package,
    gate: Gate,
    /// The directory a pack with [`Capability::Fs`] reads: as its grant
    /// writes it, and what that was at the load.
    files: Option<(String, PathBuf)>,
    /// The commands a pack with [`Capability::Exec`] was granted.
    commands: Vec<(String, Command)>,
    children: Children,
}

impl Asker {
    /// The one directory the package was granted, which must be there.
    fn directory(&self) -> Result<(String, PathBuf), String> {
        let mut dirs = self.gate.granted(&self.package, Capability::Fs);
        if dirs.len() != 1 {
            return Err(format!(
                "it is allowed {} directories, and may have one",
                dirs.len()
            ));
        }
        let dir = dirs.remove(0);
        let cannot = |e: std::io::Error| format!("the directory it is allowed, {dir:?}: {e}");
        let path = Path::new(&dir).canonicalize().map_err(cannot)?;
        if !path.is_dir() {
            return Err(cannot(std::io::ErrorKind::NotADirectory.into()));
        }
        Ok((dir, path))
    }
}

impl PackState {
    /// A context that grants nothing (spec §7.3): no arguments, no
    /// environment, no preopened directory, an empty stdin, stdout
    /// discarded, the real clocks and random source, and no network. An
    /// event call's, for a pack that may read files, has their directory,
    /// read-only, as `/`.
    fn new(limits: &PackLimits, asker: Asker, due: Option<Instant>) -> PackState {
        let mut wasi = WasiCtxBuilder::new();
        wasi.max_random_size(limits.random_bytes);
        let mut files = Err("files can be read only from an event, such as a Click".into());
        if let (Some(_), Some((dir, path))) = (due, &asker.files) {
            files = if !asker.gate.allows(&asker.package, Capability::Fs, Some(dir)) {
                Err("this package is not allowed to read files".into())
            } else {
                match crate::preopen(&mut wasi, path) {
                    Ok(()) => Ok("/".into()),
                    Err(e) => Err(format!("{e:#}")),
                }
            };
        }
        PackState {
            ctx: wasi.build(),
            table: ResourceTable::new(),
            limiter: Limiter {
                memory_bytes: limits.memory_bytes,
                memory: 0,
                growing: 0,
                together: Arc::default(),
                node: Arc::default(),
                table_elements: limits.table_elements,
                instances: limits.instances,
                memories: limits.memories,
                tables: limits.tables,
                refused_memory: false,
                refused_table: false,
            },
            stderr: StderrSink::new(limits.stderr_bytes),
            output_bytes: limits.result_bytes,
            http: WasiHttpCtx::new(),
            outbound: Outbound {
                package: asker.package.clone(),
                gate: asker.gate.clone(),
                due,
            },
            asker,
            due,
            until: Instant::now(),
            callees: HashMap::new(),
            span: Context::new(),
            files,
        }
    }
}

impl PackState {
    /// Lets go of the last call's span, here and in what it called.
    fn leave_trace(&mut self) {
        self.span = Context::new();
        for callee in self.callees.values_mut() {
            callee.leave_trace();
        }
    }

    /// Moves the end of an event call's waits.
    fn wait_until(&mut self, due: Instant) {
        self.due = Some(due);
        self.outbound.due = Some(due);
    }
}

/// `gooey:host/environment`. Each name is decided, whatever the load was
/// told: the grant names variables, not the environment.
impl environment::Host for PackState {
    fn get(&mut self, name: String) -> Result<Option<String>, String> {
        let Asker { package, gate, .. } = &self.asker;
        if !gate.allows(package, Capability::Env, Some(&name)) {
            let shown = cut(&name, 128);
            let granted = gate.granted(package, Capability::Env).join(", ");
            return Err(format!(
                "{shown:?} is not a variable this package is allowed to read; allowed: {granted}"
            ));
        }
        Ok(std::env::var_os(name).map(|v| v.to_string_lossy().into_owned()))
    }

    fn names(&mut self) -> Vec<String> {
        let Asker { package, gate, .. } = &self.asker;
        gate.granted(package, Capability::Env)
    }
}

/// `gooey:host/files`.
impl files::Host for PackState {
    fn root(&mut self) -> Result<String, String> {
        self.files.clone()
    }
}

/// `gooey:host/commands`.
impl commands::Host for PackState {
    fn allowed(&mut self) -> Vec<commands::Command> {
        let allowed = self.asker.commands.iter();
        allowed
            .map(|(name, command)| commands::Command {
                name: name.clone(),
                takes_arguments: command.more,
            })
            .collect()
    }

    fn run(
        &mut self,
        name: String,
        arguments: Vec<String>,
        combined: bool,
    ) -> Result<commands::Output, String> {
        let shown = cut(&name, 128);
        let Some(due) = self.due else {
            return Err("a command runs only for an event, such as a Click".into());
        };
        // One more for each, so that empty ones count too.
        let size: usize = arguments.iter().map(|a| a.len() + 1).sum();
        if size > ARGUMENT_BYTES {
            return Err(format!(
                "{shown:?} was given {size} bytes of arguments; it may have {ARGUMENT_BYTES}"
            ));
        }
        let asker = &self.asker;
        let command = asker.commands.iter().find(|(n, _)| *n == name);
        let command = command.filter(|_| asker.gate.allows_run(&asker.package, &name, &arguments));
        let Some((_, command)) = command else {
            return Err(format!("this package is not allowed to run {shown:?}"));
        };
        if !command.more && !arguments.is_empty() {
            return Err(format!("{shown:?} takes no more arguments"));
        }
        let due = due.min(Instant::now() + COMMAND_TIME);
        let ran = asker
            .children
            .run(command, &arguments, combined, self.output_bytes, due);
        let out = ran.map_err(|e| format!("{shown}: {e}"))?;
        Ok(commands::Output {
            stdout: out.stdout,
            stderr: out.stderr,
            ended: out.ended,
        })
    }
}

impl WasiView for PackState {
    fn ctx(&mut self) -> WasiCtxView<'_> {
        WasiCtxView {
            ctx: &mut self.ctx,
            table: &mut self.table,
        }
    }
}

/// The store's limits (spec §7.4): linear memory in total across the
/// store's memories, the store counts, and elements per table. It records
/// a refused growth.
struct Limiter {
    memory_bytes: usize,
    /// The store's linear memory so far.
    memory: usize,
    /// How much of that the growth allowed last asked for, until it is known
    /// to have happened: one past a memory's own maximum does not.
    growing: usize,
    /// That of every store of one chain of calls: `memory_bytes` is for all
    /// of them.
    together: Arc<AtomicUsize>,
    /// That of every store of a [`node::Node`], which counts it and does not
    /// limit it here.
    node: Arc<AtomicUsize>,
    table_elements: usize,
    instances: usize,
    memories: usize,
    tables: usize,
    refused_memory: bool,
    refused_table: bool,
}

impl Limiter {
    fn forget_refusals(&mut self) {
        self.refused_memory = false;
        self.refused_table = false;
    }
}

/// The memory goes with the store.
impl Drop for Limiter {
    fn drop(&mut self) {
        self.together.fetch_sub(self.memory, Relaxed);
        self.node.fetch_sub(self.memory, Relaxed);
    }
}

impl ResourceLimiter for Limiter {
    fn memory_growing(
        &mut self,
        current: usize,
        desired: usize,
        _maximum: Option<usize>,
    ) -> wasmtime::Result<bool> {
        self.growing = 0;
        // One thread runs a chain, so nothing changes `together` between.
        let others = self.together.load(Relaxed) - self.memory;
        let total = self.memory.saturating_sub(current).saturating_add(desired);
        if total.saturating_add(others) > self.memory_bytes {
            self.refused_memory = true;
            return Ok(false);
        }
        self.growing = total.saturating_sub(self.memory);
        self.node.fetch_add(self.growing, Relaxed);
        self.memory = total;
        self.together.store(others + total, Relaxed);
        Ok(true)
    }

    fn memory_grow_failed(&mut self, _error: wasmtime::Error) -> wasmtime::Result<()> {
        let growth = std::mem::take(&mut self.growing);
        self.memory -= growth;
        self.together.fetch_sub(growth, Relaxed);
        self.node.fetch_sub(growth, Relaxed);
        Ok(())
    }

    fn table_growing(
        &mut self,
        _current: usize,
        desired: usize,
        _maximum: Option<usize>,
    ) -> wasmtime::Result<bool> {
        if desired > self.table_elements {
            self.refused_table = true;
            return Ok(false);
        }
        Ok(true)
    }

    fn instances(&self) -> usize {
        self.instances
    }

    fn memories(&self) -> usize {
        self.memories
    }

    fn tables(&self) -> usize {
        self.tables
    }
}

/// The export indices of `gooey:pack/functions@0.1.0`, and of
/// `gooey:pack/signatures@0.1.0` for a pack that has it.
#[derive(Clone, Copy)]
struct Exports {
    signatures: Option<ComponentExportIndex>,
    describe: ComponentExportIndex,
    check: ComponentExportIndex,
    call: ComponentExportIndex,
}

impl Exports {
    fn of(component: &Component) -> Option<Exports> {
        let functions = component.get_export_index(None, FUNCTIONS_EXPORT)?;
        let func = |name| component.get_export_index(Some(&functions), name);
        let signatures = component
            .get_export_index(None, SIGNATURES_EXPORT)
            .and_then(|i| component.get_export_index(Some(&i), "signatures"));
        Some(Exports {
            signatures,
            describe: func("describe")?,
            check: func("check")?,
            call: func("call")?,
        })
    }
}

/// A pack that loaded: what starts its instances, and the run's tally.
struct Loaded {
    pre: InstancePre<PackState>,
    exports: Exports,
    signatures: Vec<Signature>,
    asker: Asker,
    /// The capabilities it imports.
    needs: Vec<Capability>,
    /// How many packages deep a call into it can go, itself included.
    depth: usize,
    /// Whether strict mode would have refused what it imports.
    loose: bool,
    /// The ids of the packages it calls, linked for as long as it is loaded.
    calls: Vec<String>,
    /// `None` after a failure, when the next check or call starts a new
    /// one, and once the pack is past its call time (`keep`).
    live: Option<Live>,
    /// Failing checks and calls this run.
    failures: u32,
    /// Wall time in starts, describes, checks and calls this run.
    time: Duration,
    /// The fuel the last check or call used; `None` when it ran no code.
    fuel: Option<u64>,
}

impl Loaded {
    /// Runs `f` on a live instance, starting one first if the last failed.
    /// `f`'s `Err` is a wasmtime error: it drops the instance and, unless it
    /// is a result past the hostcall fuel, counts as a failure. Its
    /// `Ok(Err(…))` is a failure the instance survives.
    fn run<R>(
        &mut self,
        id: &str,
        limits: &PackLimits,
        ticks: u64,
        f: impl FnOnce(&mut Live) -> wasmtime::Result<Result<R, CallFailure>>,
    ) -> Result<R, CallFailure> {
        self.fuel = None;
        self.enabled(id, limits)?;
        if self.time > limits.call_time {
            return Err(CallFailure::Disabled(format!(
                "package \"{id}\" used more than {:?} of call time and is disabled for this run",
                limits.call_time
            )));
        }
        let began = Instant::now();
        let live = match self.live.take() {
            Some(live) => Ok(live),
            None => {
                let state = PackState::new(limits, self.asker.clone(), None);
                Live::start(&self.pre, &self.exports, state, limits, ticks)
            }
        };
        let mut live = match live {
            Ok(live) => live,
            Err((e, after)) => {
                self.time += began.elapsed();
                return Err(self.failed(call_failure(&e, &after, limits)));
            }
        };
        // A growth refused in an earlier call does not make this call's
        // trap out-of-memory.
        live.store.data_mut().limiter.forget_refusals();
        let out = live.prepare(limits, ticks).and_then(|()| f(&mut live));
        self.time += began.elapsed();
        self.fuel = live
            .store
            .get_fuel()
            .ok()
            .map(|left| limits.call_fuel.saturating_sub(left));
        match out {
            Ok(r) => {
                self.keep(live, limits);
                r
            }
            Err(e) => Err(self.failed(call_failure(&e, &live.aftermath(), limits))),
        }
    }

    /// Keeps `live` for the next check or call unless the pack is past its
    /// call time, so a disabled pack holds no instance. A failure drops
    /// the instance anyway.
    fn keep(&mut self, live: Live, limits: &PackLimits) {
        if self.time <= limits.call_time {
            self.live = Some(live);
        }
    }

    /// Counts `failure` toward `failures` and passes it on.
    fn failed(&mut self, failure: CallFailure) -> CallFailure {
        self.count(&failure);
        failure
    }

    /// Counts a call that broke a limit or trapped toward `failures`.
    fn count(&mut self, failure: &CallFailure) {
        if matches!(
            failure,
            CallFailure::Trapped(_)
                | CallFailure::OutOfFuel
                | CallFailure::OutOfMemory
                | CallFailure::TimedOut
        ) {
            self.failures += 1;
        }
    }

    /// Refuses a pack that failed too often to run again.
    fn enabled(&self, id: &str, limits: &PackLimits) -> Result<(), CallFailure> {
        if self.failures < limits.failures {
            return Ok(());
        }
        Err(CallFailure::Disabled(format!(
            "package \"{id}\" failed {} times and is disabled for this run",
            self.failures
        )))
    }
}

type CheckFunc = TypedFunc<(String, Vec<ArgShape>), (Result<(), CallError>,)>;
type CallFunc = TypedFunc<(String, Vec<Value>), (Result<Value, CallError>,)>;

/// An instance and its typed exports. Each gives a value the host owns,
/// copied while `TypedFunc::call` lifts it: before it returns, `call` runs
/// the export's `post-return`, in which a pack frees its result, so nothing
/// may be read from the pack's memory after it. The hostcall fuel bounds
/// that copy, and the smaller limits are checked on what was copied.
struct Live {
    store: Store<PackState>,
    instance: Instance,
    describe: TypedFunc<(), (Vec<FunctionInfo>,)>,
    check: CheckFunc,
    call: CallFunc,
}

impl Live {
    /// Starts an instance under `start_fuel` and the deadline. A failure
    /// comes back with what the store saw.
    fn start(
        pre: &InstancePre<PackState>,
        exports: &Exports,
        state: PackState,
        limits: &PackLimits,
        ticks: u64,
    ) -> Result<Live, (wasmtime::Error, Aftermath)> {
        let mut store = Store::new(pre.engine(), state);
        store.limiter(|s| &mut s.limiter);
        store.set_hostcall_fuel(hostcall_fuel(limits));
        set_time(&mut store, ticks);
        let started = store.set_fuel(limits.start_fuel).and_then(|()| {
            let instance = pre.instantiate(&mut store)?;
            Ok((
                instance,
                instance.get_typed_func(&mut store, exports.describe)?,
                instance.get_typed_func(&mut store, exports.check)?,
                instance.get_typed_func(&mut store, exports.call)?,
            ))
        });
        match started {
            Ok((instance, describe, check, call)) => Ok(Live {
                store,
                instance,
                describe,
                check,
                call,
            }),
            Err(e) => Err((e, Aftermath::of(&store))),
        }
    }

    /// Before each describe, check or call: an empty stderr, `call_fuel`
    /// and a new deadline.
    fn prepare(&mut self, limits: &PackLimits, ticks: u64) -> wasmtime::Result<()> {
        self.store.data().stderr.clear();
        self.store.set_fuel(limits.call_fuel)?;
        set_time(&mut self.store, ticks);
        Ok(())
    }

    /// Before each call of an instance that is used for more than one event
    /// call: what [`event_call`] gives a new one, until `due`.
    fn renew(&mut self, limits: &PackLimits, due: Instant, span: Context) -> wasmtime::Result<()> {
        self.store.set_fuel(limits.event_fuel)?;
        let left = due.saturating_duration_since(Instant::now());
        set_time(&mut self.store, ticks(left));
        let state = self.store.data_mut();
        state.stderr.clear();
        state.limiter.forget_refusals();
        state.wait_until(due);
        state.span = span;
        Ok(())
    }

    /// Runs `call`. `Ok(Err(…))` is a failure the instance survives.
    fn call(
        &mut self,
        name: String,
        args: Vec<Value>,
        limits: &PackLimits,
    ) -> wasmtime::Result<Result<Value, CallFailure>> {
        let (result,) = self.call.call(&mut self.store, (name, args))?;
        match result {
            Ok(v) => Ok(value(v, limits)),
            Err(e) => Ok(Err(CallFailure::Pack(call_error(e, limits)))),
        }
    }

    fn aftermath(&self) -> Aftermath {
        Aftermath::of(&self.store)
    }

    /// Runs `describe` and applies spec §3's rules to its list.
    /// `Ok(Err(rule))` is the rule it broke.
    fn describe(
        &mut self,
        limits: &PackLimits,
    ) -> wasmtime::Result<Result<Vec<FunctionInfo>, String>> {
        let (functions,) = match self.describe.call(&mut self.store, ()) {
            Err(e) if is_hostcall_fuel(&e) => return Ok(Err(lists_too_much(limits))),
            Err(e) if is_not_utf8(&e) => return Ok(Err(NOT_UTF8.into())),
            r => r?,
        };
        if let Err(rule) = count_rule(functions.len(), limits) {
            return Ok(Err(rule));
        }
        let mut seen = HashSet::new();
        for f in &functions {
            if let Err(rule) = function_rule(&f.name, f.positions, &seen, limits) {
                return Ok(Err(rule));
            }
            seen.insert(f.name.as_str());
        }
        Ok(Ok(functions))
    }

    /// Runs `signatures` and applies the contract's rules to its list.
    /// `Ok(Err(rule))` is the rule it broke.
    fn signatures(
        &mut self,
        export: &TypedFunc<(), (Vec<Signature>,)>,
        functions: &[FunctionInfo],
        limits: &PackLimits,
    ) -> wasmtime::Result<Result<Vec<Signature>, String>> {
        let (signatures,) = match export.call(&mut self.store, ()) {
            Err(e) if is_hostcall_fuel(&e) => {
                return Ok(Err(format!(
                    "{}, and a function may have at most {PARAMETERS} parameters",
                    lists_too_much(limits)
                )));
            }
            Err(e) if is_not_utf8(&e) => return Ok(Err(NOT_UTF8.into())),
            r => r?,
        };
        for (i, s) in signatures.iter().enumerate() {
            let parameters = s.parameters.len();
            if let Err(rule) = signature_rule(&s.name, parameters, functions, &signatures[..i]) {
                return Ok(Err(rule));
            }
        }
        Ok(Ok(signatures))
    }
}

/// What a store saw before it failed, for classifying the failure.
struct Aftermath {
    refused_memory: bool,
    refused_table: bool,
    stderr: Option<String>,
}

impl Aftermath {
    fn of(store: &Store<PackState>) -> Aftermath {
        let s = store.data();
        Aftermath {
            refused_memory: s.limiter.refused_memory,
            refused_table: s.limiter.refused_table,
            stderr: s.stderr.first_line(),
        }
    }
}

/// `describe`'s list length against spec §3's rules.
fn count_rule(n: usize, limits: &PackLimits) -> Result<(), String> {
    if n == 0 {
        return Err("lists no function".into());
    }
    if n > limits.functions {
        return Err(format!(
            "lists {n} functions; a pack may list at most {}",
            limits.functions
        ));
    }
    Ok(())
}

/// One `describe` entry against spec §3's rules. `seen` holds the names
/// before it.
fn function_rule(
    name: &str,
    positions: Positions,
    seen: &HashSet<&str>,
    limits: &PackLimits,
) -> Result<(), String> {
    if name.len() > limits.name_bytes {
        return Err(format!(
            "a name is {} bytes; a name may be at most {}",
            name.len(),
            limits.name_bytes
        ));
    }
    if !is_function_name(name) {
        return Err(format!("{name} is not a markup function name"));
    }
    if seen.contains(name) {
        return Err(format!("{name} is listed twice"));
    }
    if positions == Positions::empty() {
        return Err(format!("{name} has no position"));
    }
    Ok(())
}

/// One `signatures` entry against the contract's rules. `seen` holds the
/// entries before it. A described name is within `describe`'s rules, so
/// what passes is no longer than its list.
fn signature_rule(
    name: &str,
    parameters: usize,
    functions: &[FunctionInfo],
    seen: &[Signature],
) -> Result<(), String> {
    if !functions.iter().any(|f| f.name == name) {
        return Err(format!(
            "entry {} names no function it describes",
            seen.len() + 1
        ));
    }
    if seen.iter().any(|s| s.name == name) {
        return Err(format!("{name} is listed twice"));
    }
    if parameters > PARAMETERS {
        return Err(format!(
            "{name} has {parameters} parameters; a function may have at most {PARAMETERS}"
        ));
    }
    Ok(())
}

/// Markup's function grammar, `[A-Za-z_][A-Za-z0-9_]*`.
fn is_function_name(name: &str) -> bool {
    let mut bytes = name.bytes();
    bytes
        .next()
        .is_some_and(|b| b.is_ascii_alphabetic() || b == b'_')
        && bytes.all(|b| b.is_ascii_alphanumeric() || b == b'_')
}

/// A pack's `call-error`, its message cut to `message_bytes`.
fn call_error(e: CallError, limits: &PackLimits) -> CallError {
    let cut = |m: String| cut(&m, limits.message_bytes);
    match e {
        CallError::UnknownFunction(m) => CallError::UnknownFunction(cut(m)),
        CallError::BadArguments(m) => CallError::BadArguments(cut(m)),
        CallError::Failed(m) => CallError::Failed(cut(m)),
    }
}

/// A pack's result, unless it is over `result_bytes`.
fn value(v: Value, limits: &PackLimits) -> Result<Value, CallFailure> {
    let n = match &v {
        Value::Text(s) | Value::Json(s) => s.len(),
        Value::Image(bytes) => bytes.len(),
        _ => 0,
    };
    if n > limits.result_bytes {
        return Err(CallFailure::ResultTooLarge(format!(
            "the pack returned {n} bytes; a result may be at most {}",
            limits.result_bytes
        )));
    }
    Ok(v)
}

/// What a failed start, describe, check or call was (spec §7.4).
#[derive(Debug, PartialEq)]
enum Failure {
    OutOfFuel,
    TimedOut,
    OutOfMemory,
    /// The pack called `exit` with this code.
    Exit(i32),
    /// A string or list the host lifted ran past the hostcall fuel.
    HostcallFuel,
    /// Any other failure: its message, spec §4.
    Trapped(String),
}

/// Classifies a wasmtime error. `refused` is whether the store's limiter
/// refused a growth before it.
fn classify(e: &wasmtime::Error, refused: bool) -> Failure {
    match e.downcast_ref::<Trap>() {
        Some(Trap::OutOfFuel) => return Failure::OutOfFuel,
        Some(Trap::Interrupt) => return Failure::TimedOut,
        Some(Trap::HostcallFuelExhausted) => return Failure::HostcallFuel,
        _ => {}
    }
    if let Some(exit) = e.downcast_ref::<I32Exit>() {
        return Failure::Exit(exit.0);
    }
    if refused || store_count(e).is_some() {
        return Failure::OutOfMemory;
    }
    Failure::Trapped(trap_text(e))
}

/// The hostcall fuel of each store (spec §7.4): no string or list a pack
/// hands the host is lifted past it.
fn hostcall_fuel(limits: &PackLimits) -> usize {
    limits.result_bytes.saturating_mul(4)
}

/// The rule a pack broke when [`is_not_utf8`]. It says "a string", not "a
/// name": wasmtime gives the same error for a name in the answer and for a
/// string the pack handed a host import on the way to it.
const NOT_UTF8: &str = "a string is not UTF-8";

/// Whether a string the host lifted is not UTF-8.
fn is_not_utf8(e: &wasmtime::Error) -> bool {
    e.downcast_ref::<std::str::Utf8Error>().is_some()
}

/// The rule a `describe` or `signatures` answer past [`hostcall_fuel`]
/// broke. The answer is copied whole, so the host can't say which part was
/// too long.
fn lists_too_much(limits: &PackLimits) -> String {
    format!(
        "lists more than {} bytes; a pack may list at most {} functions, \
         and a name may be at most {} bytes",
        hostcall_fuel(limits),
        limits.functions,
        limits.name_bytes
    )
}

fn is_hostcall_fuel(e: &wasmtime::Error) -> bool {
    matches!(e.downcast_ref::<Trap>(), Some(Trap::HostcallFuelExhausted))
}

/// The first string encoding other than `utf8` that a `canon lift` or
/// `canon lower` in `bytes` names, nested components and modules included.
/// The other intrinsics with string options (`task.return`, `stream.*`,
/// `future.*`, `error-context.*`) are not read: [`pack_engine`] turns
/// component-model async off, so a component that uses one fails to
/// compile. Turning async or error-context on means reading them here too.
fn other_string_encoding(bytes: &[u8]) -> wasmparser::Result<Option<&'static str>> {
    use wasmparser::{CanonicalFunction, CanonicalOption, Payload};
    for payload in wasmparser::Parser::new(0).parse_all(bytes) {
        let Payload::ComponentCanonicalSection(section) = payload? else {
            continue;
        };
        for function in section {
            let (CanonicalFunction::Lift { options, .. }
            | CanonicalFunction::Lower { options, .. }) = function?
            else {
                continue;
            };
            for option in options.iter() {
                match option {
                    CanonicalOption::UTF16 => return Ok(Some("utf16")),
                    CanonicalOption::CompactUTF16 => return Ok(Some("latin1+utf16")),
                    _ => {}
                }
            }
        }
    }
    Ok(None)
}

/// The `Display` of the trap in `e`, or else its top-level message.
fn trap_text(e: &wasmtime::Error) -> String {
    match e.downcast_ref::<Trap>() {
        Some(trap) => trap.to_string(),
        None => e.to_string(),
    }
}

/// Which store count the limiter refused, when `e` is that refusal. The
/// counts are read when the limiter is set, so wasmtime's message is the
/// only record of which one.
fn store_count(e: &wasmtime::Error) -> Option<&'static str> {
    e.chain().find_map(|cause| {
        let m = cause.to_string();
        [
            ("instance count too high", "instances"),
            ("memory count too high", "memories"),
            ("table count too high", "tables"),
        ]
        .into_iter()
        .find_map(|(says, which)| m.contains(says).then_some(which))
    })
}

/// A trap message with the call's stderr line, each cut (spec §4).
fn trapped(message: &str, stderr: Option<&str>, limits: &PackLimits) -> String {
    let mut out = cut(message, limits.message_bytes);
    if let Some(line) = stderr {
        out.push_str("; stderr: ");
        out.push_str(&cut(line, limits.message_bytes));
    }
    out
}

fn call_failure(e: &wasmtime::Error, after: &Aftermath, limits: &PackLimits) -> CallFailure {
    match classify(e, after.refused_memory || after.refused_table) {
        Failure::OutOfFuel => CallFailure::OutOfFuel,
        Failure::TimedOut => CallFailure::TimedOut,
        Failure::OutOfMemory => CallFailure::OutOfMemory,
        Failure::Exit(n) => CallFailure::Trapped(format!("exited with code {n}")),
        // The lift stops at the fuel, so how large the result was is not
        // known, only that it was more than the fuel.
        Failure::HostcallFuel => CallFailure::ResultTooLarge(format!(
            "the pack returned more than {} bytes; a result may be at most {}",
            hostcall_fuel(limits),
            limits.result_bytes
        )),
        Failure::Trapped(m) => CallFailure::Trapped(trapped(&m, after.stderr.as_deref(), limits)),
    }
}

/// A failure while a load starts the pack or runs `describe`: spec §6.2's
/// two limiter rows, or else `trapped`.
fn load_failure(
    source: &str,
    e: &wasmtime::Error,
    after: &Aftermath,
    limits: &PackLimits,
) -> LoadError {
    if after.refused_memory {
        return LoadError::Invalid(format!(
            "{source} needs more memory than {} bytes to start",
            limits.memory_bytes
        ));
    }
    if let Some(which) = store_count(e) {
        let limit = match which {
            "instances" => limits.instances,
            "memories" => limits.memories,
            _ => limits.tables,
        };
        return LoadError::Invalid(format!("{source} needs more than {limit} {which} to start"));
    }
    LoadError::Trapped(match e.downcast_ref::<I32Exit>() {
        Some(exit) => format!("exited with code {}", exit.0),
        None => trapped(&trap_text(e), after.stderr.as_deref(), limits),
    })
}

/// `s` cut to at most `max` bytes at a UTF-8 boundary, with `…` appended
/// when cut.
fn cut(s: &str, max: usize) -> String {
    if s.len() <= max {
        return s.to_owned();
    }
    let mut end = max;
    while !s.is_char_boundary(end) {
        end -= 1;
    }
    format!("{}…", &s[..end])
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::player::gooey::pack::types::Kind;

    /// A new empty directory for one test, removed when dropped.
    struct Scratch(PathBuf);

    impl Scratch {
        fn new(name: &str) -> Scratch {
            let dir = std::env::temp_dir()
                .join(format!("gooey-host-packs-{name}-{}", std::process::id()));
            let _ = std::fs::remove_dir_all(&dir);
            std::fs::create_dir_all(&dir).unwrap();
            Scratch(dir)
        }
    }

    impl Drop for Scratch {
        fn drop(&mut self) {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }

    /// A growth past the memory's own maximum is allowed by the limiter and
    /// does not happen, so it is not counted.
    #[test]
    fn a_growth_that_fails_is_not_counted() {
        let engine = Engine::default();
        let wat = r#"(module (memory (export "m") 1 2)
            (func (export "grow") (param i32) (result i32) local.get 0 memory.grow))"#;
        let module = wasmtime::Module::new(&engine, wat).unwrap();
        let page = 64 << 10;
        let together = Arc::new(AtomicUsize::new(0));
        let limiter = Limiter {
            memory_bytes: 10 * page,
            memory: 0,
            growing: 0,
            together: together.clone(),
            node: Arc::default(),
            table_elements: 0,
            instances: 1,
            memories: 1,
            tables: 0,
            refused_memory: false,
            refused_table: false,
        };
        let mut store = Store::new(&engine, limiter);
        store.limiter(|limiter| limiter);
        let instance = wasmtime::Instance::new(&mut store, &module, &[]).unwrap();
        let grow = instance
            .get_typed_func::<i32, i32>(&mut store, "grow")
            .unwrap();
        for _ in 0..3 {
            assert_eq!(grow.call(&mut store, 5).unwrap(), -1);
        }
        assert_eq!(store.data().memory, page);
        assert_eq!(grow.call(&mut store, 1).unwrap(), 1);
        assert_eq!(grow.call(&mut store, 20).unwrap(), -1);
        assert_eq!(store.data().memory, 2 * page);
        assert_eq!(together.load(Relaxed), 2 * page);
        assert_eq!(store.data().node.load(Relaxed), 2 * page);
        assert!(store.data().refused_memory);
    }

    /// An appliance's user can have no home, and so no cache directory. A
    /// store is enough there, and offline a miss is the offline row: that
    /// nothing could be kept is not what is wrong.
    #[test]
    fn with_no_cache_directory_the_stores_are_what_there_is() {
        let scratch = Scratch::new("no-cache");
        let digest = sha256(b"the pack");
        let entry = cache_entry(&scratch.0, &digest);
        std::fs::create_dir_all(entry.parent().unwrap()).unwrap();
        let source = "gooey://packs.example/acme/fx";
        let load = |offline, stores: &[&Path]| {
            let policy = PackPolicy {
                remote: true,
                offline,
                stores: stores.iter().map(|s| s.to_path_buf()).collect(),
                ..PackPolicy::default()
            };
            PackHost::new(scratch.0.clone(), policy)
                .unwrap()
                .remote_pack_in(None, source, &digest)
                .map_err(|e| format!("{e:?}"))
        };

        std::fs::write(&entry, b"the pack").unwrap();
        assert_eq!(load(true, &[&scratch.0]), Ok(b"the pack".to_vec()));

        std::fs::write(&entry, b"garbage").unwrap();
        let miss = load(true, &[&scratch.0]).unwrap_err();
        let row = format!("{source}: {digest} is not in a pack store, and gooey is offline; in ");
        assert!(miss.starts_with("LoadError::NotFound"), "{miss}");
        assert!(miss.contains(&row), "{miss}");
        assert!(miss.contains(&sha256(b"garbage")), "{miss}");

        // To fetch it, or with nowhere at all to look, a directory is needed.
        for (offline, stores) in [(false, &[&*scratch.0][..]), (true, &[])] {
            let no_place = load(offline, stores).unwrap_err();
            assert!(no_place.contains("no user cache directory"), "{no_place}");
        }
    }

    /// A host over a scratch directory holding the fixture pack
    /// (`hosts/packs/build.sh`), with `fx` loaded under `limits`; `None`
    /// (with a note) when `GOOEY_PACKS_DIR` is unset, a failure with
    /// `CI` set.
    fn fixture_host(name: &str, limits: PackLimits) -> Option<(Scratch, PackHost)> {
        let Some(dir) = std::env::var_os("GOOEY_PACKS_DIR") else {
            assert!(
                std::env::var_os("CI").is_none(),
                "GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it"
            );
            eprintln!("skipped: GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it");
            return None;
        };
        let bytes = std::fs::read(PathBuf::from(dir).join("fixture.wasm")).unwrap();
        let scratch = Scratch::new(name);
        std::fs::write(scratch.0.join("fixture.wasm"), &bytes).unwrap();
        let policy = PackPolicy {
            limits,
            ..PackPolicy::default()
        };
        let mut host = PackHost::new(scratch.0.clone(), policy).unwrap();
        host.load("fx".into(), "fixture.wasm".into(), sha256(&bytes))
            .unwrap_or_else(|e| panic!("loading the fixture: {e:?}"));
        Some((scratch, host))
    }

    #[test]
    fn a_pack_disabled_by_its_call_time_keeps_no_instance() {
        // Over its call time at load: the load's own time is past zero.
        let limits = PackLimits {
            call_time: Duration::ZERO,
            ..PackLimits::default()
        };
        let Some((_dir, host)) = fixture_host("over-at-load", limits) else {
            return;
        };
        assert!(
            host.packs["fx"].live.is_none(),
            "a pack past its call time at load keeps its instance"
        );

        // Over its call time after a call that succeeds.
        let Some((_dir, mut host)) = fixture_host("over-after-call", PackLimits::default()) else {
            return;
        };
        let budget = host.policy.limits.call_time;
        host.packs.get_mut("fx").unwrap().time = budget;
        let echoed = host.call("fx".into(), "Echo".into(), vec![Value::Text("a".into())]);
        assert!(
            matches!(echoed, Ok(Value::Text(ref t)) if t == "a"),
            "{echoed:?}"
        );
        assert!(
            host.packs["fx"].live.is_none(),
            "a call that took the pack past its call time left its instance"
        );
    }

    /// A component swapped for a symlink after the containment check is
    /// not followed out of the root.
    #[cfg(unix)]
    #[test]
    fn the_open_does_not_follow_a_symlink() {
        let dir = Scratch::new("nofollow");
        let root = dir.0.canonicalize().unwrap();
        std::fs::write(root.join("target.wasm"), b"x").unwrap();
        std::os::unix::fs::symlink(root.join("target.wasm"), root.join("link.wasm")).unwrap();
        assert!(
            open_pack(&root, &root.join("link.wasm")).is_err(),
            "the open followed a symlink"
        );
    }

    /// A directory on the way to the component swapped for a symlink
    /// after the containment check is not followed out of the root.
    #[cfg(unix)]
    #[test]
    fn the_open_does_not_follow_a_symlinked_directory() {
        let dir = Scratch::new("nofollow-dir");
        let base = dir.0.canonicalize().unwrap();
        let (root, outside) = (base.join("root"), base.join("outside"));
        std::fs::create_dir_all(&root).unwrap();
        std::fs::create_dir_all(&outside).unwrap();
        std::fs::write(outside.join("p.wasm"), b"x").unwrap();
        std::os::unix::fs::symlink(&outside, root.join("sub")).unwrap();
        assert!(
            open_pack(&root, &root.join("sub/p.wasm")).is_err(),
            "the open followed a symlinked directory out of the root"
        );
        // A real directory is walked.
        std::fs::create_dir_all(root.join("real")).unwrap();
        std::fs::write(root.join("real/p.wasm"), b"x").unwrap();
        open_pack(&root, &root.join("real/p.wasm")).unwrap();
    }

    /// Another host's fetch renames its copy over a cache entry while this
    /// one opens it: the new copy is read. A document's file replaced
    /// there is still an error, and an entry that never holds still is
    /// one in the end.
    #[cfg(unix)]
    #[test]
    fn a_cache_entry_replaced_while_it_opens_is_read_again() {
        let dir = Scratch::new("replaced");
        let root = dir.0.canonicalize().unwrap();
        let path = root.join("p.wasm");
        let read = |place, times: usize| {
            std::fs::write(&path, b"old").unwrap();
            let mut left = times;
            read_pack_between(&root, &path, place, 100, || {
                if left > 0 {
                    left -= 1;
                    std::fs::write(root.join("part"), b"new").unwrap();
                    std::fs::rename(root.join("part"), &path).unwrap();
                }
            })
        };
        let refused = |r: Result<Vec<u8>, LoadError>| match r {
            Err(LoadError::Invalid(m)) => assert!(m.contains("the file changed"), "{m}"),
            other => panic!("{other:?}"),
        };
        assert_eq!(read(Place::Cache("p"), 1).unwrap(), b"new");
        assert_eq!(read(Place::Cache("p"), CACHE_LOOKS - 1).unwrap(), b"new");
        refused(read(Place::Cache("p"), CACHE_LOOKS));
        refused(read(Place::Document("p"), 1));
    }

    #[test]
    fn check_imports_names_the_first_ungranted_interface() {
        assert_eq!(
            check_imports(
                [
                    "wasi:cli/stdout@0.2.12",
                    "wasi:sockets/tcp@0.2.12",
                    "gooey:host/process@0.1.0",
                ],
                true
            ),
            Err(ImportProblem::Forbidden("wasi:sockets/tcp@0.2.12"))
        );
        let granted: Vec<String> = RUNTIME_IMPORTS
            .iter()
            .map(|r| format!("{r}@0.2.3"))
            .collect();
        assert_eq!(
            check_imports(
                std::iter::once(TYPES_IMPORT).chain(granted.iter().map(String::as_str)),
                true
            ),
            Ok(Needs::default())
        );
        for strict in [false, true] {
            assert_eq!(
                check_imports(["gooey:pack/types@0.2.0"], strict),
                Err(ImportProblem::OtherContract("0.2.0"))
            );
            let name = "gooey:pack/functions@0.1.0";
            assert_eq!(
                check_imports([name], strict),
                Err(ImportProblem::Forbidden(name))
            );
        }
        for name in [
            "wasi:cli/stdout@0.3.0",
            "wasi:cli/stdout",
            "wasi:cli/stdout@0.2.",
            "wasi:cli/stdout@0.2.x",
        ] {
            assert_eq!(
                check_imports([name], true),
                Err(ImportProblem::Forbidden(name))
            );
        }
    }

    /// Outside strict mode a language's runtime may ask for what it will not
    /// be given.
    #[test]
    fn check_imports_names_what_has_nothing_behind_it() {
        let imports = [
            "wasi:sockets/tcp@0.2.12",
            "wasi:random/insecure-seed@0.2.12",
            "wasi:cli/stdout@0.3.0",
        ];
        assert_eq!(
            check_imports(imports, false),
            Ok(Needs {
                absent: vec![imports[0], imports[2]],
                ..Needs::default()
            })
        );
        for name in imports {
            assert_eq!(
                check_imports([name], true),
                Err(ImportProblem::Forbidden(name))
            );
        }
        // HTTP is a capability, whoever asks.
        let http = "wasi:http/outgoing-handler@0.2.12";
        assert_eq!(
            check_imports([http], false).unwrap().capabilities,
            [Capability::Net]
        );
    }

    #[test]
    fn check_imports_names_what_other_packs_must_offer() {
        let imports = [TYPES_IMPORT, "acme:words/shout@0.1.0", "acme:words/count"];
        let packs = vec![imports[1], imports[2]];
        assert_eq!(
            check_imports(imports, false),
            Ok(Needs {
                packs,
                ..Needs::default()
            })
        );
        // Strict mode, where no pack offers another anything.
        assert_eq!(
            check_imports(imports, true),
            Err(ImportProblem::Forbidden(imports[1]))
        );
        // Not an interface a component can export.
        for name in ["shout", "acme/words", "acme:words", "wasix:"] {
            assert_eq!(
                check_imports([name], false),
                Err(ImportProblem::Forbidden(name))
            );
        }
    }

    #[test]
    fn check_imports_names_the_capabilities_needed() {
        assert_eq!(
            check_imports(
                [
                    TYPES_IMPORT,
                    "gooey:host/environment@0.1.0",
                    "wasi:cli/stdout@0.2.12",
                    "gooey:host/environment@0.1.0",
                ],
                false
            ),
            Ok(Needs {
                capabilities: vec![Capability::Env],
                ..Needs::default()
            })
        );
        // The player's own imports are not a pack's to have.
        for name in [
            "gooey:host/packs@0.1.0",
            "gooey:host/process@0.1.0",
            "gooey:host/environment@0.2.0",
        ] {
            assert_eq!(
                check_imports(["gooey:host/environment@0.1.0", name], false),
                Err(ImportProblem::Forbidden(name))
            );
        }
    }

    #[test]
    fn classify_maps_each_failure() {
        let e = wasmtime::Error::new;
        assert_eq!(classify(&e(Trap::OutOfFuel), false), Failure::OutOfFuel);
        assert_eq!(classify(&e(Trap::OutOfFuel), true), Failure::OutOfFuel);
        assert_eq!(classify(&e(Trap::Interrupt), false), Failure::TimedOut);
        assert_eq!(
            classify(&e(Trap::HostcallFuelExhausted), true),
            Failure::HostcallFuel
        );
        assert_eq!(
            classify(&e(Trap::UnreachableCodeReached), true),
            Failure::OutOfMemory
        );
        assert_eq!(
            classify(
                &wasmtime::Error::msg("resource limit exceeded: instance count too high at 2"),
                false
            ),
            Failure::OutOfMemory
        );
        assert_eq!(
            classify(&wasmtime::Error::new(I32Exit(3)), false),
            Failure::Exit(3)
        );
        assert_eq!(
            classify(&e(Trap::UnreachableCodeReached), false),
            Failure::Trapped(Trap::UnreachableCodeReached.to_string())
        );
        assert_eq!(
            classify(&wasmtime::Error::msg("invalid utf-8"), false),
            Failure::Trapped("invalid utf-8".into())
        );

        let limits = PackLimits::default();
        let after = |stderr: Option<&str>| Aftermath {
            refused_memory: false,
            refused_table: false,
            stderr: stderr.map(str::to_owned),
        };
        let trapped = call_failure(
            &e(Trap::UnreachableCodeReached),
            &after(Some("panic: x")),
            &limits,
        );
        assert!(
            matches!(&trapped, CallFailure::Trapped(m)
                if *m == format!("{}; stderr: panic: x", Trap::UnreachableCodeReached)),
            "{trapped:?}"
        );
        assert!(matches!(
            call_failure(&e(Trap::HostcallFuelExhausted), &after(None), &limits),
            CallFailure::ResultTooLarge(m)
                if m == "the pack returned more than 4194304 bytes; a result may be at most 1048576"
        ));
        assert!(matches!(
            call_failure(&wasmtime::Error::new(I32Exit(3)), &after(Some("bye")), &limits),
            CallFailure::Trapped(m) if m == "exited with code 3"
        ));
    }

    #[test]
    fn signature_rules_refuse_each_bad_entry() {
        let functions = ["Add", "Sum"].map(|name| FunctionInfo {
            name: name.into(),
            positions: Positions::VALUE,
        });
        let seen = [Signature {
            name: "Add".into(),
            parameters: vec![Kind::Int],
            returns: Kind::Int,
        }];
        let rule = |name, n| signature_rule(name, n, &functions, &seen);
        assert_eq!(rule("Sum", PARAMETERS), Ok(()));
        for (got, want) in [
            (rule("Mul", 1), "entry 2 names no function it describes"),
            (rule("", 1), "entry 2 names no function it describes"),
            (rule("Add", 1), "Add is listed twice"),
            (
                rule("Sum", PARAMETERS + 1),
                "Sum has 33 parameters; a function may have at most 32",
            ),
        ] {
            assert_eq!(got, Err(want.into()));
        }
    }

    #[test]
    fn describe_rules_refuse_each_bad_list() {
        let limits = PackLimits {
            functions: 2,
            name_bytes: 8,
            ..PackLimits::default()
        };
        assert_eq!(count_rule(0, &limits), Err("lists no function".into()));
        assert_eq!(count_rule(2, &limits), Ok(()));
        assert_eq!(
            count_rule(3, &limits),
            Err("lists 3 functions; a pack may list at most 2".into())
        );

        let seen: HashSet<&str> = ["Upper"].into();
        let rule = |name, positions| function_rule(name, positions, &seen, &limits);
        assert_eq!(rule("Lower", Positions::VALUE), Ok(()));
        assert_eq!(rule("_a9", Positions::EVENT), Ok(()));
        assert_eq!(
            rule("Truncated", Positions::VALUE),
            Err("a name is 9 bytes; a name may be at most 8".into())
        );
        for bad in ["", "9a", "a-b", "a.b", "é"] {
            assert_eq!(
                rule(bad, Positions::VALUE),
                Err(format!("{bad} is not a markup function name"))
            );
        }
        assert_eq!(
            rule("Upper", Positions::VALUE),
            Err("Upper is listed twice".into())
        );
        assert_eq!(
            rule("Lower", Positions::empty()),
            Err("Lower has no position".into())
        );
    }

    #[test]
    fn messages_are_cut_at_a_char_boundary() {
        let long = "é".repeat(1000);
        assert_eq!(long.len(), 2000);
        let got = cut(&long, 1024);
        assert!(got.ends_with('…'), "{got}");
        let kept = got.strip_suffix('…').unwrap();
        assert!(kept.len() <= 1024);
        assert_eq!(kept, "é".repeat(512));
        let odd = cut(&long, 1023);
        assert_eq!(odd.strip_suffix('…').unwrap(), "é".repeat(511));
        assert_eq!(cut("short", 1024), "short");
        assert_eq!(cut(&"a".repeat(1024), 1024), "a".repeat(1024));
    }

    #[test]
    fn digests_and_sources_are_checked_before_any_read() {
        assert!(is_digest(&format!("sha256:{}", "0a".repeat(32))));
        for bad in [
            "sha256:ABC".to_owned(),
            format!("sha256:{}", "A".repeat(64)),
            format!("sha256:{}", "0".repeat(63)),
            format!("sha512:{}", "0".repeat(64)),
        ] {
            assert!(!is_digest(&bad), "{bad}");
        }
        for good in ["p.wasm", "a/p.wasm", "a/b/p.wasm"] {
            assert!(is_relative_source(good), "{good}");
        }
        for bad in ["", "/p.wasm", "a//p.wasm", "./p.wasm", "a/../p.wasm", "a/"] {
            assert!(!is_relative_source(bad), "{bad}");
        }
    }

    #[test]
    fn the_stderr_sink_keeps_its_limit_and_never_closes() {
        let mut sink = StderrSink::new(8);
        sink.write(Bytes::from_static(b"\n  \npanic: boom\n"))
            .unwrap();
        sink.write(Bytes::from_static(b"more")).unwrap();
        assert_eq!(sink.check_write().unwrap(), STDERR_WRITE);
        assert_eq!(sink.first_line().as_deref(), Some("pani"));
        sink.clear();
        assert_eq!(sink.first_line(), None);
        sink.write(Bytes::from_static(b"x\r\n")).unwrap();
        assert_eq!(sink.first_line().as_deref(), Some("x"));
    }
}
