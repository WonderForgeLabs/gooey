//! What the Web engine's page may run. build.rs includes this file
//! (`#[path]`) to pin the scripts of the page gooey embeds, and main.rs its
//! tests.

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use sha2::{Digest, Sha256};

/// The `script-src` sources that let `html`'s own scripts run and no other:
/// the hash of each inline script, in order. An error when it has none, when
/// one is loaded from an address, or when the page's own copy of the policy
/// (`hosts/web/build.sh` writes it) does not name the same ones: then the
/// page was changed after it was built, and would run nothing.
///
/// An inline event handler gets no source, as in the page's own copy, and
/// so does not run.
pub fn sources(html: &str) -> Result<String, String> {
    let lower = html.to_ascii_lowercase();
    let mut hashes = Vec::new();
    let mut at = 0;
    while let Some(tag) = lower[at..].find("<script").map(|i| at + i) {
        at = tag + "<script".len();
        // `<scripts>` is another element.
        if !lower[at..].starts_with(|c: char| c.is_ascii_whitespace() || c == '/' || c == '>') {
            continue;
        }
        let end = |what: &str, from: usize| {
            lower[from..]
                .find(what)
                .map(|i| from + i)
                .ok_or_else(|| format!("a <script> with no {what}"))
        };
        let open = end(">", at)?;
        if has_src(&lower[at..open]) {
            return Err("a <script> loaded from an address, which the page cannot reach".into());
        }
        let close = end("</script", open)?;
        let hash = STANDARD.encode(Sha256::digest(&html[open + 1..close]));
        hashes.push(format!("'sha256-{hash}'"));
        at = close;
    }
    if hashes.is_empty() {
        return Err("no script".into());
    }
    let sources = hashes.join(" ");
    if !own_policy(html, &lower).contains(&format!("script-src {sources};")) {
        return Err(format!(
            "scripts its own policy does not name: that needs \"script-src {sources}\""
        ));
    }
    Ok(sources)
}

/// Whether a tag's attributes, in lower case, have a `src`. A name that only
/// ends in it (`data-src`) is not one.
fn has_src(attributes: &str) -> bool {
    attributes.match_indices("src").any(|(i, name)| {
        let before = attributes[..i].chars().next_back();
        let after = attributes[i + name.len()..].trim_start();
        before.is_some_and(|c| c.is_ascii_whitespace() || c == '/' || c == '"' || c == '\'')
            && (after.is_empty() || after.starts_with(['=', '/']))
    })
}

/// The page's own copy of the policy: its `<meta http-equiv>`, which comes
/// before every script, so no script's text can pass for it. Empty when
/// there is none.
fn own_policy<'a>(html: &'a str, lower: &str) -> &'a str {
    let head = lower.find("<script").unwrap_or(lower.len());
    let Some(tag) = lower[..head].find("<meta http-equiv=\"content-security-policy\"") else {
        return "";
    };
    let end = lower[tag..head].find('>').map_or(head, |i| tag + i);
    &html[tag..end]
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The Content Security Policy specification's own example.
    const HELLO: &str = "alert('Hello, world.');";
    const HELLO_HASH: &str = "'sha256-qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng='";

    fn page(sources: &str, body: &str) -> String {
        format!(
            r#"<!doctype html><head><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src {sources}; img-src data:"></head><body>{body}</body>"#
        )
    }

    #[test]
    fn a_script_is_named_by_its_hash() {
        for body in [
            format!("<script>{HELLO}</script>"),
            format!("<SCRIPT type=\"text/javascript\">{HELLO}</SCRIPT >"),
            format!("<scripts>x</scripts><script>{HELLO}</script>"),
            format!("<script data-src=\"a\" srcs>{HELLO}</script>"),
        ] {
            assert_eq!(
                sources(&page(HELLO_HASH, &body)).as_deref(),
                Ok(HELLO_HASH),
                "{body}"
            );
        }
    }

    #[test]
    fn every_script_is_named() {
        // printf 'a("<script>")' | openssl dgst -sha256 -binary | base64
        let other = "'sha256-fpMBnoN1XDwj/C7B8NfNYOi9VtHA9r13CCKyjspc5MI='";
        let both = format!("{HELLO_HASH} {other}");
        let body = format!("<script>{HELLO}</script><p><script>a(\"<script>\")</script>");
        assert_eq!(sources(&page(&both, &body)), Ok(both));
        // The page's own policy names one of the two.
        assert!(sources(&page(HELLO_HASH, &body)).is_err());
    }

    #[test]
    fn a_page_its_own_policy_would_not_run_is_an_error() {
        for (sources_, body) in [
            (HELLO_HASH, "<script>alert('Hello, World.');</script>"),
            (
                "'unsafe-inline'",
                "<script>alert('Hello, world.');</script>",
            ),
            (HELLO_HASH, "<p>no script"),
            (HELLO_HASH, "<script src=\"a.js\"></script>"),
            (HELLO_HASH, "<script>alert('Hello, world.');"),
            (HELLO_HASH, "<script"),
            (HELLO_HASH, "<script type=\"module\"src='a.js'></script>"),
            // Its own text naming the hash is not the page's policy naming it.
            (
                "'none'",
                "<!-- script-src 'sha256-qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng='; --><script>alert('Hello, world.');</script>",
            ),
        ] {
            assert!(sources(&page(sources_, body)).is_err(), "{body}");
        }
    }
}
