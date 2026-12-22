//! Packs on a Gooey server (`docs/specs/2026-12-22-gooey-pack-registry.md`):
//! the `gooey://<host>[:<port>]/<name>` form of a pack's `Source`, the
//! digest-keyed cache, the anonymous fetch of a blob, and `gooey pull`.
//! The pack load (`hosts/rust/gooey-host/src/packs.rs`) reads the cache
//! and fetches on a miss when [`PackPolicy::remote`] holds.
//!
//! The function bodies are plan Task 3's
//! (`docs/plans/2026-12-22-gooey-pack-registry.md`); this build declares
//! the surface only, and each function panics.

use std::fmt;
use std::path::{Path, PathBuf};

use crate::packs::PackPolicy;
use crate::player::gooey::host::packs::LoadError;

/// The media types of a pack's layer, in the order `gooey pull` names
/// them.
pub const PACK_MEDIA_TYPES: [&str; 2] = ["application/vnd.gooey.pack.v1+wasm", "application/wasm"];

/// The largest manifest `gooey pull` reads.
pub const MANIFEST_BYTES: usize = 4 << 20;

/// The most redirects one fetch follows, each on the `Source`'s own
/// origin.
pub const REDIRECTS: usize = 5;

/// A parsed `gooey://<host>[:<port>]/<name>` source.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct SourceUrl {
    /// A DNS name or an IP address; an IPv6 host without its brackets.
    pub host: String,
    pub port: Option<u16>,
    /// The OCI repository name.
    pub name: String,
}

impl SourceUrl {
    /// The source as a `gooey://` URL, or `None` when it is not of that
    /// form (the packs spec's §6.2 reasons).
    pub fn parse(_source: &str) -> Option<SourceUrl> {
        unimplemented!("plan Task 3")
    }

    /// `host[:port]`, an IPv6 host in brackets.
    pub fn registry(&self) -> String {
        unimplemented!("plan Task 3")
    }

    /// `gooey://<registry>/<name>`.
    pub fn source(&self) -> String {
        unimplemented!("plan Task 3")
    }
}

/// What `gooey pull` names after the repository.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum PullRef {
    /// `:<tag>`.
    Tag(String),
    /// `@sha256:<hex>`, the whole digest.
    Digest(String),
}

/// `gooey pull`'s argument, `gooey://<host>[:<port>]/<name>:<tag>` or
/// `…/<name>@sha256:<hex>`, or `None` when it is neither.
pub fn parse_pull(_arg: &str) -> Option<(SourceUrl, PullRef)> {
    unimplemented!("plan Task 3")
}

/// Whether `host` is `localhost`, in `127.0.0.0/8`, or `::1`.
pub fn is_loopback(_host: &str) -> bool {
    unimplemented!("plan Task 3")
}

/// Whether `url` may be fetched over http: a loopback host, or one that
/// `insecure` lists. An entry is `host` or `host:port` as
/// [`SourceUrl::registry`] writes it, an IPv6 host in brackets (`[::1]`,
/// `[::1]:7`); an entry with no port matches any port.
pub fn allows_http(_url: &SourceUrl, _insecure: &[String]) -> bool {
    unimplemented!("plan Task 3")
}

/// The entries of a `GOOEY_INSECURE_REGISTRIES` value, comma-separated.
pub fn insecure_from_env(_value: Option<&str>) -> Vec<String> {
    unimplemented!("plan Task 3")
}

/// `dirs::cache_dir()` joined with `gooey/packs`, or `None` when the OS
/// gives no user cache directory.
pub fn default_cache_dir() -> Option<PathBuf> {
    unimplemented!("plan Task 3")
}

/// `policy.cache_dir`, or [`default_cache_dir`] when it is `None`.
pub fn cache_root(_policy: &PackPolicy) -> Option<PathBuf> {
    unimplemented!("plan Task 3")
}

/// The cache file of `digest`: `<root>/sha256/<hex>`.
pub fn cache_entry(_root: &Path, _digest: &str) -> PathBuf {
    unimplemented!("plan Task 3")
}

/// What `gooey pull` fetched.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Pulled {
    /// `gooey://<registry>/<name>`, with no tag or digest.
    pub source: String,
    /// The pack layer's digest.
    pub digest: String,
}

/// The line to paste into a document's `<Package>`.
impl fmt::Display for Pulled {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "Source=\"{}\" Digest=\"{}\"", self.source, self.digest)
    }
}

/// The fetches of one host, on a current-thread tokio runtime of their
/// own.
pub struct Remote {
    #[expect(dead_code, reason = "plan Task 3's fetch and pull run on it")]
    runtime: tokio::runtime::Runtime,
}

impl Remote {
    /// Builds the runtime.
    pub fn new() -> std::io::Result<Remote> {
        unimplemented!("plan Task 3")
    }

    /// Fetches the blob `digest` of `url` into the cache at `cache`, and
    /// returns its entry. `source` is the `Source` as written, for the
    /// messages.
    pub fn fetch(
        &self,
        _policy: &PackPolicy,
        _url: &SourceUrl,
        _source: &str,
        _digest: &str,
        _cache: &Path,
    ) -> Result<PathBuf, LoadError> {
        unimplemented!("plan Task 3")
    }

    /// `gooey pull <arg>`: reads the manifest, fetches its one pack layer
    /// into the cache, and returns what to paste; the error is the
    /// message `gooey` prints after `gooey: `.
    pub fn pull(&self, _policy: &PackPolicy, _arg: &str) -> Result<Pulled, String> {
        unimplemented!("plan Task 3")
    }
}
