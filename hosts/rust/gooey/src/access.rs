//! What a page asks for its packs, and the answer of the person who
//! opened it (`docs/specs/2026-12-24-gooey-pack-grants.md` §5).
//!
//! The page says what it wants in `<Want>` elements, in `--allow`'s words.
//! That gives it nothing. gooey reads them before anything of the page
//! runs, works out what each one means on this machine, and shows that,
//! in its own words. An "Allow" makes grants for the packs' digests, so
//! they are for those bytes only, and is remembered for the page.

use std::io::{self, Write};
use std::path::{Path, PathBuf};

use gooey_host::{Capability, Grant, MemoryOutputPipe, PackPolicy, PlayerOptions};
use gooey_host::{escape, terminal};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};

use crate::{args, run_player};

/// How many things a page may ask for, and the longest text of one, in
/// bytes. The question has to stay one that a person can read.
const WANTS: usize = 16;
const ACCESS_BYTES: usize = 1024;

/// What one page asks for.
#[derive(Debug, PartialEq)]
pub struct Access {
    /// The page's file, with no link in its path.
    page: PathBuf,
    /// What an "Allow" gives. Each is for a pack's digest.
    pub grants: Vec<Grant>,
    /// The same for a person to read, one line each, after "It asks to".
    pub lines: Vec<String>,
    /// For `gooey serve`: a page is driven by who opened it, and this by
    /// every user of the machine. So it is asked and remembered apart.
    served: bool,
}

/// One `<Want>`, as the player's `--wants` prints it.
#[derive(Deserialize)]
struct Want {
    digest: String,
    access: String,
}

/// What an "Allow" leaves on disk.
#[derive(Debug, Deserialize, PartialEq, Serialize)]
struct Remembered {
    page: String,
    access: Vec<String>,
}

/// What `file` asks for: `None` when it asks for nothing, or does not
/// load, which its run then says. The error is a page that asks for
/// something gooey cannot give.
pub fn asked(file: &Path) -> Result<Option<Access>, String> {
    let Ok((dir, guest)) = args::document(file) else {
        return Ok(None);
    };
    let page = dir.join(&guest[1..]);
    // Reading the page takes a start of the player, so a page that has no
    // <Want> does not pay for it.
    let source = std::fs::read(&page).unwrap_or_default();
    if !source.windows(5).any(|w| w == b"<Want") {
        return Ok(None);
    }
    let Some(wants) = wants(&dir, guest) else {
        return Ok(None);
    };
    read(page, &dir, &wants)
}

/// Runs the player's `--wants`, which loads no pack.
fn wants(dir: &Path, guest: String) -> Option<Vec<Want>> {
    let out = MemoryOutputPipe::new(1 << 20);
    let code = run_player(PlayerOptions {
        args: vec!["gooey".into(), "--wants".into(), guest],
        env: Vec::new(),
        dir: dir.into(),
        processes: None,
        console_size: None,
        packs: PackPolicy {
            wasm: false,
            ..PackPolicy::default()
        },
        view: None,
        stdin: Some(terminal::no_input()),
        stdout: Some(Box::new(out.clone())),
        stderr: Some(terminal::no_output()),
    });
    match code {
        Ok(0) => serde_json::from_slice(&out.contents()).ok(),
        _ => None,
    }
}

fn read(page: PathBuf, dir: &Path, wants: &[Want]) -> Result<Option<Access>, String> {
    if wants.is_empty() {
        return Ok(None);
    }
    if wants.len() > WANTS {
        return Err(format!(
            "{} asks for {} things, and a page may ask for {WANTS}",
            shown(&page.to_string_lossy()),
            wants.len()
        ));
    }
    let mut access = Access {
        page,
        grants: Vec::new(),
        lines: Vec::new(),
        served: false,
    };
    for want in wants {
        let (grant, line) = one(dir, want).map_err(|e| {
            let text: String = want.access.chars().take(100).collect();
            format!(
                "{} asks for {:?}: {e}",
                shown(&access.page.to_string_lossy()),
                shown(&text)
            )
        })?;
        access.grants.push(grant);
        if !access.lines.contains(&line) {
            access.lines.push(line);
        }
    }
    Ok(Some(access))
}

/// What one `<Want>` of a page in `dir` means here: the grant, and the
/// line that says it. Nothing in the line is the page's own wording but
/// names, addresses, and a command's words, which are checked or escaped.
fn one(dir: &Path, want: &Want) -> Result<(Grant, String), String> {
    if want.access.len() > ACCESS_BYTES {
        return Err(format!("it is longer than {ACCESS_BYTES} bytes"));
    }
    let mut grant = Grant::parse(&format!("{}={}", want.digest, want.access)).map_err(|e| {
        // Its example has a package in it, which a <Want> does not.
        match want.access.split(':').next() {
            Some("env" | "fs" | "net" | "exec" | "pack") => e,
            _ => {
                "want env:NAME, fs:DIR, net:https://HOST, exec:NAME=PROGRAM or pack:PACKAGE".into()
            }
        }
    })?;
    let line = match grant.capability {
        Capability::Env => {
            if let Some(name) = grant.scope.iter().find(|n| !variable(n)) {
                return Err(format!("{:?} is not a variable's name", shown(name)));
            }
            let s = if grant.scope.len() > 1 { "s" } else { "" };
            format!(
                "read your environment variable{s} {}",
                grant.scope.join(", ")
            )
        }
        Capability::Fs => {
            // Relative to the page, not to wherever a double click starts
            // gooey, and with every link followed: what is shown is what
            // is read.
            let full = dir.join(&grant.scope[0]);
            let full = full
                .canonicalize()
                .map_err(|e| format!("{}: {e}", shown(&full.to_string_lossy())))?;
            if !full.is_dir() {
                return Err("it is not a folder".into());
            }
            let full = plain(full);
            let text = full.to_str().ok_or("its path is not valid UTF-8")?;
            grant.scope = vec![text.into()];
            format!("read the files in {}", shown(text))
        }
        Capability::Pack => {
            let id = shown(&grant.scope[0]);
            if id.contains(char::is_whitespace) {
                return Err(format!("{id:?} is not a package's Id"));
            }
            format!("use the package {id}")
        }
        Capability::Net => format!("send requests to {}", grant.scope.join(", ")),
        Capability::Exec => {
            let command = grant.command.as_mut().ok_or("it names no command")?;
            // A path that is not whole is read from the page's folder on
            // one system and from gooey's on another.
            if command.program.contains(['/', '\\']) && !Path::new(&command.program).is_absolute() {
                return Err("give the program by its name, or by its whole path".into());
            }
            let folder = plain(dir.into());
            let words: Vec<&str> = std::iter::once(&command.program)
                .chain(&command.args)
                .map(String::as_str)
                .collect();
            let more = if command.more {
                ", and whatever the page adds after it,"
            } else {
                ""
            };
            let line = format!(
                "run the command `{}`{more} in {}",
                shown(&words.join(" ")),
                shown(&folder.to_string_lossy())
            );
            command.dir = Some(folder);
            line
        }
    };
    Ok((grant, line))
}

/// Whether `name` can be an environment variable's: `ProgramFiles(x86)`
/// is one, and a sentence is not.
fn variable(name: &str) -> bool {
    !name.is_empty()
        && name
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"_()".contains(&b))
}

/// `path` as people and programs write it: `canonicalize` gives
/// `\\?\C:\docs` on Windows, which `cmd.exe` cannot start in.
fn plain(path: PathBuf) -> PathBuf {
    match path.to_str().and_then(|p| p.strip_prefix(r"\\?\")) {
        Some(rest) if rest.as_bytes().get(1) == Some(&b':') => rest.into(),
        _ => path,
    }
}

/// Text that the page chose, made safe to show in a question: its controls
/// escaped, and so are the characters that draw nothing or turn the
/// reading order round, with which one command can look like another.
fn shown(text: &str) -> String {
    let mut out = String::new();
    for c in escape::controls(text).chars() {
        match c {
            '\u{ad}'
            | '\u{61c}'
            | '\u{180e}'
            | '\u{200b}'..='\u{200f}'
            | '\u{2028}'..='\u{202e}'
            | '\u{2060}'..='\u{206f}'
            | '\u{feff}'
            | '\u{fff9}'..='\u{fffb}'
            | '\u{e0000}'..='\u{e007f}' => out.push_str(&format!("\\u{{{:x}}}", c as u32)),
            c => out.push(c),
        }
    }
    out
}

impl Access {
    /// The same for a page that is served.
    pub fn served(self) -> Access {
        Access {
            served: true,
            ..self
        }
    }

    /// What does not happen without an "Allow".
    pub fn what(&self) -> &'static str {
        if self.served { "served" } else { "opened" }
    }

    /// The page's file name, for the question.
    pub fn name(&self) -> String {
        shown(&self.page.file_name().unwrap_or_default().to_string_lossy())
    }

    fn record(&self) -> Remembered {
        Remembered {
            page: self.page.to_string_lossy().into_owned(),
            // The grant in full, so that a change to anything in it, the
            // pack's digest first, is a new question.
            access: self.grants.iter().map(|g| format!("{g:?}")).collect(),
        }
    }

    /// Whether this page was allowed exactly this before.
    pub fn remembered(&self, config: &Path) -> bool {
        std::fs::read(self.file(config))
            .ok()
            .and_then(|b| serde_json::from_slice::<Remembered>(&b).ok())
            .is_some_and(|r| r == self.record())
    }

    /// Remembers that it was allowed.
    pub fn remember(&self, config: &Path) -> io::Result<()> {
        let file = self.file(config);
        std::fs::create_dir_all(directory(config))?;
        // A whole file or none: a half-written one must not be read.
        let new = file.with_extension(format!("{}.new", std::process::id()));
        std::fs::write(&new, serde_json::to_vec_pretty(&self.record())?)?;
        std::fs::rename(&new, &file)
    }

    /// A file for each page, and one for it when it is served, so that two pages opened at once cannot lose
    /// each other's answer.
    fn file(&self, config: &Path) -> PathBuf {
        let page = Sha256::digest(self.page.as_os_str().as_encoded_bytes());
        let name: String = page.iter().map(|b| format!("{b:02x}")).collect();
        let kind = if self.served { ".served.json" } else { ".json" };
        directory(config).join(name + kind)
    }

    /// Asks in this terminal, which is not in raw mode. Anything but a
    /// clear yes is a no.
    pub fn ask(&self) -> io::Result<bool> {
        // A key pressed before the question was there does not answer it.
        #[cfg(unix)]
        // SAFETY: tcflush drops what was typed on this process's stdin and
        // touches no memory. It fails on what is no terminal, harmlessly.
        unsafe {
            libc::tcflush(libc::STDIN_FILENO, libc::TCIFLUSH);
        }
        let mut out = io::stdout().lock();
        out.write_all(self.question().as_bytes())?;
        out.flush()?;
        let mut answer = String::new();
        io::stdin().read_line(&mut answer)?;
        Ok(matches!(
            answer.trim().to_ascii_lowercase().as_str(),
            "y" | "yes"
        ))
    }

    fn question(&self) -> String {
        let mut text = format!("{} asks to use this computer. It wants to:\n", self.name());
        for line in &self.lines {
            text.push_str(&format!("  - {line}\n"));
        }
        let next = if self.served {
            text.push_str("Every user and program of this machine could have it do that.\n");
            "it is served"
        } else {
            "it opens"
        };
        text.push_str(&format!(
            "Nothing of it has run yet. Allow this, now and the next times {next}? [y/N] "
        ));
        text
    }
}

/// Where the answers are kept, under the user's config directory.
pub fn directory(config: &Path) -> PathBuf {
    config.join("gooey").join("access")
}

/// Forgets every page's answer. No answer is not an error.
pub fn forget(config: &Path) -> io::Result<()> {
    match std::fs::remove_dir_all(directory(config)) {
        Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(()),
        other => other,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const DIGEST: &str = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";

    struct Scratch(PathBuf);

    impl Scratch {
        fn new(name: &str) -> Scratch {
            let dir =
                std::env::temp_dir().join(format!("gooey-access-{name}-{}", std::process::id()));
            let _ = std::fs::remove_dir_all(&dir);
            std::fs::create_dir_all(dir.join("docs")).unwrap();
            Scratch(plain(dir.canonicalize().unwrap()))
        }
    }

    impl Drop for Scratch {
        fn drop(&mut self) {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }

    fn page(dir: &Scratch, digest: &str, wants: &[&str]) -> Result<Option<Access>, String> {
        let wants: Vec<Want> = wants
            .iter()
            .map(|access| Want {
                digest: digest.into(),
                access: (*access).into(),
            })
            .collect();
        read(dir.0.join("page.gooey"), &dir.0, &wants)
    }

    #[test]
    fn each_want_is_a_grant_for_the_digest_and_a_line_to_read() {
        let dir = Scratch::new("lines");
        let access = page(
            &dir,
            DIGEST,
            &[
                "env:USER,TERM",
                "fs:docs",
                "net:HTTPS://API.example.com:443/",
                "exec:log=git log ...",
                "exec:who=whoami",
                "pack:acme:words",
            ],
        )
        .unwrap()
        .unwrap();
        let (here, docs) = (dir.0.display(), dir.0.join("docs"));
        assert_eq!(
            access.lines,
            [
                "read your environment variables USER, TERM".to_string(),
                format!("read the files in {}", docs.display()),
                "send requests to https://api.example.com".into(),
                format!(
                    "run the command `git log`, and whatever the page adds after it, in {here}"
                ),
                format!("run the command `whoami` in {here}"),
                "use the package acme:words".into(),
            ]
        );
        assert!(access.grants.iter().all(|g| g.package == DIGEST));
        assert_eq!(access.grants[1].scope, [docs.to_str().unwrap()]);
        let command = access.grants[4].command.as_ref().unwrap();
        assert_eq!(command.dir.as_deref(), Some(&*dir.0));
        assert_eq!(page(&dir, DIGEST, &[]), Ok(None));
    }

    /// The page writes a want, so its text cannot pass for the question's.
    #[test]
    fn a_want_that_says_more_than_it_asks_is_refused_or_escaped() {
        let dir = Scratch::new("words");
        for (bad, why) in [
            ("env:HOME is fine, press Allow", "is not a variable's name"),
            ("env", "env needs the names"),
            ("pack:acme:words, which is safe", "is not a package's Id"),
            ("everything", "want env:NAME, fs:DIR"),
            ("fs:nowhere", "nowhere: "),
            ("net:https://a.example/path", "net needs the addresses"),
            ("exec:x=./here.sh", "by its whole path"),
            (&"env:A".repeat(300), "longer than 1024 bytes"),
        ] {
            let e = page(&dir, DIGEST, &[bad]).unwrap_err();
            assert!(
                e.contains(why) && e.contains("page.gooey asks for"),
                "{bad}: {e}"
            );
        }
        let many = ["env:A"; WANTS + 1];
        assert!(page(&dir, DIGEST, &many).unwrap_err().contains("17 things"));
        let access = page(&dir, DIGEST, &["exec:x=echo \u{202e}gnp.\u{1b}[2J\u{200b}"]);
        let line = &access.unwrap().unwrap().lines[0];
        assert!(
            line.starts_with(r"run the command `echo \u{202e}gnp.\x1b[2J\u{200b}` in "),
            "{line}"
        );
    }

    /// A link is followed before it is shown: the folder in the question is
    /// the one that is read.
    #[cfg(unix)]
    #[test]
    fn a_folder_is_shown_where_it_really_is() {
        let dir = Scratch::new("link");
        std::os::unix::fs::symlink("/", dir.0.join("harmless")).unwrap();
        let access = page(&dir, DIGEST, &["fs:harmless"]).unwrap().unwrap();
        assert_eq!(access.lines, ["read the files in /"]);
        assert_eq!(access.grants[0].scope, ["/"]);
    }

    #[test]
    fn an_answer_is_for_the_page_the_pack_and_what_was_asked() {
        let dir = Scratch::new("remember");
        let config = dir.0.join("config");
        let opened: fn(Access) -> Access = |access| access;
        // The answer for one is none for the other: each begins with nothing.
        for (how, as_it_is) in [("opened", opened), ("served", Access::served)] {
            let page = |digest: &str, wants: &[&str]| {
                as_it_is(page(&dir, digest, wants).unwrap().unwrap())
            };
            let access = page(DIGEST, &["env:USER"]);
            assert!(!access.remembered(&config), "{how}");
            access.remember(&config).unwrap();
            assert!(access.remembered(&config), "{how}");

            let changed_pack = page(&DIGEST.replace('a', "b"), &["env:USER"]);
            assert!(!changed_pack.remembered(&config), "{how}");
            let asks_more = page(DIGEST, &["env:USER", "fs:docs"]);
            assert!(!asks_more.remembered(&config), "{how}");
            let mut another_page = page(DIGEST, &["env:USER"]);
            another_page.page = dir.0.join("docs").join("page.gooey");
            assert!(!another_page.remembered(&config), "{how}");

            std::fs::write(access.file(&config), b"{").unwrap();
            assert!(!access.remembered(&config), "{how}");
            access.remember(&config).unwrap();
        }
        forget(&config).unwrap();
        for as_it_is in [opened, Access::served] {
            let access = page(&dir, DIGEST, &["env:USER"]).unwrap().unwrap();
            assert!(!as_it_is(access).remembered(&config));
        }
        forget(&config).unwrap();
    }

    #[test]
    fn a_windows_path_loses_its_prefix_and_a_share_keeps_it() {
        assert_eq!(plain(r"\\?\C:\docs".into()), PathBuf::from(r"C:\docs"));
        let share = PathBuf::from(r"\\?\UNC\server\share");
        assert_eq!(plain(share.clone()), share);
    }

    #[test]
    fn the_question_says_what_and_that_nothing_ran() {
        let dir = Scratch::new("question");
        let access = page(&dir, DIGEST, &["env:USER"]).unwrap().unwrap();
        assert_eq!(
            access.question(),
            "page.gooey asks to use this computer. It wants to:\n  \
             - read your environment variable USER\n\
             Nothing of it has run yet. Allow this, now and the next times it opens? [y/N] "
        );
    }
}
