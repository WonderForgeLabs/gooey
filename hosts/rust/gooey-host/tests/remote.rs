//! Packs on a Gooey server (`docs/specs/2026-12-22-gooey-pack-registry.md`),
//! against the in-test registry server in
//! `hosts/rust/gooey-host/tests/support/registry.rs`: the fetch, the
//! cache, offline, and `gooey pull`, each error its spec row
//! (`docs/specs/2026-12-21-gooey-packs-wasm.md` §6.2).

mod support;

use std::io::{Read, Write};
use std::net::TcpStream;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::{Duration, Instant};

use gooey_host::packs::PackHost;
use gooey_host::player::gooey::host::packs::{DigestMismatch, Host, LoadError};
use gooey_host::remote::{
    PACK_MEDIA_TYPES, PublicRegistry, Pulled, Remote, SourceUrl, cache_entry,
};
use gooey_host::{PackLimits, PackPolicy};
use support::registry::{Reply, Seen, TestRegistry, blob_path, digest_of, manifest, manifest_path};

const NAME: &str = "acme/fx";

/// One raw HTTP/1.1 GET of `path`, read until the server closes.
fn get(port: u16, path: &str) -> String {
    let mut stream = TcpStream::connect(("127.0.0.1", port)).expect("connecting to the server");
    write!(
        stream,
        "GET {path} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\n\r\n"
    )
    .unwrap();
    let mut response = String::new();
    stream.read_to_string(&mut response).unwrap();
    response
}

#[test]
fn the_test_registry_serves_its_routes() {
    let path = "/v2/acme/str/blobs/sha256:abc";
    let server = TestRegistry::start(vec![(path.to_string(), Reply::ok(b"abc"))]);

    let response = get(server.port(), path);
    assert!(
        response.starts_with("HTTP/1.1 200 OK\r\n"),
        "the status line: {response:?}"
    );
    assert_eq!(
        response.split_once("\r\n\r\n").map(|(_, body)| body),
        Some("abc"),
        "the body: {response:?}"
    );
    let seen = server.seen();
    assert_eq!(seen.len(), 1, "one request");
    assert_eq!(
        (seen[0].method.as_str(), seen[0].path.as_str()),
        ("GET", path)
    );

    let missing = get(server.port(), "/v2/acme/str/blobs/sha256:nope");
    assert!(
        missing.starts_with("HTTP/1.1 404 "),
        "an unknown path: {missing:?}"
    );
}

#[test]
fn the_test_registry_listens_on_loopback_only() {
    let err = TestRegistry::start_on("0.0.0.0:0", Vec::new())
        .err()
        .expect("a server on 0.0.0.0 is refused");
    assert_eq!(err.kind(), std::io::ErrorKind::InvalidInput, "{err}");

    let server = TestRegistry::start_on("[::1]:0", Vec::new());
    if let Err(e) = &server {
        // A host with IPv6 off cannot bind ::1; that says nothing of the check.
        // A kernel without IPv6, as in some containers, does not know the
        // address family at all.
        #[cfg(unix)]
        let no_ipv6 = e.raw_os_error() == Some(libc::EAFNOSUPPORT);
        #[cfg(not(unix))]
        let no_ipv6 = false;
        assert!(
            no_ipv6 || e.kind() == std::io::ErrorKind::AddrNotAvailable,
            "{e}"
        );
    }
}

// ---- helpers ----

/// The fixture pack `hosts/packs/build.sh` built, or `None` (with a note)
/// when `GOOEY_PACKS_DIR` is unset; with `CI` set, a failure instead.
fn fixture() -> Option<Vec<u8>> {
    let Some(dir) = std::env::var_os("GOOEY_PACKS_DIR") else {
        assert!(
            std::env::var_os("CI").is_none(),
            "GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it"
        );
        eprintln!("skipped: GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it");
        return None;
    };
    Some(std::fs::read(PathBuf::from(dir).join("fixture.wasm")).expect("reading fixture.wasm"))
}

/// A new empty directory, removed when dropped.
struct TempDir(PathBuf);

impl TempDir {
    fn new() -> TempDir {
        static N: AtomicUsize = AtomicUsize::new(0);
        let n = N.fetch_add(1, Ordering::Relaxed);
        let dir =
            std::env::temp_dir().join(format!("gooey-host-remote-{}-{n}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        TempDir(dir)
    }

    fn path(&self) -> &Path {
        &self.0
    }
}

impl Drop for TempDir {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

/// A remote policy over the cache at `cache`.
fn policy(cache: &Path) -> PackPolicy {
    PackPolicy {
        remote: true,
        cache_dir: Some(cache.to_path_buf()),
        ..PackPolicy::default()
    }
}

fn source(port: u16) -> String {
    format!("gooey://127.0.0.1:{port}/{NAME}")
}

/// A free port on loopback, for a server started on it afterwards with
/// routes that name the port.
fn free_port() -> u16 {
    TestRegistry::start(Vec::new()).port()
}

fn start_on_port(port: u16, routes: Vec<(String, Reply)>) -> TestRegistry {
    TestRegistry::start_on(&format!("127.0.0.1:{port}"), routes).expect("starting on the port")
}

/// Loads `source` as `fx` on a new host with `policy`; the function names.
fn load(policy: &PackPolicy, source: &str, digest: &str) -> Result<Vec<String>, LoadError> {
    let root = TempDir::new();
    let mut host = PackHost::new(root.path().to_path_buf(), policy.clone()).unwrap();
    host.load("fx".into(), source.into(), digest.into())
        .map(|fs| fs.into_iter().map(|f| f.name).collect())
}

/// The fixture's functions, loaded from a file.
fn local_functions(bytes: &[u8]) -> Vec<String> {
    let root = TempDir::new();
    std::fs::write(root.path().join("p.wasm"), bytes).unwrap();
    let mut host = PackHost::new(root.path().to_path_buf(), PackPolicy::default()).unwrap();
    host.load("fx".into(), "p.wasm".into(), digest_of(bytes))
        .expect("loading the fixture from a file")
        .into_iter()
        .map(|f| f.name)
        .collect()
}

/// The names in the cache's `sha256` directory, sorted.
fn cached(cache: &Path) -> Vec<String> {
    let mut names: Vec<String> = match std::fs::read_dir(cache.join("sha256")) {
        Ok(dir) => dir
            .map(|e| e.unwrap().file_name().to_string_lossy().into_owned())
            .collect(),
        Err(_) => Vec::new(),
    };
    names.sort();
    names
}

/// Asserts that `got` prints as `want` does: the bindings' types derive
/// `Debug`, not `PartialEq`.
#[track_caller]
fn same<T: std::fmt::Debug>(got: T, want: T) {
    assert_eq!(format!("{got:?}"), format!("{want:?}"));
}

fn invalid<T>(m: String) -> Result<T, LoadError> {
    Err(LoadError::Invalid(m))
}

fn refused<T>(m: String) -> Result<T, LoadError> {
    Err(LoadError::Refused(m))
}

/// The message of an `invalid`, a `refused` or a `not-found`.
#[track_caller]
fn message<T: std::fmt::Debug>(got: Result<T, LoadError>) -> String {
    match got {
        Err(LoadError::Invalid(m) | LoadError::Refused(m) | LoadError::NotFound(m)) => m,
        other => panic!("not a message error: {other:?}"),
    }
}

#[track_caller]
fn no_authorization(seen: &[Seen]) {
    for s in seen {
        assert!(
            s.headers.iter().all(|(name, _)| name != "authorization"),
            "{} {} carried an authorization header",
            s.method,
            s.path
        );
    }
}

fn paths(seen: &[Seen]) -> Vec<String> {
    seen.iter()
        .map(|s| format!("{} {}", s.method, s.path))
        .collect()
}

// ---- the load path ----

#[test]
fn a_pack_is_fetched_cached_and_loaded() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let path = blob_path(NAME, &digest);
    let server = TestRegistry::start(vec![(path.clone(), Reply::ok(bytes.clone()))]);
    let cache = TempDir::new();

    let functions = load(&policy(cache.path()), &source(server.port()), &digest)
        .unwrap_or_else(|e| panic!("loading: {e:?}"));
    assert_eq!(functions, local_functions(&bytes));
    assert_eq!(
        std::fs::read(cache_entry(cache.path(), &digest)).unwrap(),
        bytes,
        "the entry holds the fixture"
    );
    let seen = server.seen();
    assert_eq!(paths(&seen), vec![format!("GET {path}")]);
    no_authorization(&seen);
}

/// Fills the cache with the fixture from a server that is then dropped;
/// the source it was fetched from.
fn warm(cache: &Path, bytes: &[u8]) -> String {
    let digest = digest_of(bytes);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(bytes.to_vec()))]);
    let source = source(server.port());
    load(&policy(cache), &source, &digest).unwrap_or_else(|e| panic!("warming: {e:?}"));
    source
}

#[test]
fn a_cached_pack_loads_without_a_request() {
    let Some(bytes) = fixture() else { return };
    let cache = TempDir::new();
    let source = warm(cache.path(), &bytes);

    let functions = load(&policy(cache.path()), &source, &digest_of(&bytes))
        .unwrap_or_else(|e| panic!("loading from the cache: {e:?}"));
    assert_eq!(functions, local_functions(&bytes));
}

#[test]
fn offline_uses_a_good_entry() {
    let Some(bytes) = fixture() else { return };
    let cache = TempDir::new();
    let source = warm(cache.path(), &bytes);

    let offline = PackPolicy {
        offline: true,
        ..policy(cache.path())
    };
    let functions = load(&offline, &source, &digest_of(&bytes))
        .unwrap_or_else(|e| panic!("loading offline: {e:?}"));
    assert_eq!(functions, local_functions(&bytes));
}

#[test]
fn an_offline_miss_names_the_source() {
    let digest = digest_of(b"a pack");
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(b"a pack"))]);
    let cache = TempDir::new();
    let offline = PackPolicy {
        offline: true,
        ..policy(cache.path())
    };
    let source = source(server.port());

    same(
        load(&offline, &source, &digest),
        Err(LoadError::NotFound(format!(
            "{source}: {digest} is not in the pack cache, and gooey is offline"
        ))),
    );
    assert!(server.seen().is_empty(), "no request");
}

/// A store directory: a pack store holding `entries` under their digests.
fn store(entries: &[(&str, &[u8])]) -> TempDir {
    let dir = TempDir::new();
    for (digest, bytes) in entries {
        let entry = cache_entry(dir.path(), digest);
        std::fs::create_dir_all(entry.parent().unwrap()).unwrap();
        std::fs::write(&entry, bytes).unwrap();
    }
    dir
}

/// [`policy`] with the stores at `stores`.
fn with_stores(cache: &Path, stores: &[&TempDir]) -> PackPolicy {
    PackPolicy {
        stores: stores.iter().map(|s| s.path().to_path_buf()).collect(),
        ..policy(cache)
    }
}

#[test]
fn a_store_is_read_before_the_cache_and_the_server() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(bytes.clone()))]);
    let (empty, full) = (TempDir::new(), store(&[(&digest, &bytes)]));
    let cache = TempDir::new();

    let functions = load(
        &with_stores(cache.path(), &[&empty, &full]),
        &source(server.port()),
        &digest,
    )
    .unwrap_or_else(|e| panic!("loading from a store: {e:?}"));
    assert_eq!(functions, local_functions(&bytes));
    assert!(server.seen().is_empty(), "no request");
    assert_eq!(cached(cache.path()), Vec::<String>::new());
}

#[test]
fn offline_with_no_cache_a_store_is_enough() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let full = store(&[(&digest, &bytes)]);
    let offline = PackPolicy {
        offline: true,
        ..with_stores(Path::new("/nonexistent/gooey"), &[&full])
    };
    load(&offline, "gooey://packs.example/acme/fx", &digest)
        .unwrap_or_else(|e| panic!("loading from a store offline: {e:?}"));
}

#[test]
fn a_pack_no_store_holds_is_fetched_into_the_cache_only() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(bytes.clone()))]);
    let other = store(&[(&digest_of(b"another pack"), b"another pack")]);
    let cache = TempDir::new();
    let policy = with_stores(cache.path(), &[&other]);
    let hex = digest.strip_prefix("sha256:").unwrap().to_string();

    for _ in 0..2 {
        load(&policy, &source(server.port()), &digest).unwrap_or_else(|e| panic!("loading: {e:?}"));
    }
    assert_eq!(server.seen().len(), 1, "one request for two loads");
    assert_eq!(cached(cache.path()), vec![hex]);
    assert_eq!(cached(other.path()).len(), 1, "a store is only read");
}

#[test]
fn a_damaged_store_entry_is_passed_over_and_kept() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(bytes.clone()))]);
    let damaged = store(&[(&digest, b"garbage")]);
    let cache = TempDir::new();
    let policy = with_stores(cache.path(), &[&damaged]);
    let entry = cache_entry(damaged.path(), &digest);
    let source = source(server.port());

    let offline = PackPolicy {
        offline: true,
        ..policy.clone()
    };
    same(
        load(&offline, &source, &digest),
        Err(LoadError::NotFound(format!(
            "{source}: {digest} is not in a pack store or the pack cache, and gooey is offline; \
             in {}, sha256/{} has digest {}",
            damaged.path().display(),
            digest.strip_prefix("sha256:").unwrap(),
            digest_of(b"garbage"),
        ))),
    );
    load(&policy, &source, &digest).unwrap_or_else(|e| panic!("loading: {e:?}"));
    assert_eq!(server.seen().len(), 1, "one request");
    assert_eq!(std::fs::read(&entry).unwrap(), b"garbage");
}

/// Each entry that cannot be read is passed over for a reason of its own,
/// which the offline row gives.
#[test]
fn a_store_entry_that_cannot_be_read_says_why() {
    let digest = digest_of(b"the pack");
    let entry = format!("sha256/{}", digest.strip_prefix("sha256:").unwrap());
    let large = store(&[(&digest, b"more than 8 bytes")]);
    let directory = store(&[]);
    std::fs::create_dir_all(cache_entry(directory.path(), &digest)).unwrap();
    let cache = TempDir::new();
    #[allow(unused_mut)]
    let mut cases = vec![
        (&large, "is 17 bytes; a pack may be at most 8"),
        (&directory, "is not a regular file"),
    ];
    #[cfg(unix)]
    let (outside, link) = (store(&[(&digest, b"the pack")]), store(&[]));
    #[cfg(unix)]
    {
        let at = cache_entry(link.path(), &digest);
        std::fs::create_dir_all(at.parent().unwrap()).unwrap();
        std::os::unix::fs::symlink(cache_entry(outside.path(), &digest), at).unwrap();
        cases.push((&link, "it leads outside the pack store"));
    }
    for (store, why) in cases {
        let policy = PackPolicy {
            offline: true,
            stores: vec![store.path().to_path_buf()],
            ..small(cache.path())
        };
        let said = message(load(&policy, "gooey://packs.example/acme/fx", &digest));
        let (_, passed_over) = said.split_once("gooey is offline; ").expect(&said);
        let start = format!("in {}, {entry}", store.path().display());
        assert!(passed_over.starts_with(&start), "{said}");
        assert!(passed_over.ends_with(why), "{said}");
    }
}

#[test]
fn a_corrupted_entry_is_refetched() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(bytes.clone()))]);
    let cache = TempDir::new();
    let entry = cache_entry(cache.path(), &digest);
    std::fs::create_dir_all(entry.parent().unwrap()).unwrap();
    std::fs::write(&entry, b"garbage").unwrap();

    load(&policy(cache.path()), &source(server.port()), &digest)
        .unwrap_or_else(|e| panic!("loading: {e:?}"));
    assert_eq!(server.seen().len(), 1, "one request");
    assert_eq!(std::fs::read(&entry).unwrap(), bytes);
}

#[test]
fn a_wrong_digest_is_a_digest_mismatch_and_nothing_is_cached() {
    let declared = digest_of(b"the pack the document pins");
    let served = b"other bytes".to_vec();
    let server = TestRegistry::start(vec![(
        blob_path(NAME, &declared),
        Reply::ok(served.clone()),
    )]);
    let cache = TempDir::new();

    same(
        load(&policy(cache.path()), &source(server.port()), &declared),
        Err(LoadError::DigestMismatch(DigestMismatch {
            declared: declared.clone(),
            actual: digest_of(&served),
        })),
    );
    assert_eq!(cached(cache.path()), Vec::<String>::new());
}

/// [`policy`] with a component cap of 8 bytes.
fn small(cache: &Path) -> PackPolicy {
    PackPolicy {
        limits: PackLimits {
            component_bytes: 8,
            ..PackLimits::default()
        },
        ..policy(cache)
    }
}

#[test]
fn an_oversize_content_length_is_refused_before_reading() {
    let body = vec![7u8; 100];
    let digest = digest_of(&body);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(body))]);
    let cache = TempDir::new();
    let source = source(server.port());

    same(
        load(&small(cache.path()), &source, &digest),
        invalid(format!("{source} is 100 bytes; a pack may be at most 8")),
    );
    assert_eq!(cached(cache.path()), Vec::<String>::new());
}

#[test]
fn an_oversize_chunked_blob_stops_at_the_cap() {
    let body = vec![7u8; 100];
    let digest = digest_of(&body);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(body).chunked())]);
    let cache = TempDir::new();
    let source = source(server.port());

    same(
        load(&small(cache.path()), &source, &digest),
        invalid(format!(
            "{source} is more than 8 bytes; a pack may be at most 8"
        )),
    );
    assert_eq!(cached(cache.path()), Vec::<String>::new());
}

#[test]
fn a_digest_header_does_not_decide() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let zeros = format!("sha256:{}", "0".repeat(64));
    for header in [zeros.as_str(), "x"] {
        let server = TestRegistry::start(vec![(
            blob_path(NAME, &digest),
            Reply::ok(bytes.clone()).header("Docker-Content-Digest", header),
        )]);
        let cache = TempDir::new();
        load(&policy(cache.path()), &source(server.port()), &digest)
            .unwrap_or_else(|e| panic!("Docker-Content-Digest: {header}: {e:?}"));
    }
}

#[test]
fn a_broken_download_leaves_nothing_in_the_cache() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let cache = TempDir::new();
    {
        let server = TestRegistry::start(vec![(
            blob_path(NAME, &digest),
            Reply::ok(bytes.clone()).cut_after(10),
        )]);
        let source = source(server.port());
        let m = message(load(&policy(cache.path()), &source, &digest));
        assert!(
            m.starts_with(&format!("{source}: the download broke off: ")),
            "{m}"
        );
        assert_eq!(cached(cache.path()), Vec::<String>::new());
    }
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(bytes.clone()))]);
    load(&policy(cache.path()), &source(server.port()), &digest)
        .unwrap_or_else(|e| panic!("the next load: {e:?}"));
}

#[test]
fn a_401_asks_for_credentials_and_no_token_is_fetched() {
    let digest = digest_of(b"a pack");
    let path = blob_path(NAME, &digest);
    let port = free_port();
    for status in [401, 403] {
        // The realm names the server's own port, so a token request would
        // reach it and show in seen().
        let server = start_on_port(
            port,
            vec![(
                path.clone(),
                Reply::status(status).header(
                    "WWW-Authenticate",
                    &format!("Bearer realm=\"http://127.0.0.1:{port}/token\""),
                ),
            )],
        );
        let cache = TempDir::new();
        let source = source(port);

        same(
            load(&policy(cache.path()), &source, &digest),
            refused(format!(
                "{source}: the server asks for credentials; gooey sends none"
            )),
        );
        assert_eq!(
            paths(&server.seen()),
            vec![format!("GET {path}")],
            "{status}"
        );
    }
}

#[test]
fn another_status_names_it() {
    let digest = digest_of(b"a pack");
    for (status, reason) in [(404, "Not Found"), (500, "Internal Server Error")] {
        let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::status(status))]);
        let cache = TempDir::new();
        let source = source(server.port());
        same(
            load(&policy(cache.path()), &source, &digest),
            invalid(format!(
                "{source}: the server answered {status} {reason} for {digest}"
            )),
        );
    }
}

#[test]
fn a_redirect_to_another_origin_is_refused() {
    let digest = digest_of(b"a pack");
    let path = blob_path(NAME, &digest);
    let other = TestRegistry::start(vec![(path.clone(), Reply::ok(b"a pack"))]);
    let port = free_port();
    let targets = [
        "https://packs.example/x".to_string(),
        format!("https://127.0.0.1:{port}/x"),
        format!("http://127.0.0.1:{}{path}", other.port()),
        format!("http://localhost:{port}{path}"),
    ];
    for target in targets {
        let server = start_on_port(port, vec![(path.clone(), Reply::redirect(&target))]);
        let cache = TempDir::new();
        let source = source(port);
        same(
            load(&policy(cache.path()), &source, &digest),
            refused(format!(
                "{source}: the server redirected to {target}; gooey follows a redirect only to \
                 http://127.0.0.1:{port}, the Source's own origin"
            )),
        );
        assert_eq!(
            paths(&server.seen()),
            vec![format!("GET {path}")],
            "{target}"
        );
    }
    assert!(other.seen().is_empty(), "the other server saw nothing");
}

#[test]
fn a_redirect_on_the_source_origin_is_followed() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let path = blob_path(NAME, &digest);
    let port = free_port();
    for location in [
        format!("http://127.0.0.1:{port}/moved"),
        "/moved".to_string(),
    ] {
        let server = start_on_port(
            port,
            vec![
                (path.clone(), Reply::redirect(&location)),
                ("/moved".to_string(), Reply::ok(bytes.clone())),
            ],
        );
        let cache = TempDir::new();
        load(&policy(cache.path()), &source(port), &digest)
            .unwrap_or_else(|e| panic!("{location}: {e:?}"));
        let seen = server.seen();
        assert_eq!(
            paths(&seen),
            vec![format!("GET {path}"), "GET /moved".to_string()]
        );
        no_authorization(&seen);
    }
}

/// The blob path redirects to `/r1`, each `/rk` to `/r(k+1)`, and
/// `/r<last>` to `/ok`, which serves `body`.
fn redirect_chain(path: &str, last: usize, body: &[u8]) -> Vec<(String, Reply)> {
    let mut routes = vec![(path.to_string(), Reply::redirect("/r1"))];
    for k in 1..last {
        routes.push((format!("/r{k}"), Reply::redirect(&format!("/r{}", k + 1))));
    }
    routes.push((format!("/r{last}"), Reply::redirect("/ok")));
    routes.push(("/ok".to_string(), Reply::ok(body.to_vec())));
    routes
}

#[test]
fn six_redirects_are_too_many() {
    let body = b"a pack".to_vec();
    let digest = digest_of(&body);
    let server = TestRegistry::start(redirect_chain(&blob_path(NAME, &digest), 5, &body));
    let cache = TempDir::new();
    let source = source(server.port());
    same(
        load(&policy(cache.path()), &source, &digest),
        invalid(format!("{source}: the server redirected more than 5 times")),
    );
    assert!(server.seen().iter().all(|s| s.path != "/ok"));

    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let server = TestRegistry::start(redirect_chain(&blob_path(NAME, &digest), 4, &bytes));
    let source = self::source(server.port());
    load(&policy(cache.path()), &source, &digest)
        .unwrap_or_else(|e| panic!("five redirects: {e:?}"));
}

#[test]
fn a_slow_server_times_out() {
    let digest = digest_of(b"a pack");
    let server = TestRegistry::start(vec![(
        blob_path(NAME, &digest),
        Reply::ok(b"a pack").delayed(Duration::from_secs(5)),
    )]);
    let cache = TempDir::new();
    let slow = PackPolicy {
        limits: PackLimits {
            fetch_time: Duration::from_millis(300),
            ..PackLimits::default()
        },
        ..policy(cache.path())
    };
    let source = source(server.port());
    let began = Instant::now();
    same(
        load(&slow, &source, &digest),
        invalid(format!("{source}: the fetch took more than 300ms")),
    );
    assert!(
        began.elapsed() < Duration::from_secs(2),
        "{:?}",
        began.elapsed()
    );
    assert_eq!(cached(cache.path()), Vec::<String>::new());
}

/// How a page's cannot-reach error ends. A pull reads no page, so its
/// error does not.
const PAGE_ADVICE: &str = ". Check that its server is running, or put the package's file beside \
                           the page and name that file in Source";

#[test]
fn a_closed_port_cannot_be_reached() {
    let port = std::net::TcpListener::bind("127.0.0.1:0")
        .unwrap()
        .local_addr()
        .unwrap()
        .port();
    let cache = TempDir::new();
    let source = source(port);
    let m = message(load(&policy(cache.path()), &source, &digest_of(b"a pack")));
    assert!(
        m.starts_with(&format!("{source}: cannot reach 127.0.0.1:{port}: ")),
        "{m}"
    );
    assert!(m.ends_with(PAGE_ADVICE), "{m}");
    let err = pull(cache.path(), &format!("{source}:v1")).expect_err("the pull fails");
    assert!(
        err.contains(&format!("cannot reach 127.0.0.1:{port}: ")),
        "{err}"
    );
    assert!(!err.contains("beside the page"), "{err}");
}

/// A TLS server on loopback that answers one handshake with a
/// certificate made for it here: self-signed by rcgen, an end-entity
/// P-256 one for 0.0.0.0 and localhost. It returns the port, and a
/// handle giving the first byte the client sent and whether the
/// handshake failed; it gives up on a client after 30 s.
#[cfg(target_os = "linux")]
fn self_signed_tls_server() -> (u16, std::thread::JoinHandle<(Option<u8>, bool)>) {
    use rustls::pki_types::{CertificateDer, PrivateKeyDer, PrivatePkcs8KeyDer};

    let made = rcgen::generate_simple_self_signed(["0.0.0.0".to_string(), "localhost".into()])
        .expect("making a self-signed certificate");
    let cert = CertificateDer::from(made.cert.der().to_vec());
    let key = PrivateKeyDer::Pkcs8(PrivatePkcs8KeyDer::from(made.signing_key.serialize_der()));
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    listener.set_nonblocking(true).unwrap();
    let server = std::thread::spawn(move || {
        let began = Instant::now();
        let mut tcp = loop {
            match listener.accept() {
                Ok((tcp, _)) => break tcp,
                Err(_) if began.elapsed() < Duration::from_secs(30) => {
                    std::thread::sleep(Duration::from_millis(10))
                }
                Err(_) => return (None, false),
            }
        };
        tcp.set_nonblocking(false).unwrap();
        tcp.set_read_timeout(Some(Duration::from_secs(30))).unwrap();
        let mut first = [0u8; 1];
        if tcp.peek(&mut first).unwrap_or(0) != 1 {
            return (None, false);
        }
        #[expect(
            deprecated,
            reason = "the host's own provider; rustls deprecates ring for lacking post-quantum \
                      key exchange"
        )]
        let provider = rustls::crypto::ring::default_provider();
        let config = rustls::ServerConfig::builder_with_provider(std::sync::Arc::new(provider))
            .with_safe_default_protocol_versions()
            .unwrap()
            .with_no_client_auth()
            .with_single_cert(vec![cert], key)
            .unwrap();
        let mut conn = rustls::ServerConnection::new(std::sync::Arc::new(config)).unwrap();
        let mut failed = false;
        while conn.is_handshaking() && !failed {
            failed = conn.complete_io(&mut tcp).is_err();
        }
        (Some(first[0]), failed)
    });
    (port, server)
}

/// A Source whose host is not loopback is fetched over https, and a
/// certificate that no trust store holds is the cannot-reach row with
/// rustls' refusal. The Source names 0.0.0.0, which is not loopback by
/// its text (`is_loopback`), and which Linux connects to the local host.
#[cfg(target_os = "linux")]
#[test]
fn a_self_signed_certificate_is_refused() {
    let (port, server) = self_signed_tls_server();
    let cache = TempDir::new();
    let source = format!("gooey://0.0.0.0:{port}/{NAME}");
    let m = message(load(&policy(cache.path()), &source, &digest_of(b"a pack")));
    let (first, failed) = server.join().unwrap();
    assert_eq!(
        first,
        Some(0x16),
        "the client opens with a TLS handshake record"
    );
    assert!(failed, "the client refused the handshake");
    assert!(
        m.starts_with(&format!("{source}: cannot reach 0.0.0.0:{port}: ")),
        "{m}"
    );
    assert!(m.contains("invalid peer certificate"), "{m}");
    assert_eq!(cached(cache.path()), Vec::<String>::new());
}

#[test]
fn a_source_the_client_would_rewrite_is_refused() {
    let cache = TempDir::new();
    let source = "gooey://docker.io/acme/fx";
    same(
        load(&policy(cache.path()), source, &digest_of(b"a pack")),
        invalid(format!(
            "{source}: docker.io is not a Gooey server's address; gooey://docker.io is sent to \
             index.docker.io"
        )),
    );
    assert!(
        !cache.path().join("sha256").exists(),
        "no cache read or write"
    );

    let arg = "gooey://docker.io/acme/fx:v1";
    assert_eq!(
        Remote::new().unwrap().pull(&policy(cache.path()), arg),
        Err(format!(
            "{arg}: docker.io is not a Gooey server's address; gooey://docker.io is sent to \
             index.docker.io"
        ))
    );
}

#[test]
fn remote_sources_are_refused_unless_the_policy_allows_them() {
    let digest = digest_of(b"a pack");
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(b"a pack"))]);
    let cache = TempDir::new();
    let local = PackPolicy {
        remote: false,
        ..policy(cache.path())
    };
    let source = source(server.port());
    same(
        load(&local, &source, &digest),
        refused(format!(
            "{source}: this host does not fetch packs from a server"
        )),
    );
    assert!(server.seen().is_empty(), "no request");
}

#[test]
fn a_bad_url_is_refused() {
    let cases: Vec<serde_json::Value> = serde_json::from_str(include_str!(
        "../../../../markup/testdata/gooey-sources.json"
    ))
    .unwrap();
    let cache = TempDir::new();
    let digest = digest_of(b"a pack");
    let mut bad = 0;
    for case in &cases {
        if case["reason"].as_str().unwrap().is_empty() {
            continue;
        }
        bad += 1;
        let source = case["source"].as_str().unwrap();
        same(
            load(&policy(cache.path()), source, &digest),
            refused(format!(
                "{source}: a pack's gooey:// Source must be gooey://<host>[:<port>]/<name>"
            )),
        );
    }
    assert!(bad > 0, "the shared file holds bad cases");
}

#[test]
fn an_ipv6_literal_is_fetched() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let server = match TestRegistry::start_on(
        "[::1]:0",
        vec![(blob_path(NAME, &digest), Reply::ok(bytes.clone()))],
    ) {
        Ok(server) => server,
        Err(e) => {
            eprintln!("skipped: ::1 cannot be bound here: {e}");
            return;
        }
    };
    let cache = TempDir::new();
    let source = format!("gooey://[::1]:{}/{NAME}", server.port());
    load(&policy(cache.path()), &source, &digest).unwrap_or_else(|e| panic!("{source}: {e:?}"));
    assert_eq!(server.seen().len(), 1);
}

#[test]
fn two_hosts_fetching_one_digest_both_succeed() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(bytes.clone()))]);
    let cache = TempDir::new();
    let source = source(server.port());
    let policy = policy(cache.path());
    std::thread::scope(|s| {
        let a = s.spawn(|| load(&policy, &source, &digest));
        let b = s.spawn(|| load(&policy, &source, &digest));
        a.join().unwrap().unwrap_or_else(|e| panic!("a: {e:?}"));
        b.join().unwrap().unwrap_or_else(|e| panic!("b: {e:?}"));
    });
    let hex = digest.trim_start_matches("sha256:").to_string();
    assert_eq!(cached(cache.path()), vec![hex], "one entry, no part file");
}

// ---- gooey pull ----

fn pull(cache: &Path, arg: &str) -> Result<Pulled, String> {
    Remote::new().unwrap().pull(&policy(cache), arg)
}

/// A server for `acme/fx` whose `reference` manifest lists one layer of
/// `media` holding `body`; the layer's digest.
fn pull_server(reference: &str, media: &str, body: &[u8]) -> (TestRegistry, String) {
    let digest = digest_of(body);
    let m = manifest(&[(media, &digest, body.len())]);
    let server = TestRegistry::start(vec![
        (manifest_path(NAME, reference), Reply::ok(m)),
        (blob_path(NAME, &digest), Reply::ok(body.to_vec())),
    ]);
    (server, digest)
}

#[test]
fn pull_reads_the_manifest_and_caches_the_layer() {
    let body = b"a pack".to_vec();
    let (server, digest) = pull_server("v1", PACK_MEDIA_TYPES[0], &body);
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());

    let pulled = pull(cache.path(), &arg).unwrap();
    assert_eq!(
        pulled.to_string(),
        format!(
            "Source=\"gooey://127.0.0.1:{}/{NAME}\" Digest=\"{digest}\"",
            server.port()
        )
    );
    assert_eq!(
        std::fs::read(cache_entry(cache.path(), &digest)).unwrap(),
        body
    );
    let seen = server.seen();
    let config = blob_path(NAME, &digest_of(b"{}"));
    assert!(seen.iter().all(|s| s.path != config), "{:?}", paths(&seen));
    no_authorization(&seen);
}

#[test]
fn pull_takes_application_wasm_too() {
    let body = b"a pack".to_vec();
    let (server, digest) = pull_server("v1", "application/wasm", &body);
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());
    assert_eq!(pull(cache.path(), &arg).unwrap().digest, digest);
}

#[test]
fn pull_by_digest_asks_for_that_digest() {
    let body = b"a pack".to_vec();
    let digest = digest_of(&body);
    let m = manifest(&[(PACK_MEDIA_TYPES[0], &digest, body.len())]);
    let md = digest_of(&m);
    let server = TestRegistry::start(vec![
        (manifest_path(NAME, &md), Reply::ok(m)),
        (blob_path(NAME, &digest), Reply::ok(body)),
    ]);
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}@{md}", server.port());
    assert_eq!(pull(cache.path(), &arg).unwrap().digest, digest);
    assert_eq!(
        paths(&server.seen())[0],
        format!("GET {}", manifest_path(NAME, &md))
    );
}

/// The error of pulling `acme/fx:v1` from a server whose manifest is
/// `reply`, with the argument.
fn pull_error(reply: Reply) -> (String, String) {
    let server = TestRegistry::start(vec![(manifest_path(NAME, "v1"), reply)]);
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());
    let err = pull(cache.path(), &arg).expect_err("the pull fails");
    (arg, err)
}

/// A page and a pull fetch the blob with the same code, and only the
/// page's error gives the page advice. The blob's response is not HTTP,
/// which is a cannot-reach error after the pull has read its manifest.
#[test]
fn a_pull_whose_blob_fails_does_not_speak_of_a_page() {
    let body = b"a pack";
    let digest = digest_of(body);
    let m = manifest(&[(PACK_MEDIA_TYPES[0], &digest, body.len())]);
    let server = TestRegistry::start(vec![
        (manifest_path(NAME, "v1"), Reply::ok(m)),
        (
            blob_path(NAME, &digest),
            Reply::ok(body.to_vec()).header("not a header", "x"),
        ),
    ]);
    let cache = TempDir::new();
    let source = source(server.port());
    let reach = format!("cannot reach 127.0.0.1:{}: ", server.port());

    let err = pull(cache.path(), &format!("{source}:v1")).expect_err("the pull fails");
    assert!(err.contains(&reach), "{err}");
    assert!(!err.contains("beside the page"), "{err}");
    let blob = blob_path(NAME, &digest);
    assert!(server.seen().iter().any(|s| s.path == blob));

    let m = message(load(&policy(cache.path()), &source, &digest));
    assert!(m.contains(&reach), "{m}");
    assert!(m.ends_with(PAGE_ADVICE), "{m}");
}

#[test]
fn pull_refuses_an_image_index() {
    for body in [
        r#"{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[]}"#,
        r#"{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.list.v2+json"}"#,
        r#"{"schemaVersion":2,"manifests":[]}"#,
    ] {
        let (arg, err) = pull_error(Reply::ok(body));
        assert_eq!(
            err,
            format!(
                "{arg}: the manifest is an image index; gooey pull takes a manifest with one \
                 pack layer"
            ),
            "{body}"
        );
    }
}

#[test]
fn pull_needs_exactly_one_pack_layer() {
    let d = digest_of(b"a pack");
    let (arg, err) = pull_error(Reply::ok(manifest(&[(
        "application/vnd.oci.image.layer.v1.tar",
        &d,
        6,
    )])));
    assert_eq!(
        err,
        format!(
            "{arg}: the manifest has no layer of type application/vnd.gooey.pack.v1+wasm or \
             application/wasm; its layers are: application/vnd.oci.image.layer.v1.tar"
        )
    );
    let (arg, err) = pull_error(Reply::ok(manifest(&[])));
    assert_eq!(
        err,
        format!(
            "{arg}: the manifest has no layer of type application/vnd.gooey.pack.v1+wasm or \
             application/wasm; its layers are: none"
        )
    );
    let (arg, err) = pull_error(Reply::ok(manifest(&[
        (PACK_MEDIA_TYPES[0], &d, 6),
        (PACK_MEDIA_TYPES[1], &d, 6),
    ])));
    assert_eq!(
        err,
        format!("{arg}: the manifest has 2 pack layers; gooey pull takes one")
    );
}

#[test]
fn pull_refuses_a_manifest_over_4_mib() {
    let big = vec![b' '; (4 << 20) + 1];
    for reply in [Reply::ok(big.clone()), Reply::ok(big).chunked()] {
        let chunked = reply.chunked;
        let (arg, err) = pull_error(reply);
        assert_eq!(
            err,
            format!("{arg}: the manifest is more than 4194304 bytes"),
            "chunked: {chunked}"
        );
    }
}

#[test]
fn pull_refuses_a_layer_digest_that_is_not_sha256() {
    let d = format!("sha512:{}", "a".repeat(128));
    let (arg, err) = pull_error(Reply::ok(manifest(&[(PACK_MEDIA_TYPES[0], &d, 6)])));
    assert_eq!(
        err,
        format!("{arg}: the pack layer's digest {d} is not sha256: and 64 lowercase hex digits")
    );
}

#[test]
fn pull_of_a_missing_tag_names_it() {
    let (arg, err) = pull_error(Reply::status(404));
    assert_eq!(
        err,
        format!("{arg}: the server answered 404 Not Found for v1")
    );
}

#[test]
fn pull_checks_the_manifest_digest() {
    let body = b"a pack".to_vec();
    let digest = digest_of(&body);
    let zeros = format!("sha256:{}", "0".repeat(64));
    let m = manifest(&[(PACK_MEDIA_TYPES[0], &digest, body.len())]);
    let md = digest_of(&m);

    let (arg, err) = pull_error(Reply::ok(m.clone()).header("Docker-Content-Digest", &zeros));
    assert_eq!(
        err,
        format!("{arg}: the manifest has digest {md}; the reference says {zeros}")
    );

    let (arg, err) = pull_error(Reply::ok(m.clone()).header("Docker-Content-Digest", "x"));
    assert_eq!(
        err,
        format!(
            "{arg}: the server's Docker-Content-Digest for v1 does not parse: Missing digest \
             algorithm"
        )
    );

    let cache = TempDir::new();
    let server = TestRegistry::start(vec![
        (
            manifest_path(NAME, &md),
            Reply::ok(m.clone()).header("Docker-Content-Digest", &zeros),
        ),
        (blob_path(NAME, &digest), Reply::ok(body.clone())),
    ]);
    let arg = format!("gooey://127.0.0.1:{}/{NAME}@{md}", server.port());
    pull(cache.path(), &arg).unwrap_or_else(|e| panic!("by digest: {e}"));

    let other = b"{\"schemaVersion\":2}".to_vec();
    let server = TestRegistry::start(vec![(manifest_path(NAME, &md), Reply::ok(other.clone()))]);
    let arg = format!("gooey://127.0.0.1:{}/{NAME}@{md}", server.port());
    assert_eq!(
        pull(cache.path(), &arg),
        Err(format!(
            "{arg}: the manifest has digest {}; the reference says {md}",
            digest_of(&other)
        ))
    );
}

#[test]
fn pull_of_a_manifest_that_asks_for_credentials_fetches_no_token() {
    let port = free_port();
    let path = manifest_path(NAME, "v1");
    let server = start_on_port(
        port,
        vec![(
            path.clone(),
            Reply::status(401).header(
                "WWW-Authenticate",
                &format!("Bearer realm=\"http://127.0.0.1:{port}/token\",service=\"x\""),
            ),
        )],
    );
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{port}/{NAME}:v1");
    assert_eq!(
        pull(cache.path(), &arg),
        Err(format!(
            "{arg}: the server asks for credentials; gooey sends none"
        ))
    );
    assert_eq!(paths(&server.seen()), vec![format!("GET {path}")]);
}

// ---- a public registry ----

const GUEST: &str = "Bearer a-guest";

/// `policy`, with the registry on `port` a public one whose downloads are
/// on `downloads`.
fn public(cache: &Path, port: u16, downloads: u16) -> PackPolicy {
    PackPolicy {
        public_registries: vec![PublicRegistry {
            registry: format!("127.0.0.1:{port}"),
            downloads: format!("127.0.0.1:{downloads}"),
        }],
        ..policy(cache)
    }
}

/// The challenge a public registry on `port` answers a guest with.
fn challenge(port: u16) -> Reply {
    Reply::status(401).header(
        "WWW-Authenticate",
        &format!(
            "Bearer realm=\"http://127.0.0.1:{port}/token\",service=\"packs & co\",\
             scope=\"repository:someone/else:pull,push\""
        ),
    )
}

/// The token request: the challenge's service, and this fetch's own scope.
const TOKEN_PATH: &str = "/token?service=packs+%26+co&scope=repository%3Aacme%2Ffx%3Apull";

fn token(body: &str) -> (String, Reply) {
    (TOKEN_PATH.to_string(), Reply::ok(body))
}

/// The `Authorization` of each request, or `-`.
fn authorizations(seen: &[Seen]) -> Vec<&str> {
    seen.iter()
        .map(|s| {
            s.headers
                .iter()
                .find(|(name, _)| name == "authorization")
                .map_or("-", |(_, value)| value.as_str())
        })
        .collect()
}

#[test]
fn a_public_registry_gives_a_guest_a_token_and_redirects_the_blob() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let path = blob_path(NAME, &digest);
    let downloads = TestRegistry::start(vec![(
        "/signed?key=1".to_string(),
        Reply::ok(bytes.clone()),
    )]);
    let port = free_port();
    let to = format!("http://127.0.0.1:{}/signed?key=1", downloads.port());
    let manifest_at = manifest_path(NAME, "v1");
    let m = manifest(&[(PACK_MEDIA_TYPES[0], &digest, bytes.len())]);
    let server = start_on_port(
        port,
        vec![
            (
                path.clone(),
                challenge(port).authorized(GUEST, Reply::redirect(&to)),
            ),
            (
                manifest_at.clone(),
                challenge(port).authorized(GUEST, Reply::ok(m)),
            ),
            token(r#"{"token":"a-guest"}"#),
        ],
    );

    let cache = TempDir::new();
    let policy = public(cache.path(), port, downloads.port());
    let functions =
        load(&policy, &source(port), &digest).unwrap_or_else(|e| panic!("loading: {e:?}"));
    assert_eq!(functions, local_functions(&bytes));
    let seen = server.seen();
    let (blob, ask) = (format!("GET {path}"), format!("GET {TOKEN_PATH}"));
    assert_eq!(paths(&seen), [blob.clone(), ask.clone(), blob.clone()]);
    assert_eq!(authorizations(&seen), ["-", "-", GUEST]);
    // The token is the registry's: the download host does not see it.
    assert_eq!(paths(&downloads.seen()), ["GET /signed?key=1"]);
    no_authorization(&downloads.seen());

    // A pull asks for one token, for its manifest and its blob.
    let cache = TempDir::new();
    let policy = public(cache.path(), port, downloads.port());
    let pulled = Remote::new()
        .unwrap()
        .pull(&policy, &format!("{}:v1", source(port)))
        .unwrap_or_else(|e| panic!("pulling: {e}"));
    assert_eq!(pulled.digest, digest);
    let manifest_at = format!("GET {manifest_at}");
    assert_eq!(
        paths(&server.seen()[seen.len()..]),
        [manifest_at.clone(), ask, manifest_at, blob]
    );
}

#[test]
fn a_public_registry_still_has_to_send_the_bytes_of_the_digest() {
    let digest = digest_of(b"a pack");
    let path = blob_path(NAME, &digest);
    let downloads = TestRegistry::start(vec![("/x".to_string(), Reply::ok(b"other bytes"))]);
    let port = free_port();
    let to = format!("http://127.0.0.1:{}/x", downloads.port());
    let _server = start_on_port(
        port,
        vec![
            (
                path,
                challenge(port).authorized(GUEST, Reply::redirect(&to)),
            ),
            token(r#"{"access_token":"a-guest"}"#),
        ],
    );
    let cache = TempDir::new();
    same(
        load(
            &public(cache.path(), port, downloads.port()),
            &source(port),
            &digest,
        ),
        Err(LoadError::DigestMismatch(DigestMismatch {
            declared: digest,
            actual: digest_of(b"other bytes"),
        })),
    );
    assert_eq!(cached(cache.path()), Vec::<String>::new());
}

#[test]
fn a_public_registry_redirects_only_a_blob_and_only_to_its_download_host() {
    let digest = digest_of(b"a pack");
    let downloads = TestRegistry::start(vec![("/x".to_string(), Reply::ok(b"a pack"))]);
    let other = TestRegistry::start(vec![("/x".to_string(), Reply::ok(b"a pack"))]);
    let port = free_port();
    let source = source(port);
    let refusal = |arg: &str, to: &str| {
        format!(
            "{arg}: the server redirected to {to}; gooey follows a redirect only to \
             http://127.0.0.1:{port}, the Source's own origin, and for a pack's bytes to \
             http://127.0.0.1:{}",
            downloads.port()
        )
    };

    let to = format!("http://127.0.0.1:{}/x", other.port());
    {
        let _server = start_on_port(port, vec![(blob_path(NAME, &digest), Reply::redirect(&to))]);
        let cache = TempDir::new();
        same(
            load(
                &public(cache.path(), port, downloads.port()),
                &source,
                &digest,
            ),
            refused(refusal(&source, &to)),
        );
    }

    let to = format!("http://127.0.0.1:{}/x", downloads.port());
    let _server = start_on_port(
        port,
        vec![(manifest_path(NAME, "v1"), Reply::redirect(&to))],
    );
    let cache = TempDir::new();
    let arg = format!("{source}:v1");
    let got = Remote::new()
        .unwrap()
        .pull(&public(cache.path(), port, downloads.port()), &arg);
    assert_eq!(got, Err(refusal(&arg, &to)));
    assert!(other.seen().is_empty(), "the other server saw nothing");
    assert!(downloads.seen().is_empty(), "nor did the download host");
}

#[test]
fn a_public_registry_that_wants_more_than_a_guest_is_refused() {
    let digest = digest_of(b"a pack");
    let path = blob_path(NAME, &digest);
    let elsewhere = TestRegistry::start(vec![token(r#"{"token":"a-guest"}"#)]);
    let port = free_port();
    let source = source(port);
    let credentials: Result<Vec<String>, LoadError> = refused(format!(
        "{source}: the server asks for credentials; gooey sends none"
    ));
    let no_token: Result<Vec<String>, LoadError> = invalid(format!(
        "{source}: the server answered a guest's token request without a token"
    ));
    let too_large: Result<Vec<String>, LoadError> = invalid(format!(
        "{source}: the server's answer to a guest's token request is more than 65536 bytes"
    ));
    let busy: Result<Vec<String>, LoadError> = invalid(format!(
        "{source}: the server answered 429 Too Many Requests to a guest's token request"
    ));
    let bearer = |realm: &str| {
        Reply::status(401).header("WWW-Authenticate", &format!("Bearer realm=\"{realm}\""))
    };
    let blob = format!("GET {path}");
    let ask = format!("GET {TOKEN_PATH}");
    // What the server answers, the error, and the requests it sees.
    let cases = [
        // A private package: the token itself is refused.
        (
            vec![
                (path.clone(), challenge(port)),
                (TOKEN_PATH.to_string(), Reply::status(403)),
            ],
            &credentials,
            vec![blob.clone(), ask.clone()],
        ),
        // The guest's token is not enough: it is asked for once.
        (
            vec![
                (path.clone(), challenge(port)),
                token(r#"{"token":"a-guest"}"#),
            ],
            &credentials,
            vec![blob.clone(), ask.clone(), blob.clone()],
        ),
        // A realm off the registry's own origin, or with a user in it.
        (
            vec![(
                path.clone(),
                bearer(&format!("http://127.0.0.1:{}/token", elsewhere.port())),
            )],
            &credentials,
            vec![blob.clone()],
        ),
        (
            vec![(
                path.clone(),
                bearer(&format!("http://me:pw@127.0.0.1:{port}/token")),
            )],
            &credentials,
            vec![blob.clone()],
        ),
        // Another scheme, and no challenge at all.
        (
            vec![(
                path.clone(),
                Reply::status(401).header("WWW-Authenticate", "Basic realm=\"x\""),
            )],
            &credentials,
            vec![blob.clone()],
        ),
        (
            vec![(path.clone(), Reply::status(401))],
            &credentials,
            vec![blob.clone()],
        ),
        // Answers that hold no token.
        (
            vec![(path.clone(), challenge(port)), token("not json")],
            &no_token,
            vec![blob.clone(), ask.clone()],
        ),
        (
            vec![(path.clone(), challenge(port)), token(r#"{"token":""}"#)],
            &no_token,
            vec![blob.clone(), ask.clone()],
        ),
        (
            vec![
                (path.clone(), challenge(port)),
                token(&format!("{{\"token\":\"{}\"}}", "a".repeat(64 << 10))),
            ],
            &too_large,
            vec![blob.clone(), ask.clone()],
        ),
        // The token request fails, not the pack's.
        (
            vec![
                (path.clone(), challenge(port)),
                (TOKEN_PATH.to_string(), Reply::status(429)),
            ],
            &busy,
            vec![blob, ask],
        ),
    ];
    for (n, (routes, want, requests)) in cases.into_iter().enumerate() {
        let server = start_on_port(port, routes);
        let cache = TempDir::new();
        let got = load(
            &public(cache.path(), port, elsewhere.port()),
            &source,
            &digest,
        );
        assert_eq!(format!("{got:?}"), format!("{want:?}"), "case {n}");
        assert_eq!(paths(&server.seen()), requests, "case {n}");
    }
    assert!(elsewhere.seen().is_empty(), "the other server saw nothing");
}

#[test]
fn a_public_registry_that_is_not_a_host_is_an_error() {
    let digest = digest_of(b"a pack");
    let port = free_port();
    let source = source(port);
    for (registry, downloads, bad) in [
        (
            "ghcr.io",
            "https://packs.example",
            "downloads of a public registry is \"https://packs.example\"",
        ),
        (
            "ghcr.io/acme",
            "packs.example",
            "registry of a public registry is \"ghcr.io/acme\"",
        ),
    ] {
        let cache = TempDir::new();
        let policy = PackPolicy {
            public_registries: vec![PublicRegistry {
                registry: registry.into(),
                downloads: downloads.into(),
            }],
            ..policy(cache.path())
        };
        same(
            load(&policy, &source, &digest),
            invalid(format!(
                "{source}: cannot start a fetch: the {bad}, not host or host:port"
            )),
        );
    }
}

/// The rule for GitHub's registry is on by default, and only for it.
#[test]
fn github_is_the_public_registry_by_default() {
    assert_eq!(
        PackPolicy::default().public_registries,
        [PublicRegistry {
            registry: "ghcr.io".into(),
            downloads: "pkg-containers.githubusercontent.com".into(),
        }]
    );
}

// ---- the cache's own failures, and the connection ----

/// The cache-write row's start for `source`.
fn cannot_write(source: &str) -> String {
    format!("{source}: cannot write the pack cache: ")
}

/// The names in `dir` that end `.part`.
fn part_files(dir: &Path) -> Vec<String> {
    match std::fs::read_dir(dir) {
        Ok(entries) => entries
            .map(|e| e.unwrap().file_name().to_string_lossy().into_owned())
            .filter(|n| n.ends_with(".part"))
            .collect(),
        Err(_) => Vec::new(),
    }
}

#[test]
fn a_failed_rename_is_the_cache_write_row() {
    let body = b"a pack".to_vec();
    let digest = digest_of(&body);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(body))]);
    let cache = TempDir::new();
    // The entry is a directory that is not empty, so no rename lands on it.
    let entry = cache_entry(cache.path(), &digest);
    std::fs::create_dir_all(entry.join("inside")).unwrap();
    let source = source(server.port());

    let m = message(load(&policy(cache.path()), &source, &digest));
    assert!(m.starts_with(&cannot_write(&source)), "{m}");
    assert_eq!(
        part_files(&cache.path().join("sha256")),
        Vec::<String>::new()
    );
    assert!(entry.join("inside").is_dir(), "the directory is left alone");
}

#[test]
fn a_cache_dir_that_is_a_file_is_the_cache_write_row() {
    let body = b"a pack".to_vec();
    let digest = digest_of(&body);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(body))]);
    let dir = TempDir::new();
    let file = dir.path().join("cache");
    std::fs::write(&file, b"not a directory").unwrap();
    let source = source(server.port());

    let m = message(load(&policy(&file), &source, &digest));
    assert!(m.starts_with(&cannot_write(&source)), "{m}");
    assert_eq!(std::fs::read(&file).unwrap(), b"not a directory");
}

/// A cache whose `sha256` directory is a symlink out of the cache root:
/// the load and the pull refuse it before they read, remove or write
/// anything there, and before any request.
#[cfg(unix)]
#[test]
fn a_cache_that_leads_outside_its_root_is_refused() {
    let body = b"a pack".to_vec();
    let digest = digest_of(&body);
    let m = manifest(&[(PACK_MEDIA_TYPES[0], &digest, body.len())]);
    let server = TestRegistry::start(vec![
        (manifest_path(NAME, "v1"), Reply::ok(m)),
        (blob_path(NAME, &digest), Reply::ok(body)),
    ]);
    let cache = TempDir::new();
    let outside = TempDir::new();
    let hex = digest.trim_start_matches("sha256:").to_string();
    std::fs::write(outside.path().join(&hex), b"garbage").unwrap();
    std::os::unix::fs::symlink(outside.path(), cache.path().join("sha256")).unwrap();
    let source = source(server.port());

    same(
        load(&policy(cache.path()), &source, &digest),
        invalid(format!(
            "{source}: cannot read the pack cache: it leads outside the cache root"
        )),
    );
    assert!(server.seen().is_empty(), "no request");

    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());
    assert_eq!(
        pull(cache.path(), &arg),
        Err(format!(
            "{arg}: cannot read the pack cache: it leads outside the cache root"
        ))
    );
    assert!(server.seen().is_empty(), "no request from the pull either");

    assert_eq!(cached(cache.path()), vec![hex.clone()], "nothing added");
    assert_eq!(
        std::fs::read(outside.path().join(&hex)).unwrap(),
        b"garbage",
        "nothing removed or replaced"
    );
}

/// A read that finds no entry removes nothing: a concurrent fetch may
/// have just renamed a good entry into place. A dangling symlink is an
/// entry the read finds missing.
#[cfg(unix)]
#[test]
fn a_missing_entry_is_not_removed() {
    let digest = digest_of(b"a pack");
    let cache = TempDir::new();
    let entry = cache_entry(cache.path(), &digest);
    std::fs::create_dir_all(entry.parent().unwrap()).unwrap();
    std::os::unix::fs::symlink(cache.path().join("nowhere"), &entry).unwrap();
    let offline = PackPolicy {
        offline: true,
        ..policy(cache.path())
    };
    let source = "gooey://127.0.0.1:1/acme/fx";

    same(
        load(&offline, source, &digest),
        Err(LoadError::NotFound(format!(
            "{source}: {digest} is not in the pack cache, and gooey is offline"
        ))),
    );
    assert!(
        std::fs::symlink_metadata(&entry).is_ok(),
        "the entry was removed"
    );
}

#[test]
fn pull_names_a_layer_whose_bytes_differ() {
    let declared = digest_of(b"a pack");
    let served = b"other bytes".to_vec();
    let m = manifest(&[(PACK_MEDIA_TYPES[0], &declared, 6)]);
    let server = TestRegistry::start(vec![
        (manifest_path(NAME, "v1"), Reply::ok(m)),
        (blob_path(NAME, &declared), Reply::ok(served.clone())),
    ]);
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());
    assert_eq!(
        pull(cache.path(), &arg),
        Err(format!(
            "{arg} has digest {}; the manifest says {declared}",
            digest_of(&served)
        ))
    );
    assert_eq!(cached(cache.path()), Vec::<String>::new());
}

#[test]
fn a_redirect_with_credentials_is_refused() {
    let digest = digest_of(b"a pack");
    let path = blob_path(NAME, &digest);
    let port = free_port();
    for target in [
        format!("http://u:p@127.0.0.1:{port}/moved"),
        format!("http://u@127.0.0.1:{port}/moved"),
        format!("http://:p@127.0.0.1:{port}/moved"),
        "https://u:p@packs.example/x".to_string(),
    ] {
        let server = start_on_port(
            port,
            vec![
                (path.clone(), Reply::redirect(&target)),
                ("/moved".to_string(), Reply::ok(b"a pack")),
            ],
        );
        let cache = TempDir::new();
        let source = source(port);
        let got = load(&policy(cache.path()), &source, &digest);
        same(
            &got,
            &refused(format!(
                "{source}: the server redirected to a URL with credentials; gooey sends none"
            )),
        );
        assert!(!message(got).contains(":p@"), "the Location is not printed");
        let seen = server.seen();
        assert_eq!(paths(&seen), vec![format!("GET {path}")], "{target}");
        no_authorization(&seen);
    }
}

/// One keep-alive answer, then whether the client closed the connection
/// within 3 s.
#[test]
fn no_connection_outlives_a_fetch() {
    let body = b"a pack".to_vec();
    let digest = digest_of(&body);
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let served = body.clone();
    let server = std::thread::spawn(move || {
        let (mut stream, _) = listener.accept().unwrap();
        let mut head = Vec::new();
        let mut byte = [0u8; 1];
        while !head.ends_with(b"\r\n\r\n") {
            if stream.read(&mut byte).unwrap() == 0 {
                return false;
            }
            head.push(byte[0]);
        }
        write!(
            stream,
            "HTTP/1.1 200 OK\r\nContent-Length: {}\r\n\r\n",
            served.len()
        )
        .unwrap();
        stream.write_all(&served).unwrap();
        stream
            .set_read_timeout(Some(Duration::from_secs(3)))
            .unwrap();
        let mut rest = [0u8; 64];
        matches!(stream.read(&mut rest), Ok(0))
    });
    let cache = TempDir::new();
    let source = source(port);
    let url = SourceUrl::parse(&source).unwrap();
    let remote = Remote::new().unwrap();
    remote
        .fetch(&policy(cache.path()), &url, &source, &digest, cache.path())
        .unwrap_or_else(|e| panic!("fetching: {e:?}"));
    assert!(
        server.join().unwrap(),
        "the connection stayed open after the fetch returned"
    );
    drop(remote);
}

/// `BY_HANDLE_FILE_INFORMATION`, for the file ID: std's `file_index` is
/// unstable.
#[cfg(windows)]
#[repr(C)]
#[derive(Default)]
struct ByHandleFileInformation {
    attributes: u32,
    creation: [u32; 2],
    access: [u32; 2],
    write: [u32; 2],
    volume_serial: u32,
    size_high: u32,
    size_low: u32,
    links: u32,
    index_high: u32,
    index_low: u32,
}

#[cfg(windows)]
#[link(name = "kernel32")]
unsafe extern "system" {
    fn GetFileInformationByHandle(
        file: std::os::windows::io::RawHandle,
        info: *mut ByHandleFileInformation,
    ) -> i32;
}

/// The volume and file index that name `file` on its volume.
#[cfg(windows)]
fn file_id(file: &std::fs::File) -> (u32, u32, u32) {
    use std::os::windows::io::AsRawHandle;
    let mut info = ByHandleFileInformation::default();
    // SAFETY: the handle is open for the call, and `info` is a writable
    // BY_HANDLE_FILE_INFORMATION.
    let ok = unsafe { GetFileInformationByHandle(file.as_raw_handle(), &mut info) };
    assert_ne!(ok, 0, "{}", std::io::Error::last_os_error());
    (info.volume_serial, info.index_high, info.index_low)
}

/// On Windows a rename onto an entry another process holds open fails;
/// the fetch then stands on the entry, which reads back with the digest.
/// The entry afterwards is the held file itself, so the fallback ran.
#[cfg(windows)]
#[test]
fn an_entry_held_open_still_fetches() {
    use std::os::windows::fs::OpenOptionsExt;
    const FILE_SHARE_READ: u32 = 1;

    let body = b"a pack".to_vec();
    let digest = digest_of(&body);
    let server = TestRegistry::start(vec![(blob_path(NAME, &digest), Reply::ok(body.clone()))]);
    let cache = TempDir::new();
    let entry = cache_entry(cache.path(), &digest);
    std::fs::create_dir_all(entry.parent().unwrap()).unwrap();
    std::fs::write(&entry, &body).unwrap();
    let held = std::fs::OpenOptions::new()
        .read(true)
        .share_mode(FILE_SHARE_READ)
        .open(&entry)
        .unwrap();
    let source = source(server.port());
    let url = SourceUrl::parse(&source).unwrap();
    let got = Remote::new()
        .unwrap()
        .fetch(&policy(cache.path()), &url, &source, &digest, cache.path())
        .unwrap_or_else(|e| panic!("fetching: {e:?}"));
    assert_eq!(got, entry);
    assert_eq!(
        file_id(&std::fs::File::open(&entry).unwrap()),
        file_id(&held),
        "the entry is still the held file: the rename failed and the fallback stood on it"
    );
    assert_eq!(part_files(entry.parent().unwrap()), Vec::<String>::new());
}
