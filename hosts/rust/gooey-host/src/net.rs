//! `gooey:host/net` (`hosts/wit/world.wit`): a page's web requests. The
//! player asks for a URL with the hosts the page declared; the host sends
//! the request on a thread of its own and hands the answer over when the
//! player asks for it, so a slow server never stops the page.
//!
//! What a request may reach is the host's rule, on every hop of a
//! redirect: a host the page declares, over https, at a public address.
//! An entry of [`NetPolicy::local`] may also be private, and may be http.
//! A request carries no cookie and no credential.

use std::collections::HashMap;
use std::error::Error as StdError;
use std::net::{IpAddr, Ipv4Addr, Ipv6Addr, SocketAddr};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use reqwest::Url;
use reqwest::dns::{Addrs, Name, Resolve, Resolving};

use crate::player::gooey::host::net::Host;
use crate::remote::{chain, tls_config};

/// The most one response's body may hold; what is past it is cut off.
const BODY_BYTES: usize = 4 << 20;
/// The requests one page may have under way.
const AT_ONCE: usize = 8;
const REDIRECTS: usize = 5;
const CONNECT: Duration = Duration::from_secs(10);
const WHOLE: Duration = Duration::from_secs(30);

/// What the host lets a page's requests reach. The default is nothing.
#[derive(Clone, Debug, Default)]
pub struct NetPolicy {
    /// Whether a page may send requests at all.
    pub on: bool,
    /// The hosts that may be private or loopback addresses and may be
    /// asked over http, each `host` or `host:port`. A page still has to
    /// declare them.
    pub local: Vec<String>,
}

/// The state `gooey:host/net` needs.
pub struct NetHost {
    policy: Arc<NetPolicy>,
    next: u32,
    /// Each request under way or answered and not yet taken.
    answers: Arc<Mutex<HashMap<u32, Option<String>>>>,
}

impl NetHost {
    pub fn new(policy: NetPolicy) -> NetHost {
        NetHost {
            policy: Arc::new(policy),
            next: 0,
            answers: Arc::default(),
        }
    }
}

impl Host for NetHost {
    fn start(&mut self, request: String) -> u32 {
        self.next = self.next.wrapping_add(1);
        let id = self.next;
        let busy = {
            let mut answers = self.answers.lock().unwrap();
            let busy = answers.values().filter(|a| a.is_none()).count() >= AT_ONCE;
            answers.insert(id, None);
            busy
        };
        let (policy, answers) = (self.policy.clone(), self.answers.clone());
        let put = move |answer: Result<Answer, String>| {
            answers.lock().unwrap().insert(id, Some(json(answer)));
        };
        if busy {
            put(Err(format!("{AT_ONCE} requests are already under way")));
            return id;
        }
        let failed = put.clone();
        let spawned = std::thread::Builder::new()
            .name("gooey-net".into())
            .spawn(move || put(fetch(&policy, &request)));
        if let Err(e) = spawned {
            failed(Err(format!("cannot start a request: {e}")));
        }
        id
    }

    fn take(&mut self, id: u32) -> Vec<String> {
        let mut answers = self.answers.lock().unwrap();
        match answers.get(&id) {
            Some(None) => Vec::new(),
            Some(Some(_)) => answers.remove(&id).flatten().into_iter().collect(),
            None => vec![json(Err("no such request".into()))],
        }
    }
}

struct Answer {
    status: u16,
    body: String,
}

fn json(answer: Result<Answer, String>) -> String {
    match answer {
        Ok(a) => serde_json::json!({"status": a.status, "body": a.body}),
        Err(e) => serde_json::json!({"error": e}),
    }
    .to_string()
}

/// Whether `entry`, `host` or `host:port`, names `url`'s host and port. An
/// entry with no port is the scheme's own.
fn names(entry: &str, url: &Url) -> bool {
    let Some(host) = url.host_str() else {
        return false;
    };
    let port = url.port_or_known_default();
    let bare = url.port().is_none() && entry.eq_ignore_ascii_case(host);
    bare || port.is_some_and(|p| entry.eq_ignore_ascii_case(&format!("{host}:{p}")))
}

/// Whether the policy's `local` names `url`: with no port, any port.
fn is_local(policy: &NetPolicy, url: &Url) -> bool {
    policy
        .local
        .iter()
        .any(|e| names(e, url) || url.host_str().is_some_and(|h| e.eq_ignore_ascii_case(h)))
}

/// Why `url` may not be asked, or `Ok`. A host name's address is checked
/// when it is resolved ([`Public`]).
fn allowed(policy: &NetPolicy, hosts: &[String], url: &Url) -> Result<(), String> {
    let host = url.host_str().unwrap_or_default();
    if !url.username().is_empty() || url.password().is_some() {
        return Err("the URL holds a user name or a password; gooey sends none".into());
    }
    if !hosts.iter().any(|e| names(e, url)) {
        return Err(format!(
            "this page does not say that it uses {host}; add it to Hosts in the page's net <Package>"
        ));
    }
    let local = is_local(policy, url);
    match url.scheme() {
        "https" => {}
        "http" if local => {}
        "http" => return Err(format!("{host} is asked over http; gooey asks over https")),
        s => return Err(format!("gooey asks over https, not {s}")),
    }
    let ip = host.trim_matches(['[', ']']).parse::<IpAddr>();
    if !local && ip.is_ok_and(|ip| !is_public(ip)) {
        return Err(not_public(host));
    }
    Ok(())
}

fn not_public(host: &str) -> String {
    format!(
        "{host} is on this computer or a private network; list it in GOOEY_ALLOW_HOSTS to let \
         pages reach it"
    )
}

/// Whether `ip` is an address of the public internet.
fn is_public(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(a) => is_public_v4(a),
        IpAddr::V6(a) => is_public_v6(a),
    }
}

fn is_public_v4(a: Ipv4Addr) -> bool {
    let [x, y, z, _] = a.octets();
    !(x == 0
        || x == 10
        || x == 127
        || (x == 100 && (64..128).contains(&y))
        || (x == 169 && y == 254)
        || (x == 172 && (16..32).contains(&y))
        || (x == 192 && y == 0 && (z == 0 || z == 2))
        || (x == 192 && y == 88 && z == 99)
        || (x == 192 && y == 168)
        || (x == 198 && (y == 18 || y == 19))
        || (x == 198 && y == 51 && z == 100)
        || (x == 203 && y == 0 && z == 113)
        || x >= 224)
}

/// Global unicast only, without the ranges that lead to an IPv4 address
/// (6to4, Teredo) or to nowhere (documentation). An IPv4 address written
/// as IPv6 is judged as the IPv4 address it is.
fn is_public_v6(a: Ipv6Addr) -> bool {
    if let Some(v4) = a.to_ipv4_mapped() {
        return is_public_v4(v4);
    }
    let s = a.segments();
    if s[..6] == [0x64, 0xff9b, 0, 0, 0, 0] {
        let [w, x] = s[6].to_be_bytes();
        let [y, z] = s[7].to_be_bytes();
        return is_public_v4(Ipv4Addr::new(w, x, y, z));
    }
    s[0] & 0xe000 == 0x2000 && s[0] != 0x2002 && !(s[0] == 0x2001 && (s[1] == 0 || s[1] == 0xdb8))
}

/// The resolver: a name that leads to any address off the public internet
/// resolves to nothing, unless the policy lists it. The connection is made
/// to the addresses checked here, so a name cannot change between the
/// check and the use.
struct Public {
    policy: Arc<NetPolicy>,
}

impl Resolve for Public {
    fn resolve(&self, name: Name) -> Resolving {
        let host = name.as_str().to_string();
        let local = self
            .policy
            .local
            .iter()
            .any(|e| e.split(':').next().unwrap_or(e).eq_ignore_ascii_case(&host));
        Box::pin(async move {
            let found: Vec<SocketAddr> =
                tokio::net::lookup_host((host.as_str(), 0)).await?.collect();
            if !local && found.iter().any(|a| !is_public(a.ip())) {
                return Err(not_public(&host).into());
            }
            Ok(Box::new(found.into_iter()) as Addrs)
        })
    }
}

/// A redirect the rules refuse, with the reason.
#[derive(Debug)]
struct Refused(String);

impl std::fmt::Display for Refused {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.0)
    }
}

impl StdError for Refused {}

fn fetch(policy: &Arc<NetPolicy>, request: &str) -> Result<Answer, String> {
    if !policy.on {
        return Err("this gooey is offline, or lets no page use the network".into());
    }
    let request: serde_json::Value =
        serde_json::from_str(request).map_err(|e| format!("a bad request: {e}"))?;
    let url = request["url"].as_str().unwrap_or_default();
    let url = Url::parse(url).map_err(|e| format!("{url}: {e}"))?;
    let hosts: Vec<String> = request["hosts"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|h| h.as_str().map(str::to_owned))
        .collect();
    allowed(policy, &hosts, &url)?;

    let rules = (policy.clone(), hosts);
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|e| format!("cannot start a request: {e}"))?;
    runtime.block_on(async {
        let client = reqwest::Client::builder()
            .tls_backend_preconfigured(tls_config().map_err(|e| e.to_string())?)
            .no_proxy()
            .user_agent(concat!("gooey/", env!("CARGO_PKG_VERSION")))
            .connect_timeout(CONNECT)
            .timeout(WHOLE)
            .dns_resolver(Arc::new(Public {
                policy: policy.clone(),
            }))
            .redirect(reqwest::redirect::Policy::custom(move |attempt| {
                if attempt.previous().len() > REDIRECTS {
                    return attempt.error(Refused("too many redirects".into()));
                }
                match allowed(&rules.0, &rules.1, attempt.url()) {
                    Ok(()) => attempt.follow(),
                    Err(e) => attempt.error(Refused(format!("redirected: {e}"))),
                }
            }))
            .build()
            .map_err(|e| chain(&e))?;
        let mut response = client.get(url).send().await.map_err(|e| chain(&e))?;
        let status = response.status().as_u16();
        let mut body = Vec::new();
        while let Some(chunk) = response.chunk().await.map_err(|e| chain(&e))? {
            let room = BODY_BYTES - body.len();
            body.extend_from_slice(&chunk[..chunk.len().min(room)]);
            if body.len() == BODY_BYTES {
                break;
            }
        }
        Ok(Answer {
            status,
            body: String::from_utf8_lossy(&body).into_owned(),
        })
    })
}

#[cfg(test)]
mod tests {
    use std::io::{Read, Write};
    use std::net::TcpListener;
    use std::time::Instant;

    use super::*;

    fn policy(local: &[&str]) -> NetPolicy {
        NetPolicy {
            on: true,
            local: local.iter().map(|s| s.to_string()).collect(),
        }
    }

    /// Sends one request through the import and waits for its answer.
    fn ask(policy: NetPolicy, url: &str, hosts: &[&str]) -> serde_json::Value {
        let mut host = NetHost::new(policy);
        let id = host.start(serde_json::json!({"url": url, "hosts": hosts}).to_string());
        let end = Instant::now() + Duration::from_secs(20);
        while Instant::now() < end {
            if let Some(answer) = host.take(id).pop() {
                return serde_json::from_str(&answer).unwrap();
            }
            std::thread::sleep(Duration::from_millis(5));
        }
        panic!("no answer for {url}");
    }

    /// A server on this machine that answers every request with `reply`.
    fn serve(reply: String) -> String {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let at = listener.local_addr().unwrap().to_string();
        std::thread::spawn(move || {
            for stream in listener.incoming() {
                let mut stream = stream.unwrap();
                let _ = stream.read(&mut [0; 4096]);
                let _ = stream.write_all(reply.as_bytes());
            }
        });
        at
    }

    fn ok(body: &str) -> String {
        format!(
            "HTTP/1.1 200 OK\r\ncontent-length: {}\r\nconnection: close\r\n\r\n{body}",
            body.len()
        )
    }

    #[test]
    fn a_listed_local_host_answers() {
        let at = serve(ok("42"));
        let got = ask(policy(&[&at]), &format!("http://{at}/price"), &[&at]);
        assert_eq!(got, serde_json::json!({"status": 200, "body": "42"}));
    }

    #[test]
    fn what_the_rules_refuse() {
        let at = serve(ok("secret"));
        let url = format!("http://{at}/");
        for (policy, url, hosts, want) in [
            (
                NetPolicy::default(),
                url.as_str(),
                vec![at.as_str()],
                "offline",
            ),
            (
                policy(&[&at]),
                &url,
                vec![],
                "does not say that it uses 127.0.0.1",
            ),
            (policy(&[]), &url, vec![&at], "over http"),
            (
                policy(&[]),
                "https://127.0.0.1/",
                vec!["127.0.0.1"],
                "private network",
            ),
            (
                policy(&[]),
                "https://[::1]/",
                vec!["[::1]"],
                "private network",
            ),
            (
                policy(&[]),
                "https://localhost/",
                vec!["localhost"],
                "private network",
            ),
            (
                policy(&[]),
                "https://u:p@example.com/",
                vec!["example.com"],
                "password",
            ),
            (
                policy(&[]),
                "ftp://example.com/",
                vec!["example.com"],
                "not ftp",
            ),
        ] {
            let got = ask(policy, url, &hosts)["error"].to_string();
            assert!(
                got.contains(want),
                "{url} with {hosts:?}: {got}, want {want}"
            );
        }
    }

    #[test]
    fn a_redirect_is_judged_like_a_request() {
        let inside = serve(ok("secret"));
        let at = serve(format!(
            "HTTP/1.1 302 Found\r\nlocation: http://{inside}/\r\ncontent-length: 0\r\nconnection: close\r\n\r\n"
        ));
        let got = ask(policy(&[&at]), &format!("http://{at}/"), &[&at, &inside]);
        assert!(got["error"].to_string().contains("redirected: "), "{got}");
        let got = ask(
            policy(&["127.0.0.1"]),
            &format!("http://{at}/"),
            &[&at, &inside],
        );
        assert_eq!(got["body"], "secret");
    }

    #[test]
    fn public_addresses() {
        for (ip, want) in [
            ("8.8.8.8", true),
            ("10.1.2.3", false),
            ("100.64.0.1", false),
            ("169.254.169.254", false),
            ("172.31.0.1", false),
            ("172.32.0.1", true),
            ("192.168.1.1", false),
            ("0.0.0.0", false),
            ("255.255.255.255", false),
            ("::1", false),
            ("::ffff:10.0.0.1", false),
            ("::ffff:8.8.8.8", true),
            ("64:ff9b::a00:1", false),
            ("2002:a00:1::", false),
            ("fc00::1", false),
            ("fe80::1", false),
            ("2606:4700::1111", true),
        ] {
            assert_eq!(is_public(ip.parse().unwrap()), want, "{ip}");
        }
    }
}
