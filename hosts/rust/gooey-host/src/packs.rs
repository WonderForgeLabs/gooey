//! `gooey:host/packs` (`hosts/wit/packs.wit`): the WASM packages a document
//! declares in `<Gooey.Packages>`. The host reads, checks, limits and runs
//! each pack in a store of its own; the player only names them
//! (`docs/specs/2026-12-21-gooey-packs-wasm.md` §7).
//!
//! The limits, the policy and the import check are final. Loading,
//! checking and calling are plan Task 4's: until it lands, `load` refuses
//! every pack and `check` and `call` find none loaded.

use std::path::PathBuf;
use std::time::Duration;

use crate::player::gooey::host::packs::{
    ArgShape, CallFailure, FunctionInfo, Host, LoadError, Value,
};

/// The pack world's bindings. `with` maps `gooey:pack/types` to the
/// player's copy, so one `Value` type serves both sides: the player's
/// arguments reach the pack's export with no conversion.
#[expect(dead_code, reason = "plan Task 4 instantiates the pack world")]
mod pack {
    wasmtime::component::bindgen!({
        path: "../../wit",
        world: "gooey:pack/pack@0.1.0",
        with: { "gooey:pack/types": crate::player::gooey::pack::types },
    });
}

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
    /// Total wall time one pack may spend in starts, describes, checks
    /// and calls in a run (Ruling 6).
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
}

impl Default for PackLimits {
    fn default() -> Self {
        PackLimits {
            call_fuel: 100_000_000,
            start_fuel: 100_000_000,
            call_deadline: Duration::from_secs(2),
            call_time: Duration::from_secs(10),
            memory_bytes: 64 << 20,
            instances: 64,
            memories: 8,
            tables: 16,
            table_elements: 1 << 20,
            component_bytes: 32 << 20,
            packages: 16,
            functions: 256,
            name_bytes: 64,
            result_bytes: 1 << 20,
            message_bytes: 1024,
            random_bytes: 4096,
            stderr_bytes: 4096,
            failures: 3,
        }
    }
}

/// Milestone 1's v0 grant (Ruling 4): WASM packs with the runtime
/// imports only, or none. Milestone 2's grants are OPA decisions, not
/// fields here.
#[derive(Clone, Debug)]
pub struct PackPolicy {
    /// `false` refuses every load with `load-error::refused`.
    pub wasm: bool,
    pub limits: PackLimits,
}

impl Default for PackPolicy {
    fn default() -> Self {
        PackPolicy {
            wasm: true,
            limits: PackLimits::default(),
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

/// Checks a component's imports, in import order, against what a pack
/// may import (spec §7.2 step 9). A name passes when it is
/// [`TYPES_IMPORT`] exactly, or a [`RUNTIME_IMPORTS`] entry followed by
/// `@0.2.` and digits. The first that does not is the answer: a
/// `gooey:pack/…` import at another version is
/// [`ImportProblem::OtherContract`], anything else
/// [`ImportProblem::Forbidden`].
pub fn check_imports<'a>(imports: impl IntoIterator<Item = &'a str>) -> Option<ImportProblem<'a>> {
    for name in imports {
        if name == TYPES_IMPORT || is_runtime_import(name) {
            continue;
        }
        if let Some((_, version)) = name
            .strip_prefix("gooey:pack/")
            .and_then(|rest| rest.split_once('@'))
            && version != "0.1.0"
        {
            return Some(ImportProblem::OtherContract(version));
        }
        return Some(ImportProblem::Forbidden(name));
    }
    None
}

fn is_runtime_import(name: &str) -> bool {
    RUNTIME_IMPORTS.iter().any(|r| {
        name.strip_prefix(r)
            .and_then(|v| v.strip_prefix("@0.2."))
            .is_some_and(|patch| !patch.is_empty() && patch.bytes().all(|b| b.is_ascii_digit()))
    })
}

/// The host's packs: the state `gooey:host/packs` needs.
pub struct PackHost {
    /// The host directory that is the player's `/`.
    #[expect(dead_code, reason = "plan Task 4 resolves each Source against it")]
    root: PathBuf,
    #[expect(dead_code, reason = "plan Task 4 applies it")]
    policy: PackPolicy,
}

impl PackHost {
    /// `root` is the host directory that is the player's `/`.
    pub fn new(root: PathBuf, policy: PackPolicy) -> wasmtime::Result<PackHost> {
        Ok(PackHost { root, policy })
    }
}

impl Host for PackHost {
    fn load(
        &mut self,
        _id: String,
        _source: String,
        _digest: String,
    ) -> Result<Vec<FunctionInfo>, LoadError> {
        Err(LoadError::Refused("not built (plan Task 4)".into()))
    }

    fn check(
        &mut self,
        id: String,
        _name: String,
        _args: Vec<ArgShape>,
    ) -> Result<(), CallFailure> {
        Err(CallFailure::NotLoaded(id))
    }

    fn call(&mut self, id: String, _name: String, _args: Vec<Value>) -> Result<Value, CallFailure> {
        Err(CallFailure::NotLoaded(id))
    }
}
