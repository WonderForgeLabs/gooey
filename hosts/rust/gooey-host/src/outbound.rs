//! `wasi:http/outgoing-handler` for packs: a request goes out only to an
//! origin the pack's package was granted
//! (`docs/specs/2026-12-24-gooey-pack-grants.md` §4.3). Every request is
//! decided, so a redirect is too: the host follows none, and a pack that
//! follows one makes another request.

use std::sync::{Arc, OnceLock};
use std::time::{Duration, Instant};

use http_body_util::BodyExt;
use reqwest::Url;
use wasmtime_wasi_http::{
    Error, RequestOptions, WasiBody, WasiHttpHooks, default_send_request_with_tls_config,
};

use crate::grants::{Capability, Gate, Package};

/// `scheme://host[:port]`, as a URL writes it: the host in lower case, a
/// default port left out. `None` for a text that is more than an origin, or
/// whose scheme is not http or https.
pub(crate) fn origin(text: &str) -> Option<String> {
    let url = Url::parse(text).ok()?;
    let bare = matches!(url.scheme(), "http" | "https")
        && url.path() == "/"
        && url.query().is_none()
        && url.fragment().is_none()
        && url.username().is_empty()
        && url.password().is_none()
        && !text.contains('@');
    bare.then(|| url.origin().ascii_serialization())
}

/// What decides and sends one instance's requests.
pub(crate) struct Outbound {
    pub package: Package,
    pub gate: Gate,
    /// When the event call must end. `None` in a call the page waits for,
    /// which sends nothing.
    pub due: Option<Instant>,
}

impl Outbound {
    /// The request with its authority as the policy was shown it, or why it
    /// does not go.
    fn decide(&self, request: http::Request<WasiBody>) -> Result<http::Request<WasiBody>, Error> {
        if self.due.is_none() {
            return Err(Error::HttpRequestDenied);
        }
        let (mut parts, body) = request.into_parts();
        let mut uri = parts.uri.into_parts();
        let (Some(scheme), Some(authority)) = (&uri.scheme, &uri.authority) else {
            return Err(Error::HttpRequestUriInvalid);
        };
        // What is decided is what is connected to: the address is taken
        // from the origin that was asked about, not read a second time by
        // another parser.
        let asked = origin(&format!("{scheme}://{authority}/"));
        let asked = asked.ok_or(Error::HttpRequestUriInvalid)?;
        if !self
            .gate
            .allows(&self.package, Capability::Net, Some(&asked))
        {
            return Err(Error::HttpRequestDenied);
        }
        let (_, address) = asked.split_once("://").expect("an origin has a scheme");
        uri.authority = Some(address.parse().map_err(|_| Error::HttpRequestUriInvalid)?);
        parts.uri = http::Uri::from_parts(uri).map_err(|_| Error::HttpRequestUriInvalid)?;
        Ok(http::Request::from_parts(parts, body))
    }

    /// The pack's timeouts, none longer than the call has left.
    fn options(&self, asked: Option<RequestOptions>) -> RequestOptions {
        let due = self.due.unwrap_or_else(Instant::now);
        let left = due.saturating_duration_since(Instant::now());
        let asked = asked.unwrap_or_default();
        let within = |t: Option<Duration>| Some(t.unwrap_or(left).min(left));
        RequestOptions {
            connect_timeout: within(asked.connect_timeout),
            first_byte_timeout: within(asked.first_byte_timeout),
            between_bytes_timeout: within(asked.between_bytes_timeout),
        }
    }
}

/// The client configuration of every pack's requests, made once: the
/// platform's certificate verifier reads its store.
fn tls() -> Result<Arc<rustls::ClientConfig>, Error> {
    static TLS: OnceLock<Option<Arc<rustls::ClientConfig>>> = OnceLock::new();
    let made = TLS.get_or_init(|| crate::remote::tls_config().ok().map(Arc::new));
    made.clone().ok_or(Error::ConfigurationError)
}

type Io = Box<dyn Future<Output = Result<(), Error>> + Send>;

impl WasiHttpHooks for Outbound {
    fn send_request(
        &mut self,
        request: http::Request<WasiBody>,
        options: Option<RequestOptions>,
        _: Io,
    ) -> Box<dyn Future<Output = Result<(http::Response<WasiBody>, Io), Error>> + Send> {
        let options = self.options(options);
        let request = self.decide(request);
        Box::new(async move {
            let sent = default_send_request_with_tls_config(request?, Some(options), tls()?);
            let (response, io) = sent.await?;
            Ok((response.map(BodyExt::boxed_unsync), Box::new(io) as Io))
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_origin_is_written_one_way() {
        for (text, want) in [
            ("https://API.Example.com", Some("https://api.example.com")),
            ("https://a.example:443/", Some("https://a.example")),
            ("http://a.example:443", Some("http://a.example:443")),
            ("http://127.1", Some("http://127.0.0.1")),
            ("http://[::1]:8080", Some("http://[::1]:8080")),
            ("https://a.example/path", None),
            ("https://a.example?q", None),
            ("https://a.example#f", None),
            ("https://u@a.example", None),
            ("https://@a.example", None),
            ("ftp://a.example", None),
            ("file:///", None),
            ("a.example", None),
            ("", None),
        ] {
            assert_eq!(origin(text).as_deref(), want, "{text}");
        }
    }
}
