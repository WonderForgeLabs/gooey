//! Where the page comes from and what it may reach
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surface 3): its address,
//! the protocol handler that serves it, and the check that a URL is the
//! page's own.

use std::borrow::Cow;

use wry::http::header::{CONTENT_SECURITY_POLICY, CONTENT_TYPE};
use wry::http::{Request, Response, StatusCode};

use crate::Page;

/// The custom protocol's name.
pub(crate) const SCHEME: &str = "gooey";

/// The page's address. wry serves a custom protocol on Windows as
/// `http://<scheme>.<host>/`.
#[cfg(windows)]
pub(crate) const URL: &str = "http://gooey.localhost/";
#[cfg(not(windows))]
pub(crate) const URL: &str = "gooey://localhost/";

/// The scheme and authority navigation and IPC must have: the page's.
#[cfg(windows)]
pub(crate) const ORIGIN: (&str, &str) = ("http", "gooey.localhost");
#[cfg(not(windows))]
pub(crate) const ORIGIN: (&str, &str) = ("gooey", "localhost");

/// The authority the handler serves. wry hands it the request as
/// `gooey://localhost/` on every platform.
const AUTHORITY: &str = "localhost";

/// The policy on every response: the page runs `script_src` and reaches
/// nothing. `hosts/web/build.sh` writes the same one into the page.
fn policy(script_src: &str) -> String {
    format!(
        "default-src 'none'; script-src {script_src}; style-src 'unsafe-inline'; \
         img-src data:; connect-src 'none'; frame-src 'none'; form-action 'none'; \
         base-uri 'none'"
    )
}

/// Whether `url`'s scheme and authority are exactly `origin`'s.
pub(crate) fn is_on(url: &str, origin: (&str, &str)) -> bool {
    let Some((scheme, rest)) = url.split_once("://") else {
        return false;
    };
    let end = rest.find(['/', '?', '#']).unwrap_or(rest.len());
    (scheme, &rest[..end]) == origin
}

/// The protocol handler: the page at `/` of `localhost`, 404 for any
/// other path or authority. No file is read.
pub(crate) fn serve(page: Page, request: &Request<Vec<u8>>) -> Response<Cow<'static, [u8]>> {
    let uri = request.uri();
    let ours =
        uri.authority().map(|a| a.as_str()) == Some(AUTHORITY) && matches!(uri.path(), "" | "/");
    let response = Response::builder().header(CONTENT_SECURITY_POLICY, policy(page.script_src));
    let response = if ours {
        response
            .header(CONTENT_TYPE, "text/html; charset=utf-8")
            .body(Cow::Borrowed(page.html.as_bytes()))
    } else {
        response
            .status(StatusCode::NOT_FOUND)
            .body(Cow::Borrowed(&[][..]))
    };
    response.expect("a status and headers of plain ASCII always build")
}

#[cfg(test)]
mod tests {
    use super::*;

    fn get(uri: &str) -> Response<Cow<'static, [u8]>> {
        let request = Request::builder().uri(uri).body(Vec::new()).unwrap();
        let page = Page {
            html: "<!DOCTYPE html><p>page",
            script_src: "'sha256-a+/=' 'sha256-b'",
        };
        serve(page, &request)
    }

    #[test]
    fn the_page_is_served_at_the_root_of_localhost_only() {
        for uri in ["gooey://localhost/", "gooey://localhost"] {
            let page = get(uri);
            assert_eq!(page.status(), StatusCode::OK, "{uri}");
            assert_eq!(page.headers()[CONTENT_TYPE], "text/html; charset=utf-8");
            assert_eq!(&page.body()[..], b"<!DOCTYPE html><p>page");
        }
        for uri in [
            "gooey://localhost/favicon.ico",
            "gooey://localhost/x/y.js",
            "gooey://example.com/",
            "gooey://localhost.example.com/",
            "gooey://localhost:8080/",
            "gooey://user@localhost/",
        ] {
            let response = get(uri);
            assert_eq!(response.status(), StatusCode::NOT_FOUND, "{uri}");
            assert!(response.body().is_empty(), "{uri}");
        }
    }

    #[test]
    fn every_response_carries_the_policy() {
        for uri in ["gooey://localhost/", "gooey://localhost/missing"] {
            assert_eq!(
                get(uri).headers()[CONTENT_SECURITY_POLICY],
                "default-src 'none'; script-src 'sha256-a+/=' 'sha256-b'; \
                 style-src 'unsafe-inline'; img-src data:; connect-src 'none'; \
                 frame-src 'none'; form-action 'none'; base-uri 'none'",
                "{uri}"
            );
        }
    }

    #[test]
    fn only_the_page_s_exact_origin_is_on_it() {
        for (origin, url) in [
            (("gooey", "localhost"), "gooey://localhost/"),
            (("gooey", "localhost"), "gooey://localhost"),
            (("gooey", "localhost"), "gooey://localhost/?a#b"),
            (("http", "gooey.localhost"), "http://gooey.localhost/"),
        ] {
            assert!(is_on(url, origin), "{url}");
        }
        for (origin, url) in [
            (("gooey", "localhost"), "gooey://localhost.example.com/"),
            (("gooey", "localhost"), "gooey://localhost:1/"),
            (("gooey", "localhost"), "gooey://x@localhost/"),
            (("gooey", "localhost"), "GOOEY://localhost/"),
            (("gooey", "localhost"), "http://localhost/"),
            (("gooey", "localhost"), "gooey:localhost"),
            (("gooey", "localhost"), "about:blank"),
            (("gooey", "localhost"), ""),
            (
                ("http", "gooey.localhost"),
                "http://gooey.localhost.example.com/",
            ),
            (("http", "gooey.localhost"), "https://gooey.localhost/"),
            (("http", "gooey.localhost"), "http://gooey.example.com/"),
        ] {
            assert!(!is_on(url, origin), "{url}");
        }
    }

    #[test]
    fn the_url_is_on_the_origin() {
        assert!(is_on(URL, ORIGIN));
    }
}
