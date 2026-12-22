//! Packs on a Gooey server (`docs/specs/2026-12-22-gooey-pack-registry.md`),
//! against the in-test registry server in
//! `hosts/rust/gooey-host/tests/support/registry.rs`.

mod support;

use std::io::{Read, Write};
use std::net::TcpStream;

use support::registry::{Reply, TestRegistry};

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
        assert_eq!(e.kind(), std::io::ErrorKind::AddrNotAvailable, "{e}");
    }
}
