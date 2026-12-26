//! Packs on a Gooey server (`docs/specs/2026-12-22-gooey-pack-registry.md`):
//! the `gooey://<host>[:<port>]/<name>` form of a pack's `Source`, the
//! digest-keyed cache, the anonymous fetch of a blob, and `gooey pull`.
//! The pack load (`hosts/rust/gooey-host/src/packs.rs`) reads the cache
//! and fetches on a miss when [`PackPolicy::remote`] holds.
//!
//! Every request goes through one transport (`Wire`). It sends no user's
//! credentials, refuses any request or redirect off the `Source`'s own
//! origin, turns a 401 or 403 into an error before `oci-client` can answer
//! the challenge, and removes `Docker-Content-Digest` from blob responses,
//! so the host's own sha256 of the bytes decides. A [`PublicRegistry`]
//! gets two exceptions: the token it gives any guest, and a blob redirect
//! to its one download host. A fetch writes a part
//! file of its own and renames it to the cache entry only after the
//! digest matched.

use std::error::Error as StdError;
use std::fmt;
use std::future::Future;
use std::io::Write as _;
use std::net::{Ipv4Addr, Ipv6Addr};
use std::path::{Path, PathBuf};
use std::pin::Pin;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex, PoisonError};
use std::task::{Context, Poll};
use std::time::Duration;

use bytes::Bytes;
use futures_util::StreamExt as _;
use http_body::{Body as HttpBody, Frame, SizeHint};
use oci_client::client::{ClientConfig, ClientProtocol};
use oci_client::errors::{DigestError, OciDistributionError};
use oci_client::secrets::RegistryAuth;
use oci_client::transport::{self, BoxError, EffectiveUrl, NoRedirect};
use oci_client::{Client, Reference};
use rustls_platform_verifier::BuilderVerifierExt as _;
use sha2::{Digest as _, Sha256};

use crate::packs::{PackPolicy, Place, read_pack, sha256};
use crate::player::gooey::host::packs::{DigestMismatch, LoadError};

/// The media types of a pack's layer, in the order `gooey pull` names
/// them.
pub const PACK_MEDIA_TYPES: [&str; 2] = ["application/vnd.gooey.pack.v1+wasm", "application/wasm"];

/// The largest manifest `gooey pull` reads.
pub const MANIFEST_BYTES: usize = 4 << 20;

/// The most redirects one fetch follows, each on the `Source`'s own
/// origin or to a [`PublicRegistry`]'s download host.
pub const REDIRECTS: usize = 5;

/// The largest answer to a guest's token request that is read.
pub const TOKEN_BYTES: usize = 64 << 10;

const SCHEME: &str = "gooey://";
/// The longest a fetch waits, after its work ends, for its connection
/// tasks to close their sockets.
const DRAIN: Duration = Duration::from_millis(500);
const OCI_MANIFEST: &str = "application/vnd.oci.image.manifest.v1+json";
const OCI_INDEX: &str = "application/vnd.oci.image.index.v1+json";
const DOCKER_LIST: &str = "application/vnd.docker.distribution.manifest.list.v2+json";
const DIGEST_HEADER: &str = "docker-content-digest";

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
    pub fn parse(source: &str) -> Option<SourceUrl> {
        check_source(source).ok()
    }

    /// `host[:port]`, an IPv6 host in brackets.
    pub fn registry(&self) -> String {
        match self.port {
            Some(port) => format!("{}:{port}", self.bracketed_host()),
            None => self.bracketed_host(),
        }
    }

    /// `gooey://<registry>/<name>`.
    pub fn source(&self) -> String {
        format!("{SCHEME}{}/{}", self.registry(), self.name)
    }

    fn bracketed_host(&self) -> String {
        if self.host.contains(':') {
            format!("[{}]", self.host)
        } else {
            self.host.clone()
        }
    }
}

/// The packs spec's §6.2 check of a `gooey://` source: the source, or the
/// first reason that applies, worded as markup words it.
pub(crate) fn check_source(source: &str) -> Result<SourceUrl, String> {
    let rest = source
        .strip_prefix(SCHEME)
        .ok_or_else(|| format!("it does not start with {SCHEME}"))?;
    let (authority, path) = rest.split_once('/').unwrap_or((rest, ""));
    if rest.contains(['?', '#']) || authority.contains('@') {
        return Err("it takes no user, query or fragment".into());
    }
    let bad_host = |h: &str| {
        format!(
            "host {} is not a lowercase DNS name or an IP address",
            quoted(h)
        )
    };
    let (host, port) = if let Some(inner) = authority.strip_prefix('[') {
        let Some((addr, after)) = inner.split_once(']') else {
            return Err(bad_host(authority));
        };
        let port = if after.is_empty() {
            None
        } else {
            match after.strip_prefix(':') {
                Some(p) => Some(p),
                None => return Err(bad_host(authority)),
            }
        };
        if addr.parse::<Ipv6Addr>().is_err() {
            return Err(bad_host(&format!("[{addr}]")));
        }
        (addr, port)
    } else {
        let (host, port) = match authority.split_once(':') {
            Some((h, p)) => (h, Some(p)),
            None => (authority, None),
        };
        if !is_dns_name(host) {
            return Err(bad_host(host));
        }
        (host, port)
    };
    let port = match port {
        None => None,
        Some(p) => Some(
            parse_port(p)
                .ok_or_else(|| format!("port {} is not a number from 1 to 65535", quoted(p)))?,
        ),
    };
    if path.contains(['@', ':']) {
        return Err("it takes no tag or digest; the Digest attribute pins the pack".into());
    }
    if !is_repository(path) {
        return Err(format!(
            "repository {} is not lowercase segments of letters and digits joined by \"/\", \
             with \".\", \"_\" or \"-\" inside a segment",
            quoted(path)
        ));
    }
    if path.len() > 255 || path.split('/').count() > 16 {
        return Err(format!(
            "repository {} is longer than 255 bytes or 16 segments",
            quoted(path)
        ));
    }
    Ok(SourceUrl {
        host: host.to_string(),
        port,
        name: path.to_string(),
    })
}

/// `s` in double quotes, as markup's `%q` writes a reason: `"` and `\`
/// escaped, an ASCII control or DEL as `\a` to `\v` or `\xNN`, any other
/// control or whitespace character but the space as `\uNNNN` or
/// `\UNNNNNNNN`, and every other character as it is. That equals Go's
/// `strconv.Quote` for ASCII, printable Unicode, and control and space
/// characters (`quoted_writes_what_go_writes`). It differs for the other
/// characters Go does not print, such as format (U+00AD), private-use
/// and unassigned ones: Go escapes them, and this writes them as they are.
fn quoted(s: &str) -> String {
    let mut out = String::from("\"");
    for c in s.chars() {
        let code = c as u32;
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\x07' => out.push_str("\\a"),
            '\x08' => out.push_str("\\b"),
            '\x0c' => out.push_str("\\f"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            '\x0b' => out.push_str("\\v"),
            ' ' => out.push(' '),
            _ if code < 0x20 || code == 0x7f => out.push_str(&format!("\\x{code:02x}")),
            _ if (c.is_control() || c.is_whitespace()) && code < 0x10000 => {
                out.push_str(&format!("\\u{code:04x}"))
            }
            _ if c.is_control() || c.is_whitespace() => out.push_str(&format!("\\U{code:08x}")),
            _ => out.push(c),
        }
    }
    out.push('"');
    out
}

/// Labels `[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?` joined by `.`, at most
/// 253 bytes. A name whose last label a URL parser reads as an IPv4
/// number (all digits, or `0x` and hex digits) must be a canonical dotted
/// quad (Rulings 6 to 8).
fn is_dns_name(host: &str) -> bool {
    let edge = |c: u8| c.is_ascii_lowercase() || c.is_ascii_digit();
    let label = |l: &str| {
        let b = l.as_bytes();
        (1..=63).contains(&b.len())
            && edge(b[0])
            && edge(b[b.len() - 1])
            && b.iter().all(|&c| edge(c) || c == b'-')
    };
    if host.len() > 253 || !host.split('.').all(label) {
        return false;
    }
    let last = host.rsplit('.').next().unwrap_or("");
    let numeric = last.bytes().all(|c| c.is_ascii_digit())
        || last
            .strip_prefix("0x")
            .is_some_and(|hex| hex.bytes().all(|c| c.is_ascii_hexdigit()));
    !numeric || is_dotted_quad(host)
}

/// Four labels, each `0` or 1 to 255 with no leading zero.
fn is_dotted_quad(host: &str) -> bool {
    let parts: Vec<&str> = host.split('.').collect();
    parts.len() == 4
        && parts.iter().all(|p| {
            (1..=3).contains(&p.len())
                && (*p == "0" || !p.starts_with('0'))
                && p.bytes().all(|c| c.is_ascii_digit())
                && p.parse::<u16>().is_ok_and(|n| n <= 255)
        })
}

/// `[1-9][0-9]{0,4}` up to 65535.
fn parse_port(p: &str) -> Option<u16> {
    if (1..=5).contains(&p.len()) && !p.starts_with('0') && p.bytes().all(|c| c.is_ascii_digit()) {
        p.parse().ok()
    } else {
        None
    }
}

/// `^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`.
fn is_repository(path: &str) -> bool {
    let alnum = |c: char| c.is_ascii_lowercase() || c.is_ascii_digit();
    path.split('/').all(|segment| {
        segment
            .split(['.', '_', '-'])
            .all(|part| !part.is_empty() && part.chars().all(alnum))
    })
}

/// What `gooey pull` names after the repository.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum PullRef {
    /// `:<tag>`.
    Tag(String),
    /// `@sha256:<hex>`, the whole digest.
    Digest(String),
}

impl fmt::Display for PullRef {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            PullRef::Tag(t) | PullRef::Digest(t) => f.write_str(t),
        }
    }
}

/// `gooey pull`'s argument, `gooey://<host>[:<port>]/<name>:<tag>` or
/// `…/<name>@sha256:<hex>`, or `None` when it is neither.
pub fn parse_pull(arg: &str) -> Option<(SourceUrl, PullRef)> {
    let rest = arg.strip_prefix(SCHEME)?;
    let (authority, path) = rest.split_once('/')?;
    let (name, at) = match path.split_once('@') {
        Some((name, digest)) => {
            if !is_sha256(digest) {
                return None;
            }
            (name, PullRef::Digest(digest.to_string()))
        }
        None => {
            let (name, tag) = path.rsplit_once(':')?;
            if !is_tag(tag) {
                return None;
            }
            (name, PullRef::Tag(tag.to_string()))
        }
    };
    let url = SourceUrl::parse(&format!("{SCHEME}{authority}/{name}"))?;
    Some((url, at))
}

/// `[A-Za-z0-9_][A-Za-z0-9._-]{0,127}`.
fn is_tag(tag: &str) -> bool {
    let b = tag.as_bytes();
    (1..=128).contains(&b.len())
        && (b[0].is_ascii_alphanumeric() || b[0] == b'_')
        && b.iter()
            .all(|&c| c.is_ascii_alphanumeric() || matches!(c, b'.' | b'_' | b'-'))
}

/// `sha256:` and 64 lowercase hex digits.
fn is_sha256(d: &str) -> bool {
    d.strip_prefix("sha256:").is_some_and(|hex| {
        hex.len() == 64 && hex.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
    })
}

/// Whether `host` is `localhost`, in `127.0.0.0/8`, or `::1`, as the
/// spec writes them: `::ffff:127.0.0.1` and `0:0:0:0:0:0:0:1` are not.
pub fn is_loopback(host: &str) -> bool {
    host == "localhost"
        || host == "::1"
        || (is_dotted_quad(host) && host.parse::<Ipv4Addr>().is_ok_and(|a| a.octets()[0] == 127))
}

/// Whether `url` may be fetched over http: a loopback host, or one that
/// `insecure` lists. An entry is `host` or `host:port` as
/// [`SourceUrl::registry`] writes it, an IPv6 host in brackets (`[::1]`,
/// `[::1]:7`); an entry with no port matches any port. An IPv6 entry
/// matches by address, so `[fe80::1]` matches `[FE80:0::1]`.
pub fn allows_http(url: &SourceUrl, insecure: &[String]) -> bool {
    is_loopback(&url.host) || insecure.iter().any(|entry| lists(entry, url))
}

/// Whether the insecure-registries entry `entry` names `url`'s host, and
/// its port when the entry has one.
fn lists(entry: &str, url: &SourceUrl) -> bool {
    let (host, port) = match entry.strip_prefix('[') {
        Some(inner) => match inner.split_once(']') {
            Some((addr, "")) => (addr, None),
            Some((addr, after)) => match after.strip_prefix(':') {
                Some(port) => (addr, Some(port)),
                None => return false,
            },
            None => return false,
        },
        None => match entry.split_once(':') {
            Some((host, port)) => (host, Some(port)),
            None => (entry, None),
        },
    };
    let same_host = if entry.starts_with('[') {
        match (host.parse::<Ipv6Addr>(), url.host.parse::<Ipv6Addr>()) {
            (Ok(a), Ok(b)) => a == b,
            _ => false,
        }
    } else {
        host == url.host
    };
    same_host && port.is_none_or(|p| url.port.map(|n| n.to_string()).as_deref() == Some(p))
}

/// The entries of a `GOOEY_INSECURE_REGISTRIES` value, comma-separated.
pub fn insecure_from_env(value: Option<&str>) -> Vec<String> {
    value
        .unwrap_or("")
        .split(',')
        .map(|entry| entry.trim().to_ascii_lowercase())
        .filter(|entry| !entry.is_empty())
        .collect()
}

/// `dirs::cache_dir()` joined with `gooey/packs`, or `None` when the OS
/// gives no user cache directory.
pub fn default_cache_dir() -> Option<PathBuf> {
    dirs::cache_dir().map(|dir| dir.join("gooey").join("packs"))
}

/// The directory gooey keeps packs' compiled code in between runs, beside
/// [`default_cache_dir`]: `gooey/compiled` under the user's cache
/// directory. It is the user's own, as that one is, and may be deleted.
pub fn default_compiled_dir() -> Option<PathBuf> {
    dirs::cache_dir().map(|dir| dir.join("gooey").join("compiled"))
}

/// `policy.cache_dir`, or [`default_cache_dir`] when it is `None`.
pub fn cache_root(policy: &PackPolicy) -> Option<PathBuf> {
    policy.cache_dir.clone().or_else(default_cache_dir)
}

/// The cache file of `digest`: `<root>/sha256/<hex>`.
pub fn cache_entry(root: &Path, digest: &str) -> PathBuf {
    let hex = digest.strip_prefix("sha256:").unwrap_or(digest);
    root.join("sha256").join(hex)
}

/// The cache file of `digest` as the cache read's messages name it:
/// `sha256/<hex>`, below the cache root.
pub(crate) fn cache_entry_name(digest: &str) -> String {
    format!(
        "sha256/{}",
        digest.strip_prefix("sha256:").unwrap_or(digest)
    )
}

/// The cache-escape row: `<source>: cannot read the pack cache: it leads
/// outside the cache root`, when the cache's `sha256` directory resolves
/// outside `root` (a symlink out). A root or directory that does not
/// exist yet is inside: the fetch creates it.
pub(crate) fn cache_escape(root: &Path, source: &str) -> Option<String> {
    let canonical = root.canonicalize().ok()?;
    let real = root.join("sha256").canonicalize().ok()?;
    (!real.starts_with(&canonical))
        .then(|| format!("{source}: cannot read the pack cache: it leads outside the cache root"))
}

/// Removes the cache entry of `digest` under `root`, through
/// [`CacheDir`]; a missing directory or entry is nothing to remove.
pub(crate) fn remove_entry(root: &Path, digest: &str) {
    if let Ok(dir) = CacheDir::open(&root.join("sha256")) {
        let _ = dir.remove(digest.strip_prefix("sha256:").unwrap_or(digest));
    }
}

/// The cache's `sha256` directory, opened once. On unix it is opened with
/// `O_DIRECTORY | O_NOFOLLOW`, and every write and removal in it goes
/// through that handle (`openat`, `renameat`, `unlinkat`), so a symlink
/// swapped in for the directory after [`cache_escape`] cannot redirect
/// them. std has no `*at` family on Windows, so there the operations take
/// paths and [`cache_escape`] is the guard.
pub(crate) struct CacheDir {
    path: PathBuf,
    #[cfg(unix)]
    fd: std::os::fd::OwnedFd,
}

#[cfg(unix)]
impl CacheDir {
    pub(crate) fn open(path: &Path) -> std::io::Result<CacheDir> {
        use std::os::fd::FromRawFd;
        use std::os::unix::ffi::OsStrExt;
        let c = std::ffi::CString::new(path.as_os_str().as_bytes())?;
        let flags = libc::O_RDONLY | libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC;
        // SAFETY: `c` is a NUL-terminated path that outlives the call.
        let fd = unsafe { libc::open(c.as_ptr(), flags) };
        if fd < 0 {
            return Err(std::io::Error::last_os_error());
        }
        Ok(CacheDir {
            path: path.to_path_buf(),
            // SAFETY: `fd` was just opened and nothing else owns it.
            fd: unsafe { std::os::fd::OwnedFd::from_raw_fd(fd) },
        })
    }

    fn name(name: &str) -> std::io::Result<std::ffi::CString> {
        Ok(std::ffi::CString::new(name)?)
    }

    fn raw(&self) -> std::os::fd::RawFd {
        use std::os::fd::AsRawFd;
        self.fd.as_raw_fd()
    }

    /// A new file `name` in the directory, opened for writing; an
    /// existing one, or a symlink there, is an error.
    fn create_new(&self, name: &str) -> std::io::Result<std::fs::File> {
        use std::os::fd::FromRawFd;
        let c = Self::name(name)?;
        let flags =
            libc::O_WRONLY | libc::O_CREAT | libc::O_EXCL | libc::O_NOFOLLOW | libc::O_CLOEXEC;
        // SAFETY: the directory handle is open and `c` outlives the call.
        let fd = unsafe { libc::openat(self.raw(), c.as_ptr(), flags, 0o644 as libc::c_uint) };
        if fd < 0 {
            return Err(std::io::Error::last_os_error());
        }
        // SAFETY: `fd` was just opened and nothing else owns it.
        Ok(unsafe { std::fs::File::from_raw_fd(fd) })
    }

    fn rename(&self, from: &str, to: &str) -> std::io::Result<()> {
        let (from, to) = (Self::name(from)?, Self::name(to)?);
        // SAFETY: the directory handle is open and both names outlive the call.
        let r = unsafe { libc::renameat(self.raw(), from.as_ptr(), self.raw(), to.as_ptr()) };
        if r < 0 {
            return Err(std::io::Error::last_os_error());
        }
        Ok(())
    }

    fn remove(&self, name: &str) -> std::io::Result<()> {
        let c = Self::name(name)?;
        // SAFETY: the directory handle is open and `c` outlives the call.
        if unsafe { libc::unlinkat(self.raw(), c.as_ptr(), 0) } < 0 {
            return Err(std::io::Error::last_os_error());
        }
        Ok(())
    }
}

#[cfg(not(unix))]
impl CacheDir {
    pub(crate) fn open(path: &Path) -> std::io::Result<CacheDir> {
        if !std::fs::metadata(path)?.is_dir() {
            return Err(std::io::Error::other(format!(
                "{} is not a directory",
                path.display()
            )));
        }
        Ok(CacheDir {
            path: path.to_path_buf(),
        })
    }

    fn create_new(&self, name: &str) -> std::io::Result<std::fs::File> {
        std::fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .open(self.path.join(name))
    }

    fn rename(&self, from: &str, to: &str) -> std::io::Result<()> {
        std::fs::rename(self.path.join(from), self.path.join(to))
    }

    fn remove(&self, name: &str) -> std::io::Result<()> {
        std::fs::remove_file(self.path.join(name))
    }
}

impl CacheDir {
    /// The path of `name` in the directory, for reads and messages.
    fn join(&self, name: &str) -> PathBuf {
        self.path.join(name)
    }
}

/// Where a fetch runs the test hooks registered for its cache root.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum Stage {
    /// It holds the directory handle and has written nothing.
    Opened,
    /// It created its part file.
    Created,
    /// It renamed the part file to the entry.
    Kept,
}

#[cfg(test)]
fn hook(cache: &Path, stage: Stage) {
    for (root, at, hook) in tests::HOOKS.lock().unwrap().iter() {
        if root == cache && *at == stage {
            hook();
        }
    }
}

#[cfg(not(test))]
fn hook(_: &Path, _: Stage) {}

/// The rewrite row (Ruling 4): `oci-client` sends a `docker.io` host's
/// requests to `index.docker.io`, so a reference whose resolved registry
/// is not the source's own is refused before any request.
pub(crate) fn rewrite_error(
    source: &str,
    url: &SourceUrl,
    reference: &Reference,
) -> Option<String> {
    let registry = url.registry();
    let resolved = reference.resolve_registry();
    (resolved != registry).then(|| {
        format!(
            "{source}: {registry} is not a Gooey server's address; gooey://{registry} is sent to \
             {resolved}"
        )
    })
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
    /// Taken by `Drop`, which shuts it down without waiting.
    runtime: Option<tokio::runtime::Runtime>,
}

impl Drop for Remote {
    fn drop(&mut self) {
        if let Some(runtime) = self.runtime.take() {
            runtime.shutdown_background();
        }
    }
}

impl Remote {
    /// Builds the runtime. The process's default rustls provider is left
    /// as it is: each fetch's client gets its own (`tls_config`).
    pub fn new() -> std::io::Result<Remote> {
        let runtime = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()?;
        Ok(Remote {
            runtime: Some(runtime),
        })
    }

    /// Fetches the blob `digest` of `url` into the cache at `cache`, and
    /// returns its entry. `source` is the `Source` as written, for the
    /// messages.
    pub fn fetch(
        &self,
        policy: &PackPolicy,
        url: &SourceUrl,
        source: &str,
        digest: &str,
        cache: &Path,
    ) -> Result<PathBuf, LoadError> {
        let reference = Reference::with_digest(url.registry(), url.name.clone(), digest.into());
        if let Some(m) = rewrite_error(source, url, &reference) {
            return Err(LoadError::Invalid(m));
        }
        let time = policy.limits.fetch_time;
        self.run(time, async {
            let session = Session::new(policy, url, &reference, false)
                .map_err(|e| LoadError::Invalid(format!("{source}: cannot start a fetch: {e}")))?;
            session
                .fetch_blob(policy, source, digest, cache, UNREACHED)
                .await
        })
        .unwrap_or_else(|| {
            Err(LoadError::Invalid(format!(
                "{source}: the fetch took more than {time:?}"
            )))
        })
    }

    /// `gooey pull <arg>`: reads the manifest, fetches its one pack layer
    /// into the cache, and returns what to paste; the error is the
    /// message `gooey` prints after `gooey: `.
    pub fn pull(&self, policy: &PackPolicy, arg: &str) -> Result<Pulled, String> {
        let Some((url, at)) = parse_pull(arg) else {
            return Err(format!(
                "{arg} is not gooey://<host>[:<port>]/<name>:<tag> or \
                 gooey://<host>[:<port>]/<name>@sha256:<hex>"
            ));
        };
        let reference = match &at {
            PullRef::Tag(t) => Reference::with_tag(url.registry(), url.name.clone(), t.clone()),
            PullRef::Digest(d) => {
                Reference::with_digest(url.registry(), url.name.clone(), d.clone())
            }
        };
        if let Some(m) = rewrite_error(arg, &url, &reference) {
            return Err(m);
        }
        let Some(cache) = cache_root(policy) else {
            return Err(format!(
                "{arg}: there is no user cache directory to keep packs in"
            ));
        };
        if let Some(m) = cache_escape(&cache, arg) {
            return Err(m);
        }
        let time = policy.limits.fetch_time;
        self.run(time, async {
            // By digest, oci-client checks the manifest against the
            // reference only; by tag, against the server's header.
            let keep_digest = matches!(at, PullRef::Tag(_));
            let session = Session::new(policy, &url, &reference, keep_digest)
                .map_err(|e| format!("{arg}: cannot start a fetch: {e}"))?;
            let digest = session.pack_layer(arg, &at).await?;
            session
                .fetch_blob(policy, arg, &digest, &cache, "")
                .await
                .map_err(|e| pull_text(arg, e))?;
            Ok(Pulled {
                source: url.source(),
                digest,
            })
        })
        .unwrap_or_else(|| Err(format!("{arg}: the fetch took more than {time:?}")))
    }

    /// Runs `work` within `time` on a thread of its own, so a caller
    /// inside a tokio runtime does not nest one; `None` past `time`.
    fn run<T: Send>(&self, time: Duration, work: impl Future<Output = T> + Send) -> Option<T> {
        let runtime = self.runtime.as_ref()?;
        std::thread::scope(|s| {
            s.spawn(|| {
                runtime.block_on(async {
                    let out = tokio::time::timeout(time, work).await.ok();
                    // The work and its client are dropped; run their
                    // connection tasks to their end, so no socket stays
                    // open between fetches.
                    let end = tokio::time::Instant::now() + DRAIN;
                    let metrics = tokio::runtime::Handle::current().metrics();
                    while metrics.num_alive_tasks() > 0 && tokio::time::Instant::now() < end {
                        tokio::time::sleep(Duration::from_millis(1)).await;
                    }
                    out
                })
            })
            .join()
        })
        .unwrap_or_else(|panic| std::panic::resume_unwind(panic))
    }
}

/// The text of a load error, for `gooey pull`.
fn pull_text(arg: &str, e: LoadError) -> String {
    match e {
        LoadError::Refused(m) | LoadError::NotFound(m) | LoadError::Invalid(m) => m,
        LoadError::DigestMismatch(DigestMismatch { declared, actual }) => {
            format!("{arg} has digest {actual}; the manifest says {declared}")
        }
        LoadError::ForbiddenImport(m) | LoadError::Trapped(m) => format!("{arg}: {m}"),
    }
}

/// A registry that anyone may read, but not with one plain request: it
/// answers 401 until the client sends the token it gives any guest, and
/// it redirects a blob request to another host.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct PublicRegistry {
    /// `host` or `host:port`, as [`SourceUrl::registry`] writes them; one
    /// without a port means the scheme's own. Every fetch and pull fails
    /// when either field of any entry is not of this form.
    pub registry: String,
    /// The one other `host` or `host:port` its blob requests may be
    /// redirected to, over the registry's own scheme.
    pub downloads: String,
}

impl PublicRegistry {
    /// GitHub's container registry.
    pub fn github() -> PublicRegistry {
        PublicRegistry {
            registry: "ghcr.io".into(),
            downloads: "pkg-containers.githubusercontent.com".into(),
        }
    }
}

/// The realm and the service of a `WWW-Authenticate: Bearer` challenge.
/// `None` for another scheme, no realm, or a parameter that is not
/// `name="value"`; the values registries send hold no `"`.
fn bearer_challenge(header: &str) -> Option<(String, Option<String>)> {
    let (scheme, mut rest) = header.trim().split_once(' ')?;
    if !scheme.eq_ignore_ascii_case("bearer") {
        return None;
    }
    let (mut realm, mut service) = (None, None);
    loop {
        rest = rest.trim_start_matches([' ', ',']);
        if rest.is_empty() {
            return Some((realm?, service));
        }
        let (name, after) = rest.split_once("=\"")?;
        let (value, after) = after.split_once('"')?;
        match name.trim().to_ascii_lowercase().as_str() {
            "realm" => realm = Some(value.to_string()),
            "service" => service = Some(value.to_string()),
            _ => {}
        }
        rest = after;
    }
}

/// The origin a fetch may reach: its scheme, and the source's host and
/// port.
#[derive(Debug)]
pub(crate) struct Origin {
    scheme: &'static str,
    /// `https://<resolved registry>/`, whose host every request names.
    base: Option<reqwest::Url>,
    port: u16,
    registry: String,
}

impl Origin {
    /// The origin of `url`, whose reference resolves to `resolved`, over
    /// http when `http` holds.
    pub(crate) fn new(url: &SourceUrl, resolved: &str, http: bool) -> Origin {
        Origin {
            scheme: if http { "http" } else { "https" },
            base: reqwest::Url::parse(&format!("https://{resolved}/")).ok(),
            port: url.port.unwrap_or(if http { 80 } else { 443 }),
            registry: url.registry(),
        }
    }

    /// The same scheme, host and port, a default port filled in.
    pub(crate) fn holds(&self, target: &reqwest::Url) -> bool {
        target.scheme() == self.scheme
            && self
                .base
                .as_ref()
                .is_some_and(|base| base.host().is_some() && target.host() == base.host())
            && target.port_or_known_default() == Some(self.port)
    }

    /// Whether `other` is this origin.
    fn is(&self, other: &Origin) -> bool {
        let host = |o: &Origin| {
            o.base
                .as_ref()
                .and_then(|b| b.host_str().map(str::to_owned))
        };
        self.scheme == other.scheme
            && self.port == other.port
            && host(self).is_some()
            && host(self) == host(other)
    }
}

impl fmt::Display for Origin {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}://{}", self.scheme, self.registry)
    }
}

/// Why the transport refused a request or a response.
#[derive(Clone, Debug)]
enum Fault {
    /// A 401 or 403, a token request of `oci-client`'s (`NoRedirect`), or a
    /// request off the origin, which only a token request makes.
    Credentials,
    /// A status that is not success.
    Status(u16),
    /// A redirect off the origin, to this URL.
    Redirected(String),
    /// A redirect whose `Location` carries a user name or a password.
    RedirectCredentials,
    TooManyRedirects,
    /// A manifest whose `Content-Length` is over [`MANIFEST_BYTES`].
    ManifestTooLarge,
    /// A public registry's answer to a guest's token request that is not
    /// success, not a 401 and not a 403.
    GuestStatus(u16),
    /// One over [`TOKEN_BYTES`].
    GuestTokenTooLarge,
    /// One that holds no token.
    GuestToken,
    /// A connect, TLS or other request error: its text and its sources.
    Reach(String),
}

impl fmt::Display for Fault {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Fault::Credentials => f.write_str("the server asks for credentials"),
            Fault::Status(code) => write!(f, "the server answered {code}"),
            Fault::Redirected(url) => write!(f, "the server redirected to {url}"),
            Fault::RedirectCredentials => {
                f.write_str("the server redirected to a URL with credentials")
            }
            Fault::TooManyRedirects => f.write_str("too many redirects"),
            Fault::ManifestTooLarge => f.write_str("the manifest is too large"),
            Fault::GuestStatus(code) => {
                write!(f, "the server answered a guest's token request {code}")
            }
            Fault::GuestTokenTooLarge => f.write_str("the guest token's answer is too large"),
            Fault::GuestToken => f.write_str("the server gave no guest token"),
            Fault::Reach(e) => f.write_str(e),
        }
    }
}

impl StdError for Fault {}

/// `e` and its sources, joined by `: `.
fn chain(e: &(dyn StdError + 'static)) -> String {
    let mut text = e.to_string();
    let mut next = e.source();
    while let Some(cause) = next {
        text.push_str(": ");
        text.push_str(&cause.to_string());
        next = cause.source();
    }
    text
}

/// The first `T` in `e`'s chain, looking inside each `io::Error` too:
/// its `source` skips the error it wraps.
fn find<'a, T: StdError + 'static>(e: &'a (dyn StdError + 'static)) -> Option<&'a T> {
    let mut next = Some(e);
    while let Some(cause) = next {
        if let Some(t) = cause.downcast_ref::<T>() {
            return Some(t);
        }
        let inner = cause
            .downcast_ref::<std::io::Error>()
            .and_then(std::io::Error::get_ref);
        if let Some(t) = inner.and_then(|i| find::<T>(i as &(dyn StdError + 'static))) {
            return Some(t);
        }
        next = cause.source();
    }
    None
}

/// Ends a page's error when its package's server does not answer: what to
/// do. A `gooey pull` reads no page, so its error leaves this out.
const UNREACHED: &str = ". Check that its server is running, or put the package's file beside \
                         the page and name that file in Source";

/// `404 Not Found`, or the code alone when it has no known reason.
fn status_text(code: u16) -> String {
    let reason = http::StatusCode::from_u16(code)
        .ok()
        .and_then(|s| s.canonical_reason());
    match reason {
        Some(reason) => format!("{code} {reason}"),
        None => code.to_string(),
    }
}

/// The load error of a transport fault; `what` is the digest or tag
/// requested.
fn fault_error(fault: &Fault, source: &str, route: &Route, what: &str) -> LoadError {
    let origin = &route.origin;
    let downloads = match &route.downloads {
        Some(to) => format!(", and for a pack's bytes to {to}"),
        None => String::new(),
    };
    match fault {
        Fault::Credentials => LoadError::Refused(format!(
            "{source}: the server asks for credentials; gooey sends none"
        )),
        Fault::Status(code) => LoadError::Invalid(format!(
            "{source}: the server answered {} for {what}",
            status_text(*code)
        )),
        Fault::Redirected(url) => LoadError::Refused(format!(
            "{source}: the server redirected to {url}; gooey follows a redirect only to {origin}, \
             the Source's own origin{downloads}"
        )),
        Fault::RedirectCredentials => LoadError::Refused(format!(
            "{source}: the server redirected to a URL with credentials; gooey sends none"
        )),
        Fault::TooManyRedirects => LoadError::Invalid(format!(
            "{source}: the server redirected more than {REDIRECTS} times"
        )),
        Fault::ManifestTooLarge => LoadError::Invalid(format!(
            "{source}: the manifest is more than {MANIFEST_BYTES} bytes"
        )),
        Fault::GuestStatus(code) => LoadError::Invalid(format!(
            "{source}: the server answered {} to a guest's token request",
            status_text(*code)
        )),
        Fault::GuestTokenTooLarge => LoadError::Invalid(format!(
            "{source}: the server's answer to a guest's token request is more than {TOKEN_BYTES} \
             bytes"
        )),
        Fault::GuestToken => LoadError::Invalid(format!(
            "{source}: the server answered a guest's token request without a token"
        )),
        Fault::Reach(e) => {
            LoadError::Invalid(format!("{source}: cannot reach {}: {e}", origin.registry))
        }
    }
}

/// Where one fetch or pull may go.
#[derive(Debug)]
struct Route {
    origin: Origin,
    /// Where a [`PublicRegistry`] may redirect a blob request to; `None`
    /// for every other registry, which also gets no guest token.
    downloads: Option<Origin>,
    /// The repository's name.
    name: String,
    /// `/v2/<name>/blobs/`: the start of a blob request's path.
    blobs: String,
}

impl Route {
    /// The error names a [`PublicRegistry`] field that is not a host.
    fn new(
        policy: &PackPolicy,
        url: &SourceUrl,
        resolved: &str,
        http: bool,
    ) -> Result<Route, String> {
        let origin = Origin::new(url, resolved, http);
        let of = |field: &str, host: &str| {
            SourceUrl::parse(&format!("{SCHEME}{host}/{}", url.name))
                // A path in `host` would read as part of the name.
                .filter(|to| to.registry() == host)
                .map(|to| Origin::new(&to, &to.registry(), http))
                .ok_or_else(|| {
                    format!("the {field} of a public registry is {host:?}, not host or host:port")
                })
        };
        let mut downloads = None;
        for public in &policy.public_registries {
            let (registry, to) = (
                of("registry", &public.registry)?,
                of("downloads", &public.downloads)?,
            );
            if downloads.is_none() && registry.is(&origin) {
                downloads = Some(to);
            }
        }
        Ok(Route {
            origin,
            downloads,
            name: url.name.clone(),
            blobs: format!("/v2/{}/blobs/", url.name),
        })
    }

    /// Whether a redirect of the request for `first` may go to `to`.
    fn follows(&self, first: Option<&reqwest::Url>, to: &reqwest::Url) -> bool {
        self.origin.holds(to)
            || (first.is_some_and(|u| u.path().starts_with(&self.blobs))
                && self.downloads.as_ref().is_some_and(|d| d.holds(to)))
    }

    /// The guest token request that a public registry's 401 asks for:
    /// `None` for another registry, no usable challenge, or a realm off
    /// the origin. The scope is this fetch's own, not the challenge's.
    fn token_url(&self, headers: &http::HeaderMap) -> Option<reqwest::Url> {
        self.downloads.as_ref()?;
        let header = headers.get(http::header::WWW_AUTHENTICATE)?.to_str().ok()?;
        let (realm, service) = bearer_challenge(header)?;
        let mut url = reqwest::Url::parse(&realm).ok()?;
        if !self.origin.holds(&url) || !url.username().is_empty() || url.password().is_some() {
            return None;
        }
        {
            let mut query = url.query_pairs_mut();
            if let Some(service) = &service {
                query.append_pair("service", service);
            }
            query.append_pair("scope", &format!("repository:{}:pull", self.name));
        }
        Some(url)
    }
}

/// What every request of one fetch or pull goes through.
struct Wire {
    http: reqwest::Client,
    route: Arc<Route>,
    /// The `Authorization` a public registry's guest token makes, once one
    /// was asked for. reqwest drops it on a redirect to another host.
    guest: Mutex<Option<http::HeaderValue>>,
    /// Keep a manifest response's `Docker-Content-Digest` (a pull by tag).
    keep_manifest_digest: bool,
    /// Set when a blob response's body ended.
    ended: Arc<AtomicBool>,
}

impl Wire {
    /// Sends `request` with the guest token, if there is one.
    async fn execute(&self, mut request: reqwest::Request) -> Result<reqwest::Response, Fault> {
        let guest = self
            .guest
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .clone();
        if let Some(token) = guest {
            request
                .headers_mut()
                .insert(http::header::AUTHORIZATION, token);
        }
        self.http
            .execute(request)
            .await
            .map_err(|e| match find::<Fault>(&e) {
                Some(fault) => fault.clone(),
                None => Fault::Reach(chain(&e.without_url())),
            })
    }

    /// Asks `url` for the token a public registry gives any guest.
    async fn guest_token(&self, url: reqwest::Url) -> Result<http::HeaderValue, Fault> {
        let mut response = self
            .execute(reqwest::Request::new(reqwest::Method::GET, url))
            .await?;
        let status = response.status();
        // A registry refuses the token itself for a private package.
        if matches!(status.as_u16(), 401 | 403) {
            return Err(Fault::Credentials);
        }
        if !status.is_success() {
            return Err(Fault::GuestStatus(status.as_u16()));
        }
        let mut body = Vec::new();
        while let Some(chunk) = response
            .chunk()
            .await
            .map_err(|e| Fault::Reach(chain(&e.without_url())))?
        {
            if body.len() + chunk.len() > TOKEN_BYTES {
                return Err(Fault::GuestTokenTooLarge);
            }
            body.extend_from_slice(&chunk);
        }
        let answer: serde_json::Value =
            serde_json::from_slice(&body).map_err(|_| Fault::GuestToken)?;
        let token = ["token", "access_token"]
            .iter()
            .find_map(|key| answer.get(key)?.as_str())
            .filter(|t| !t.is_empty())
            .ok_or(Fault::GuestToken)?;
        let mut header = http::HeaderValue::from_str(&format!("Bearer {token}"))
            .map_err(|_| Fault::GuestToken)?;
        header.set_sensitive(true);
        Ok(header)
    }

    async fn send(&self, request: transport::Request) -> Result<transport::Response, BoxError> {
        if request.extensions().get::<NoRedirect>().is_some() {
            return Err(Fault::Credentials.into());
        }
        let blob = request.uri().path().starts_with(&self.route.blobs);
        let request = reqwest::Request::try_from(request).map_err(|e| Fault::Reach(chain(&e)))?;
        if !self.route.origin.holds(request.url()) {
            return Err(Fault::Credentials.into());
        }
        let again = request.try_clone();
        let mut response = self.execute(request).await?;
        // One token for one fetch or pull: a 401 to a request that carried
        // it stands.
        let asked = self
            .guest
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .is_some();
        if response.status() == http::StatusCode::UNAUTHORIZED
            && !asked
            && let Some(url) = self.route.token_url(response.headers())
            && let Some(again) = again
        {
            // Its connection closes before the next one opens.
            drop(response);
            let token = self.guest_token(url).await?;
            *self.guest.lock().unwrap_or_else(PoisonError::into_inner) = Some(token);
            response = self.execute(again).await?;
        }
        let status = response.status();
        if matches!(status.as_u16(), 401 | 403) {
            return Err(Fault::Credentials.into());
        }
        if !status.is_success() {
            return Err(Fault::Status(status.as_u16()).into());
        }
        let effective = http::Uri::try_from(response.url().as_str()).ok();
        let mut response = http::Response::from(response);
        let mut response = if blob {
            response.headers_mut().remove(DIGEST_HEADER);
            let ended = self.ended.clone();
            response.map(|body| transport::Body::wrap(Marked { body, ended }))
        } else {
            let length = response
                .headers()
                .get(http::header::CONTENT_LENGTH)
                .and_then(|v| v.to_str().ok())
                .and_then(|v| v.parse::<u64>().ok());
            if length.is_some_and(|n| n > MANIFEST_BYTES as u64) {
                return Err(Fault::ManifestTooLarge.into());
            }
            if !self.keep_manifest_digest {
                response.headers_mut().remove(DIGEST_HEADER);
            }
            response.map(|body| {
                transport::Body::wrap(http_body_util::Limited::new(body, MANIFEST_BYTES))
            })
        };
        if let Some(uri) = effective {
            response.extensions_mut().insert(EffectiveUrl(uri));
        }
        Ok(response)
    }
}

/// A blob body that marks when it ended.
struct Marked {
    body: reqwest::Body,
    ended: Arc<AtomicBool>,
}

impl HttpBody for Marked {
    type Data = Bytes;
    type Error = reqwest::Error;

    fn poll_frame(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
    ) -> Poll<Option<Result<Frame<Bytes>, reqwest::Error>>> {
        let frame = Pin::new(&mut self.body).poll_frame(cx);
        if let Poll::Ready(None) = frame {
            self.ended.store(true, Ordering::SeqCst);
        }
        frame
    }

    fn is_end_stream(&self) -> bool {
        let end = self.body.is_end_stream();
        if end {
            self.ended.store(true, Ordering::SeqCst);
        }
        end
    }

    fn size_hint(&self) -> SizeHint {
        self.body.size_hint()
    }
}

/// One fetch's or pull's client.
struct Session {
    client: Client,
    reference: Reference,
    route: Arc<Route>,
    ended: Arc<AtomicBool>,
}

/// The TLS configuration of one fetch's client: rustls on its own `ring`
/// provider, never the process's default one, which stays as the
/// embedder set it, and the platform's certificate verifier, as reqwest
/// would build it.
pub(crate) fn tls_config() -> Result<rustls::ClientConfig, rustls::Error> {
    #[expect(
        deprecated,
        reason = "ring keeps aws-lc-rs out of the graph (the registry plan's TLS call); \
                  rustls 0.23.48 deprecates it for lacking post-quantum key exchange"
    )]
    let provider = rustls::crypto::ring::default_provider();
    let mut config = rustls::ClientConfig::builder_with_provider(Arc::new(provider))
        .with_safe_default_protocol_versions()?
        .with_platform_verifier()?
        .with_no_client_auth();
    config.alpn_protocols = vec![b"http/1.1".to_vec()];
    Ok(config)
}

impl Session {
    fn new(
        policy: &PackPolicy,
        url: &SourceUrl,
        reference: &Reference,
        keep_manifest_digest: bool,
    ) -> Result<Session, Box<dyn StdError + Send + Sync>> {
        let http = allows_http(url, &policy.insecure_registries);
        let route = Arc::new(Route::new(policy, url, reference.resolve_registry(), http)?);
        let hops = route.clone();
        let client = reqwest::Client::builder()
            .tls_backend_preconfigured(tls_config()?)
            .no_proxy()
            .connect_timeout(policy.limits.fetch_connect)
            // No idle connection outlives the response that used it.
            .pool_max_idle_per_host(0)
            .redirect(reqwest::redirect::Policy::custom(move |attempt| {
                let to = attempt.url();
                if !to.username().is_empty() || to.password().is_some() {
                    // The Location is not kept: its credentials stay out
                    // of every message.
                    attempt.error(Fault::RedirectCredentials)
                } else if !hops.follows(attempt.previous().first(), to) {
                    let to = attempt.url().to_string();
                    attempt.error(Fault::Redirected(to))
                } else if attempt.previous().len() > REDIRECTS {
                    attempt.error(Fault::TooManyRedirects)
                } else {
                    attempt.follow()
                }
            }))
            .build()?;
        let ended = Arc::new(AtomicBool::new(false));
        let wire = Arc::new(Wire {
            http: client,
            route: route.clone(),
            guest: Mutex::new(None),
            keep_manifest_digest,
            ended: ended.clone(),
        });
        let transport = tower::service_fn(move |request: transport::Request| {
            let wire = wire.clone();
            async move { wire.send(request).await }
        });
        let protocol = if http {
            ClientProtocol::HttpsExcept(vec![url.registry()])
        } else {
            ClientProtocol::Https
        };
        let config = ClientConfig {
            protocol,
            ..Default::default()
        };
        Ok(Session {
            client: Client::new_with_transport(config, transport),
            reference: reference.clone(),
            route,
            ended,
        })
    }

    /// Streams the blob `digest` into a part file under `cache`, hashing
    /// and counting as it arrives, and renames it to the entry once the
    /// digest matched.
    async fn fetch_blob(
        &self,
        policy: &PackPolicy,
        source: &str,
        digest: &str,
        cache: &Path,
        unreached: &str,
    ) -> Result<PathBuf, LoadError> {
        let limit = policy.limits.component_bytes;
        // A digest as `&str`, never a manifest's descriptor, so no `urls`
        // alternate is tried.
        let mut stream = self
            .client
            .pull_blob_stream(&self.reference, digest)
            .await
            .map_err(|e| self.blob_error(&e, source, digest, unreached))?;
        if let Some(n) = stream.content_length.filter(|&n| n > limit) {
            return Err(LoadError::Invalid(format!(
                "{source} is {n} bytes; a pack may be at most {limit}"
            )));
        }
        let cannot_write = |e: std::io::Error| {
            LoadError::Invalid(format!("{source}: cannot write the pack cache: {e}"))
        };
        let entry = cache_entry(cache, digest);
        std::fs::create_dir_all(cache.join("sha256")).map_err(cannot_write)?;
        if let Some(m) = cache_escape(cache, source) {
            return Err(LoadError::Invalid(m));
        }
        let dir = CacheDir::open(&cache.join("sha256")).map_err(cannot_write)?;
        hook(cache, Stage::Opened);
        let mut part = Part::new(&dir, digest);
        // A gooey with this process's id that was killed during a fetch, or
        // one in another container on the same cache, can have the name.
        let mut file = loop {
            match dir.create_new(&part.name) {
                Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => {
                    // It is another's, so it is not removed.
                    part.kept = true;
                    part = Part::new(&dir, digest);
                }
                made => break made.map_err(cannot_write)?,
            }
        };
        hook(cache, Stage::Created);

        let mut hasher = Sha256::new();
        let mut count: u64 = 0;
        while let Some(chunk) = stream.next().await {
            match chunk {
                Ok(bytes) => {
                    count += bytes.len() as u64;
                    if count > limit {
                        return Err(LoadError::Invalid(format!(
                            "{source} is more than {limit} bytes; a pack may be at most {limit}"
                        )));
                    }
                    hasher.update(&bytes);
                    file.write_all(&bytes).map_err(cannot_write)?;
                }
                // oci-client's own check, after the body ended: the
                // host's sha256 below decides.
                Err(_) if self.ended.load(Ordering::SeqCst) => break,
                Err(e) => {
                    return Err(LoadError::Invalid(format!(
                        "{source}: the download broke off: {}",
                        chain(&e)
                    )));
                }
            }
        }
        let actual = hex_digest(hasher);
        if actual != digest {
            return Err(LoadError::DigestMismatch(DigestMismatch {
                declared: digest.to_string(),
                actual,
            }));
        }
        file.flush().map_err(cannot_write)?;
        drop(file);
        settle(CacheDir::rename, &mut part, cache, source, digest, limit)?;
        hook(cache, Stage::Kept);
        Ok(entry)
    }

    /// The load error of a blob request; `unreached` ends one whose server
    /// does not answer.
    fn blob_error(
        &self,
        e: &OciDistributionError,
        source: &str,
        digest: &str,
        unreached: &str,
    ) -> LoadError {
        let fault = find::<Fault>(e)
            .cloned()
            .unwrap_or_else(|| Fault::Reach(chain(e)));
        match (&fault, fault_error(&fault, source, &self.route, digest)) {
            (Fault::Reach(_), LoadError::Invalid(m)) => LoadError::Invalid(m + unreached),
            (_, error) => error,
        }
    }

    /// Reads the manifest and returns its one pack layer's digest.
    async fn pack_layer(&self, arg: &str, at: &PullRef) -> Result<String, String> {
        let accepted = [OCI_MANIFEST, OCI_INDEX];
        let (body, _) = self
            .client
            .pull_manifest_raw(&self.reference, &RegistryAuth::Anonymous, &accepted)
            .await
            .map_err(|e| self.manifest_error(&e, arg, at))?;
        let not_parsed = |e: serde_json::Error| format!("{arg}: the manifest does not parse: {e}");
        let value: serde_json::Value = serde_json::from_slice(&body).map_err(not_parsed)?;
        let media = value.get("mediaType").and_then(|m| m.as_str());
        if matches!(media, Some(OCI_INDEX | DOCKER_LIST)) || value.get("manifests").is_some() {
            return Err(format!(
                "{arg}: the manifest is an image index; gooey pull takes a manifest with one pack \
                 layer"
            ));
        }
        let manifest: oci_client::manifest::OciImageManifest =
            serde_json::from_slice(&body).map_err(not_parsed)?;
        let packs: Vec<_> = manifest
            .layers
            .iter()
            .filter(|l| PACK_MEDIA_TYPES.contains(&l.media_type.as_str()))
            .collect();
        let layer = match packs.as_slice() {
            [layer] => layer,
            [] => {
                let types: Vec<&str> = manifest
                    .layers
                    .iter()
                    .map(|l| l.media_type.as_str())
                    .collect();
                let types = if types.is_empty() {
                    "none".to_string()
                } else {
                    types.join(", ")
                };
                return Err(format!(
                    "{arg}: the manifest has no layer of type {} or {}; its layers are: {types}",
                    PACK_MEDIA_TYPES[0], PACK_MEDIA_TYPES[1]
                ));
            }
            many => {
                return Err(format!(
                    "{arg}: the manifest has {} pack layers; gooey pull takes one",
                    many.len()
                ));
            }
        };
        if !is_sha256(&layer.digest) {
            return Err(format!(
                "{arg}: the pack layer's digest {} is not sha256: and 64 lowercase hex digits",
                layer.digest
            ));
        }
        Ok(layer.digest.clone())
    }

    fn manifest_error(&self, e: &OciDistributionError, arg: &str, at: &PullRef) -> String {
        if let Some(fault) = find::<Fault>(e) {
            return pull_text(arg, fault_error(fault, arg, &self.route, &at.to_string()));
        }
        if find::<http_body_util::LengthLimitError>(e).is_some() {
            return pull_text(
                arg,
                fault_error(&Fault::ManifestTooLarge, arg, &self.route, ""),
            );
        }
        match find::<DigestError>(e) {
            Some(DigestError::VerificationError { expected, actual }) => {
                format!("{arg}: the manifest has digest {actual}; the reference says {expected}")
            }
            Some(other) => {
                format!(
                    "{arg}: the server's Docker-Content-Digest for {at} does not parse: {other}"
                )
            }
            None => match e {
                OciDistributionError::RequestError(_) | OciDistributionError::TransportError(_) => {
                    format!("{arg}: the download broke off: {}", chain(e))
                }
                _ => format!("{arg}: {}", chain(e)),
            },
        }
    }
}

/// Moves the part file to the entry of `digest` with `rename`, in the
/// part's directory. When that fails (on Windows, another process holding
/// the entry open), the entry stands if it reads back with `digest`; else
/// it is the cache-write row.
fn settle(
    rename: impl FnOnce(&CacheDir, &str, &str) -> std::io::Result<()>,
    part: &mut Part<'_>,
    cache: &Path,
    source: &str,
    digest: &str,
    limit: u64,
) -> Result<(), LoadError> {
    let hex = digest.strip_prefix("sha256:").unwrap_or(digest);
    match rename(part.dir, &part.name, hex) {
        Ok(()) => {
            part.kept = true;
            Ok(())
        }
        Err(e) => match read_pack(
            cache,
            &part.dir.join(hex),
            Place::Cache(&cache_entry_name(digest)),
            limit,
        ) {
            Ok(bytes) if sha256(&bytes) == digest => Ok(()),
            _ => Err(LoadError::Invalid(format!(
                "{source}: cannot write the pack cache: {e}"
            ))),
        },
    }
}

/// `sha256:` and the hex of `hasher`'s digest.
fn hex_digest(hasher: Sha256) -> String {
    let mut out = String::from("sha256:");
    for b in hasher.finalize() {
        out.push_str(&format!("{b:02x}"));
    }
    out
}

/// A fetch's part file, `.<hex>.<pid>.<n>.part` in the cache's `sha256`
/// directory, removed through that directory's handle when dropped
/// unless kept.
struct Part<'a> {
    dir: &'a CacheDir,
    name: String,
    /// Set once the file was renamed to the entry, or when it is another's.
    kept: bool,
}

/// The number that this process gives its next part file.
static NEXT_PART: AtomicU64 = AtomicU64::new(0);

impl<'a> Part<'a> {
    fn new(dir: &'a CacheDir, digest: &str) -> Part<'a> {
        let n = NEXT_PART.fetch_add(1, Ordering::Relaxed);
        let hex = digest.strip_prefix("sha256:").unwrap_or(digest);
        Part {
            dir,
            name: format!(".{hex}.{}.{n}.part", std::process::id()),
            kept: false,
        }
    }
}

impl Drop for Part<'_> {
    fn drop(&mut self) {
        if !self.kept {
            let _ = self.dir.remove(&self.name);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A server on loopback that answers one request with `body`, and
    /// its port.
    #[cfg(unix)]
    fn serve_once(body: Vec<u8>) -> u16 {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        std::thread::spawn(move || {
            let (mut stream, _) = listener.accept().unwrap();
            let mut head = Vec::new();
            let mut byte = [0u8; 1];
            while !head.ends_with(b"\r\n\r\n") && stream.read(&mut byte).unwrap_or(0) == 1 {
                head.push(byte[0]);
            }
            let _ = write!(
                stream,
                "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                body.len()
            );
            let _ = stream.write_all(&body);
        });
        port
    }

    type Hook = Box<dyn Fn() + Send>;

    /// The hooks a fetch runs, by cache root and [`Stage`].
    pub(super) static HOOKS: Mutex<Vec<(PathBuf, Stage, Hook)>> = Mutex::new(Vec::new());

    /// `markup/testdata/gooey-sources.json`: each source and its reason.
    fn cases() -> Vec<(String, String)> {
        let text = include_str!("../../../../markup/testdata/gooey-sources.json");
        let cases: Vec<serde_json::Value> = serde_json::from_str(text).unwrap();
        cases
            .iter()
            .map(|c| {
                (
                    c["source"].as_str().unwrap().to_string(),
                    c["reason"].as_str().unwrap().to_string(),
                )
            })
            .collect()
    }

    #[test]
    fn source_urls_agree_with_markup() {
        let cases = cases();
        assert!(
            !cases.is_empty(),
            "markup/testdata/gooey-sources.json has no cases"
        );
        for (source, reason) in cases {
            assert_eq!(
                SourceUrl::parse(&source).is_some(),
                reason.is_empty(),
                "{source}"
            );
            match check_source(&source) {
                Ok(url) => assert_eq!(
                    SourceUrl::parse(&url.source()),
                    Some(url.clone()),
                    "{source}"
                ),
                Err(got) => assert_eq!(got, reason, "{source}"),
            }
        }
    }

    /// Each `want` is what Go 1.27's `strconv.Quote` writes for `s`.
    #[test]
    fn quoted_writes_what_go_writes() {
        for (s, want) in [
            ("é", r#""é""#),
            ("日本", r#""日本""#),
            ("a\"b\\c", r#""a\"b\\c""#),
            ("a\x01b", r#""a\x01b""#),
            ("\t\x7f", r#""\t\x7f""#),
            ("\u{85}", r#""\u0085""#),
            ("\u{2028}", "\"\\u2028\""),
        ] {
            assert_eq!(quoted(s), want, "{s:?}");
        }
    }

    #[test]
    fn registry_brackets_an_ipv6_host() {
        let url = SourceUrl::parse("gooey://[::1]:5000/a").unwrap();
        assert_eq!(url.host, "::1");
        assert_eq!(url.registry(), "[::1]:5000");
        assert_eq!(url.source(), "gooey://[::1]:5000/a");
    }

    fn url(registry: &str) -> SourceUrl {
        SourceUrl::parse(&format!("gooey://{registry}/a")).unwrap()
    }

    #[test]
    fn allows_http_for_loopback_and_listed_hosts() {
        for host in ["localhost", "127.0.0.1", "127.9.9.9", "[::1]"] {
            assert!(allows_http(&url(host), &[]), "{host}");
        }
        for host in [
            "[::ffff:127.0.0.1]",
            "[0:0:0:0:0:0:0:1]",
            "10.0.0.1",
            "reg.lan",
        ] {
            assert!(!allows_http(&url(host), &[]), "{host}");
        }
        let listed = |entry: &str| allows_http(&url("reg.lan:5000"), &[entry.to_string()]);
        assert!(listed("reg.lan"));
        assert!(listed("reg.lan:5000"));
        assert!(!listed("reg.lan:5001"));
        assert!(allows_http(&url("[fe80::1]:7"), &["[fe80::1]".to_string()]));
    }

    #[test]
    fn an_insecure_entry_matches_an_ipv6_host_as_an_address() {
        let listed = |host: &str, entry: &str| allows_http(&url(host), &[entry.to_string()]);
        assert!(listed("[FE80::1]", "[fe80::1]"));
        assert!(listed("[FE80::1]:7", "[fe80::1]:7"));
        assert!(listed("[fe80::1]", "[FE80::1]"));
        assert!(listed("[fe80:0:0::1]", "[fe80::1]"));
        assert!(!listed("[FE80::1]:7", "[fe80::1]:8"));
        assert!(!listed("[FE80::2]", "[fe80::1]"));
        assert!(!listed("[FE80::1]", "fe80::1"));
        let env = insecure_from_env(Some("[FE80::1]"));
        assert!(allows_http(&url("[FE80::1]:5000"), &env));
    }

    #[test]
    fn a_remote_installs_no_process_wide_tls_provider() {
        let first = Remote::new().unwrap();
        let url = url("reg.lan");
        let reference = Reference::with_digest(url.registry(), url.name.clone(), sha256(b"x"));
        let policy = PackPolicy::default();
        assert!(Session::new(&policy, &url, &reference, false).is_ok());
        let second = Remote::new().unwrap();
        assert!(Session::new(&policy, &url, &reference, false).is_ok());
        drop((first, second));
        assert!(
            rustls::crypto::CryptoProvider::get_default().is_none(),
            "a Remote set the process's default rustls provider"
        );
    }

    #[test]
    fn insecure_from_env_parses_the_list() {
        assert_eq!(
            insecure_from_env(Some(" A.lan , b.lan:5000,,[::1]:7 ")),
            vec!["a.lan", "b.lan:5000", "[::1]:7"]
        );
        assert!(insecure_from_env(None).is_empty());
    }

    #[test]
    fn pull_references_parse() {
        assert_eq!(
            parse_pull("gooey://h/a:v1"),
            Some((url("h"), PullRef::Tag("v1".into())))
        );
        let digest = format!("sha256:{}", "a".repeat(64));
        assert_eq!(
            parse_pull(&format!("gooey://h:5/a/b@{digest}")),
            Some((
                SourceUrl {
                    host: "h".into(),
                    port: Some(5),
                    name: "a/b".into(),
                },
                PullRef::Digest(digest)
            ))
        );
        for bad in [
            "gooey://h/a".to_string(),
            "gooey://h/a:".to_string(),
            "gooey://h/a:-x".to_string(),
            format!("gooey://h/a@sha512:{}", "a".repeat(128)),
        ] {
            assert_eq!(parse_pull(&bad), None, "{bad}");
        }
    }

    fn holds(source: &str, target: &str) -> bool {
        let url = SourceUrl::parse(source).unwrap();
        let origin = Origin::new(&url, &url.registry(), allows_http(&url, &[]));
        origin.holds(&reqwest::Url::parse(target).unwrap())
    }

    #[test]
    fn same_origin_fills_default_ports() {
        assert!(holds("gooey://h:443/a", "https://h/x"));
        assert!(!holds("gooey://h/a", "https://h:8443/x"));
        assert!(holds("gooey://[::1]:5000/a", "http://[::1]:5000/x"));
        assert!(!holds("gooey://[::1]:5000/a", "https://[::1]:5000/x"));
    }

    #[test]
    fn a_public_registry_is_one_with_its_default_port() {
        let downloads = |source: &str| {
            let url = SourceUrl::parse(source).unwrap();
            Route::new(&PackPolicy::default(), &url, &url.registry(), false)
                .unwrap()
                .downloads
                .map(|to| to.to_string())
        };
        let to = Some("https://pkg-containers.githubusercontent.com".to_string());
        assert_eq!(downloads("gooey://ghcr.io/acme/fx"), to);
        assert_eq!(downloads("gooey://ghcr.io:443/acme/fx"), to);
        assert_eq!(downloads("gooey://ghcr.io:8443/acme/fx"), None);
        assert_eq!(downloads("gooey://packs.example/acme/fx"), None);
    }

    #[test]
    fn a_fault_is_found_inside_an_io_error() {
        let io = std::io::Error::other(BoxError::from(Fault::TooManyRedirects));
        let oci = OciDistributionError::TransportError(Box::new(io));
        assert!(matches!(find::<Fault>(&oci), Some(Fault::TooManyRedirects)));
    }

    /// A new empty directory, removed when dropped.
    struct Scratch(PathBuf);

    impl Scratch {
        fn new(name: &str) -> Scratch {
            let dir = std::env::temp_dir()
                .join(format!("gooey-host-remote-{name}-{}", std::process::id()));
            let _ = std::fs::remove_dir_all(&dir);
            std::fs::create_dir_all(dir.join("sha256")).unwrap();
            Scratch(dir)
        }
    }

    impl Drop for Scratch {
        fn drop(&mut self) {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }

    fn held_open(_: &CacheDir, _: &str, _: &str) -> std::io::Result<()> {
        Err(std::io::Error::other("the entry is held open"))
    }

    #[test]
    fn a_failed_rename_stands_on_an_entry_that_reads_back() {
        let cache = Scratch::new("settle-good");
        let digest = sha256(b"a pack");
        let entry = cache_entry(&cache.0, &digest);
        std::fs::write(&entry, b"a pack").unwrap();
        let dir = CacheDir::open(entry.parent().unwrap()).unwrap();
        let mut part = Part::new(&dir, &digest);
        let path = dir.join(&part.name);
        std::fs::write(&path, b"a pack").unwrap();

        let got = settle(held_open, &mut part, &cache.0, "s", &digest, 64);
        assert!(got.is_ok(), "{got:?}");
        drop(part);
        assert!(!path.exists(), "the part file is removed");
        assert_eq!(std::fs::read(&entry).unwrap(), b"a pack");
    }

    #[test]
    fn a_failed_rename_without_a_good_entry_is_the_cache_write_row() {
        let cache = Scratch::new("settle-bad");
        let digest = sha256(b"a pack");
        let entry = cache_entry(&cache.0, &digest);
        let dir = CacheDir::open(entry.parent().unwrap()).unwrap();
        for existing in [None, Some(&b"other bytes"[..])] {
            if let Some(bytes) = existing {
                std::fs::write(&entry, bytes).unwrap();
            }
            let mut part = Part::new(&dir, &digest);
            let path = dir.join(&part.name);
            std::fs::write(&path, b"a pack").unwrap();

            let got = settle(held_open, &mut part, &cache.0, "s", &digest, 64);
            assert_eq!(
                format!("{got:?}"),
                format!(
                    "{:?}",
                    Err::<(), _>(LoadError::Invalid(
                        "s: cannot write the pack cache: the entry is held open".into()
                    ))
                )
            );
            drop(part);
            assert!(!path.exists(), "the part file is removed");
        }
    }

    /// A gooey that was killed during a fetch leaves its part file, and one
    /// that starts later can have the same process id: in a container it is
    /// most often the same. The file does not stop its fetch.
    #[cfg(unix)]
    #[test]
    fn a_part_file_of_a_dead_gooey_is_no_obstacle() {
        let cache = Scratch::new("part-left");
        let digest = sha256(b"a pack");
        let hex = digest.trim_start_matches("sha256:");
        // The numbers that this process gives its part files next, with room
        // for the tests that run beside this one.
        let next = NEXT_PART.load(Ordering::Relaxed);
        for n in next..next + 64 {
            let left = format!(".{hex}.{}.{n}.part", std::process::id());
            std::fs::write(cache.0.join("sha256").join(left), b"a p").unwrap();
        }
        let port = serve_once(b"a pack".to_vec());
        let source = format!("gooey://127.0.0.1:{port}/a");
        let url = SourceUrl::parse(&source).unwrap();
        let policy = PackPolicy::default();
        let got = Remote::new()
            .unwrap()
            .fetch(&policy, &url, &source, &digest, &cache.0);
        assert_eq!(std::fs::read(got.expect("the fetch")).unwrap(), b"a pack");
    }

    /// The names in `dir`, sorted.
    #[cfg(unix)]
    fn names(dir: &Path) -> Vec<String> {
        let mut names: Vec<String> = std::fs::read_dir(dir)
            .unwrap()
            .map(|e| e.unwrap().file_name().to_string_lossy().into_owned())
            .collect();
        names.sort();
        names
    }

    /// A fetch whose cache's `sha256` directory is swapped, at `stage`,
    /// for a symlink to a directory outside the cache, which holds a
    /// garbage entry and, for [`Stage::Created`], a decoy with the part
    /// file's name. It serves `served` for the digest of `b"a pack"`, and
    /// returns the fetch's result, the names outside afterwards, and the
    /// names the directory the fetch opened holds.
    #[cfg(unix)]
    fn swapped_fetch(
        name: &str,
        stage: Stage,
        served: &[u8],
    ) -> (Result<PathBuf, LoadError>, Vec<String>, Vec<String>) {
        let digest = sha256(b"a pack");
        let hex = digest.trim_start_matches("sha256:").to_string();
        let port = serve_once(served.to_vec());
        let cache = Scratch::new(name);
        let outside = Scratch::new(&format!("{name}-outside"));
        std::fs::remove_dir(outside.0.join("sha256")).unwrap();
        std::fs::write(outside.0.join(&hex), b"garbage").unwrap();
        let (root, target) = (cache.0.clone(), outside.0.clone());
        HOOKS.lock().unwrap().push((
            cache.0.clone(),
            stage,
            Box::new(move || {
                std::fs::rename(root.join("sha256"), root.join("opened")).unwrap();
                std::os::unix::fs::symlink(&target, root.join("sha256")).unwrap();
                for part in names(&root.join("opened")) {
                    std::fs::write(target.join(part), b"decoy").unwrap();
                }
            }),
        ));

        let source = format!("gooey://127.0.0.1:{port}/acme/fx");
        let url = SourceUrl::parse(&source).unwrap();
        let policy = PackPolicy {
            remote: true,
            cache_dir: Some(cache.0.clone()),
            ..PackPolicy::default()
        };
        let got = Remote::new()
            .unwrap()
            .fetch(&policy, &url, &source, &digest, &cache.0);
        HOOKS.lock().unwrap().retain(|(root, ..)| *root != cache.0);
        assert_eq!(
            std::fs::read(outside.0.join(&hex)).unwrap(),
            b"garbage",
            "the entry outside was replaced"
        );
        (got, names(&outside.0), names(&cache.0.join("opened")))
    }

    #[cfg(unix)]
    #[test]
    fn a_directory_swapped_after_the_check_is_not_written() {
        let hex = sha256(b"a pack").trim_start_matches("sha256:").to_string();
        let (got, outside, opened) = swapped_fetch("swap-write", Stage::Opened, b"a pack");
        assert!(got.is_ok(), "{got:?}");
        assert_eq!(outside, vec![hex.clone()], "nothing written outside");
        assert_eq!(opened, vec![hex], "the entry is in the directory checked");
    }

    #[cfg(unix)]
    #[test]
    fn a_directory_swapped_after_the_check_has_nothing_removed() {
        let hex = sha256(b"a pack").trim_start_matches("sha256:").to_string();
        let (got, outside, opened) = swapped_fetch("swap-remove", Stage::Created, b"other bytes");
        assert!(matches!(got, Err(LoadError::DigestMismatch(_))), "{got:?}");
        let decoys: Vec<&String> = outside.iter().filter(|n| n.ends_with(".part")).collect();
        assert_eq!(
            decoys.len(),
            1,
            "the decoy outside was removed: {outside:?}"
        );
        assert!(outside.contains(&hex), "{outside:?}");
        assert_eq!(opened, Vec::<String>::new(), "the part file is removed");
    }

    /// Step (g): the new entry is gone when the load reads it back.
    #[cfg(unix)]
    #[test]
    fn an_entry_that_does_not_read_back_is_the_cache_read_row() {
        use crate::player::gooey::host::packs::Host as _;

        let digest = sha256(b"a pack");
        let hex = digest.trim_start_matches("sha256:").to_string();
        let port = serve_once(b"a pack".to_vec());
        let cache = Scratch::new("read-back");
        let doc = Scratch::new("read-back-doc");
        let entry = cache_entry(&cache.0, &digest);
        HOOKS.lock().unwrap().push((
            cache.0.clone(),
            Stage::Kept,
            Box::new(move || std::fs::remove_file(&entry).unwrap()),
        ));

        let source = format!("gooey://127.0.0.1:{port}/acme/fx");
        let policy = PackPolicy {
            remote: true,
            cache_dir: Some(cache.0.clone()),
            ..PackPolicy::default()
        };
        let mut host = crate::packs::PackHost::new(doc.0.clone(), policy).unwrap();
        let got = host.load("fx".into(), source.clone(), digest.clone());
        HOOKS.lock().unwrap().retain(|(root, ..)| *root != cache.0);
        assert_eq!(
            format!("{got:?}"),
            format!(
                "{:?}",
                Err::<(), _>(LoadError::Invalid(format!(
                    "{source}: cannot read the pack cache: sha256/{hex}: no such file in the \
                     cache root"
                )))
            )
        );
    }
}
