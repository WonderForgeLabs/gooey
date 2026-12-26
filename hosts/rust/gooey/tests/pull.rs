//! `gooey pull` and `--offline`, with the built binary against the test
//! registry server (`docs/specs/2026-12-22-gooey-pack-registry.md`).
#![cfg(target_os = "linux")]

use std::path::{Path, PathBuf};
use std::process::{Command, Output, Stdio};
use std::sync::atomic::{AtomicUsize, Ordering};

#[allow(dead_code)]
#[path = "../../gooey-host/tests/support/registry.rs"]
mod registry;

use registry::{Reply, TestRegistry, blob_path, digest_of, manifest, manifest_path};

const PACK_TYPE: &str = "application/vnd.gooey.pack.v1+wasm";
const NAME: &str = "acme/fx";

/// A new empty directory, removed when dropped.
struct TempDir(PathBuf);

impl TempDir {
    fn new() -> TempDir {
        static N: AtomicUsize = AtomicUsize::new(0);
        let n = N.fetch_add(1, Ordering::Relaxed);
        let dir = std::env::temp_dir().join(format!("gooey-pull-{}-{n}", std::process::id()));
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

/// `gooey` with `args`, a fresh cache in `cache`, and `env` set.
fn gooey(cache: &Path, env: &[(&str, &str)], args: &[&str]) -> Output {
    let mut cmd = Command::new(env!("CARGO_BIN_EXE_gooey"));
    cmd.args(args)
        .current_dir(env!("CARGO_MANIFEST_DIR"))
        .env_remove("GOOEY_OFFLINE")
        .env_remove("GOOEY_INSECURE_REGISTRIES")
        .env_remove("GOOEY_PACK_STORES")
        .env("XDG_CACHE_HOME", cache)
        .stdin(Stdio::null());
    for (k, v) in env {
        cmd.env(k, v);
    }
    cmd.output().unwrap()
}

fn stdout(out: &Output) -> String {
    String::from_utf8_lossy(&out.stdout).into_owned()
}

fn stderr(out: &Output) -> String {
    String::from_utf8_lossy(&out.stderr).into_owned()
}

/// A server holding `blob` as `acme/fx:v1`, and the blob's digest.
fn server_with(blob: &[u8]) -> (TestRegistry, String) {
    let digest = digest_of(blob);
    let m = manifest(&[(PACK_TYPE, &digest, blob.len())]);
    let routes = vec![
        (
            manifest_path(NAME, "v1"),
            Reply::ok(m.clone())
                .header("Content-Type", "application/vnd.oci.image.manifest.v1+json")
                .header("Docker-Content-Digest", &digest_of(&m)),
        ),
        (blob_path(NAME, &digest), Reply::ok(blob.to_vec())),
    ];
    (TestRegistry::start(routes), digest)
}

fn want_line(port: u16, digest: &str) -> String {
    format!("Source=\"gooey://127.0.0.1:{port}/{NAME}\" Digest=\"{digest}\"\n")
}

#[test]
fn gooey_pull_prints_the_source_and_digest() {
    let (server, digest) = server_with(b"a pack");
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());
    let out = gooey(&cache.0, &[], &["pull", &arg]);
    assert_eq!(out.status.code(), Some(0), "{}", stderr(&out));
    assert_eq!(stdout(&out), want_line(server.port(), &digest));
}

#[test]
fn gooey_pull_of_a_missing_tag_exits_one() {
    let (server, _) = server_with(b"a pack");
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:nope", server.port());
    let out = gooey(&cache.0, &[], &["pull", &arg]);
    assert_eq!(out.status.code(), Some(1));
    assert_eq!(
        stderr(&out),
        format!("gooey: {arg}: the server answered 404 Not Found for nope\n")
    );
}

/// The registry's own words reach the terminal with their controls escaped:
/// the error names the layer types it was sent.
#[test]
fn gooey_pull_escapes_what_the_server_says() {
    let digest = digest_of(b"a pack");
    let m = manifest(&[("text/\x1b[2J\u{9b}31mhi\nthere", &digest, 6)]);
    let server = TestRegistry::start(vec![(
        manifest_path(NAME, "v1"),
        Reply::ok(m.clone())
            .header("Content-Type", "application/vnd.oci.image.manifest.v1+json")
            .header("Docker-Content-Digest", &digest_of(&m)),
    )]);
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());
    let out = gooey(&cache.0, &[], &["pull", &arg]);
    assert_eq!(out.status.code(), Some(1));
    let err = stderr(&out);
    assert!(
        err.ends_with("its layers are: text/\\x1b[2J\\u009b31mhi\\x0athere\n"),
        "{err:?}"
    );
}

/// A server whose `acme/fx:v1` manifest answers with `header` as its
/// `Docker-Content-Digest`, and the manifest's own digest.
fn server_with_header(header: &str) -> (TestRegistry, String) {
    let blob = b"a pack";
    let digest = digest_of(blob);
    let m = manifest(&[(PACK_TYPE, &digest, blob.len())]);
    let routes = vec![
        (
            manifest_path(NAME, "v1"),
            Reply::ok(m.clone())
                .header("Content-Type", "application/vnd.oci.image.manifest.v1+json")
                .header("Docker-Content-Digest", header),
        ),
        (blob_path(NAME, &digest), Reply::ok(blob.to_vec())),
    ];
    (TestRegistry::start(routes), digest_of(&m))
}

#[test]
fn gooey_pull_of_a_tag_whose_header_disagrees_exits_one() {
    let other = digest_of(b"other");
    let (server, actual) = server_with_header(&other);
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());
    let out = gooey(&cache.0, &[], &["pull", &arg]);
    assert_eq!(out.status.code(), Some(1));
    assert_eq!(
        stderr(&out),
        format!("gooey: {arg}: the manifest has digest {actual}; the reference says {other}\n")
    );
}

#[test]
fn gooey_pull_of_a_tag_with_a_malformed_header_exits_one() {
    let (server, _) = server_with_header("not-a-digest");
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());
    let out = gooey(&cache.0, &[], &["pull", &arg]);
    assert_eq!(out.status.code(), Some(1));
    // oci-client's `DigestError::MissingAlgorithm`: the header has no `:`.
    assert_eq!(
        stderr(&out),
        format!(
            "gooey: {arg}: the server's Docker-Content-Digest for v1 does not parse: \
             Missing digest algorithm\n"
        )
    );
}

#[test]
fn a_bad_pull_reference_exits_two() {
    let cache = TempDir::new();
    for args in [
        vec!["pull"],
        vec!["pull", "gooey://h/a"],
        vec!["pull", "a", "b"],
        vec!["pull", "--offline", "gooey://h/a:v1"],
        vec!["pull", "gooey://h/a:v1", "--offline"],
    ] {
        let out = gooey(&cache.0, &[], &args);
        assert_eq!(out.status.code(), Some(2), "{args:?}: {}", stderr(&out));
        assert!(stderr(&out).starts_with("gooey: "), "{}", stderr(&out));
    }
}

#[test]
fn gooey_pull_ignores_gooey_offline() {
    let (server, digest) = server_with(b"a pack");
    let cache = TempDir::new();
    let arg = format!("gooey://127.0.0.1:{}/{NAME}:v1", server.port());
    let out = gooey(&cache.0, &[("GOOEY_OFFLINE", "1")], &["pull", &arg]);
    assert_eq!(out.status.code(), Some(0), "{}", stderr(&out));
    assert_eq!(stdout(&out), want_line(server.port(), &digest));
}

/// The fixture pack that `hosts/packs/build.sh` built.
fn fixture() -> Option<Vec<u8>> {
    let Some(dir) = std::env::var_os("GOOEY_PACKS_DIR") else {
        if std::env::var_os("CI").is_some() {
            panic!("GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it");
        }
        eprintln!("skipped: GOOEY_PACKS_DIR is unset; build hosts/packs/build.sh and set it");
        return None;
    };
    Some(std::fs::read(PathBuf::from(dir).join("fixture.wasm")).unwrap())
}

/// A directory holding `page.gooey`, which reaches `source` as `fx`.
fn page(source: &str, digest: &str) -> TempDir {
    let dir = TempDir::new();
    let page = format!(
        r#"<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x" xmlns:fx="acme:fx">
  <Gooey.Packages>
    <Package Id="acme:fx" Mode="wasm" Source="{source}" Digest="{digest}"/>
  </Gooey.Packages>
  <VStack>
    <Text>{{{{fx:Echo `a`}}}}</Text>
  </VStack>
</Gooey>
"#
    );
    std::fs::write(dir.0.join("page.gooey"), page).unwrap();
    dir
}

#[test]
fn gooey_check_fetches_a_remote_pack() {
    let Some(bytes) = fixture() else { return };
    let (server, digest) = server_with(&bytes);
    let source = format!("gooey://127.0.0.1:{}/{NAME}", server.port());
    let dir = page(&source, &digest);
    let cache = TempDir::new();
    let file = dir.0.join("page.gooey");
    let out = gooey(&cache.0, &[], &["--check", file.to_str().unwrap()]);
    assert_eq!(out.status.code(), Some(0), "{}", stderr(&out));
    assert!(
        server.seen().iter().any(|s| s.path.contains("/blobs/")),
        "the pack was not fetched"
    );
}

#[test]
fn an_offline_check_takes_a_pack_from_a_store() {
    let Some(bytes) = fixture() else { return };
    let digest = digest_of(&bytes);
    let store = TempDir::new();
    let entries = store.0.join("sha256");
    std::fs::create_dir(&entries).unwrap();
    std::fs::write(entries.join(&digest["sha256:".len()..]), &bytes).unwrap();
    let dir = page("gooey://packs.example/acme/fx", &digest);
    let cache = TempDir::new();
    let file = dir.0.join("page.gooey");
    let out = gooey(
        &cache.0,
        &[("GOOEY_PACK_STORES", store.0.to_str().unwrap())],
        &["--check", "--offline", file.to_str().unwrap()],
    );
    assert_eq!(out.status.code(), Some(0), "{}", stderr(&out));
}

#[test]
fn an_offline_check_with_an_empty_cache_names_the_source() {
    let source = format!("gooey://127.0.0.1:{}/{NAME}", 1);
    let dir = page(&source, &digest_of(b"x"));
    let cache = TempDir::new();
    let file = dir.0.join("page.gooey");
    let out = gooey(
        &cache.0,
        &[],
        &["--check", "--offline", file.to_str().unwrap()],
    );
    assert_eq!(out.status.code(), Some(1), "{}", stderr(&out));
    let err = stderr(&out);
    assert!(err.contains(&source), "{err}");
    assert!(
        err.contains("is not in the pack cache, and gooey is offline"),
        "{err}"
    );
}
