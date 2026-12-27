//! Packs' compiled code, kept between runs, because compiling a pack takes
//! seconds.
//!
//! wasmtime has a cache of its own, which is not used: it runs what it
//! reads back, and has no checksum, so one wrong byte on the disk is
//! usually run as machine code. Here each file starts with the sha256 of
//! its name and its code, and a file that does not match is compiled again
//! and replaced.

use std::hash::{DefaultHasher, Hash, Hasher};
use std::io;
use std::path::{Path, PathBuf};
use std::time::SystemTime;

use sha2::{Digest, Sha256};
use wasmtime::Engine;
use wasmtime::component::Component;

/// What the directory may hold, in bytes.
const LIMIT: u64 = 512 << 20;
/// The length of a sha256.
const SUM: usize = 32;

/// A directory of packs' compiled code.
#[derive(Clone, Debug)]
pub struct CompiledPacks {
    dir: PathBuf,
    limit: u64,
}

impl CompiledPacks {
    /// Opens `dir`, making it when it does not exist
    /// ([`crate::remote::default_compiled_dir`]). The checksum finds
    /// damage, not malice: whoever can write there chooses the code this
    /// host runs.
    pub fn open(dir: &Path) -> io::Result<CompiledPacks> {
        std::fs::create_dir_all(dir)?;
        // wasmtime's own cache was here first (#800), and nothing reads it.
        let _ = std::fs::remove_dir_all(dir.join("modules"));
        Ok(CompiledPacks {
            dir: dir.into(),
            limit: LIMIT,
        })
    }

    /// The component `wasm`, whose digest is `digest`: from its kept code
    /// when that is whole, compiled and kept when it is not.
    pub(crate) fn component(
        &self,
        engine: &Engine,
        digest: &str,
        wasm: &[u8],
    ) -> wasmtime::Result<Component> {
        let name = entry(engine, digest);
        if let Some(kept) = self.load(engine, &name) {
            return Ok(kept);
        }
        let component = Component::from_binary(engine, wasm)?;
        // Code that cannot be kept is compiled again in the next run, which
        // is slow and not wrong.
        if let Ok(code) = component.serialize() {
            let _ = self.keep(&name, &code);
        }
        Ok(component)
    }

    fn load(&self, engine: &Engine, name: &str) -> Option<Component> {
        let path = self.dir.join(name);
        let file = std::fs::read(&path).ok()?;
        let (sum, code) = file.split_at_checked(SUM)?;
        if sum != checksum(name, code) {
            return None;
        }
        // SAFETY: these are the bytes `Component::serialize` gave `keep`,
        // for this name, as the checksum shows, from a directory that is the
        // user's own. wasmtime checks that this engine can run them.
        let component = unsafe { Component::deserialize(engine, code) }.ok()?;
        // `prune` removes what was used longest ago.
        let _ = std::fs::File::options()
            .write(true)
            .open(&path)
            .and_then(|f| f.set_modified(SystemTime::now()));
        Some(component)
    }

    /// Writes a file of its own and renames it, so that another gooey never
    /// reads half of one.
    fn keep(&self, name: &str, code: &[u8]) -> io::Result<()> {
        let part = self.dir.join(format!("{name}.{}.new", std::process::id()));
        let kept = std::fs::write(&part, [&checksum(name, code)[..], code].concat())
            .and_then(|()| std::fs::rename(&part, self.dir.join(name)));
        if kept.is_err() {
            let _ = std::fs::remove_file(&part);
        }
        self.prune(name)?;
        kept
    }

    /// Removes the files used longest ago while the directory holds more
    /// than its limit, `name` never. What a gooey that was stopped left
    /// half written goes the same way.
    fn prune(&self, name: &str) -> io::Result<()> {
        let mut files = Vec::new();
        for file in std::fs::read_dir(&self.dir)?.flatten() {
            // One that another gooey has just removed is no reason to stop.
            let Ok(meta) = file.metadata() else { continue };
            let Ok(used) = meta.modified() else { continue };
            if meta.is_file() {
                files.push((used, meta.len(), file));
            }
        }
        let mut held: u64 = files.iter().map(|(_, len, _)| len).sum();
        files.sort_by_key(|(used, ..)| *used);
        for (_, len, file) in files {
            if held <= self.limit {
                break;
            }
            if file.file_name() != name && std::fs::remove_file(file.path()).is_ok() {
                held -= len;
            }
        }
        Ok(())
    }
}

/// The file of a component: its digest, and a hash of all that decides
/// whether `engine` can run the code, wasmtime's version included, so that
/// two versions of gooey do not replace each other's files.
fn entry(engine: &Engine, digest: &str) -> String {
    let mut hasher = DefaultHasher::new();
    engine.precompile_compatibility_hash().hash(&mut hasher);
    // Not in wasmtime's own hash, because code made with another one runs; its
    // memory is then copied at each start.
    engine
        .get_memory_guaranteed_dense_image_size()
        .hash(&mut hasher);
    let hex = digest.strip_prefix("sha256:").unwrap_or(digest);
    format!("{hex}-{:016x}", hasher.finish())
}

/// The sha256 at the start of the file `name`. The name is in it, so that
/// one pack's file is no good as another's.
fn checksum(name: &str, code: &[u8]) -> [u8; SUM] {
    Sha256::new()
        .chain_update(name)
        .chain_update(code)
        .finalize()
        .into()
}

#[cfg(test)]
mod tests {
    use super::*;

    struct Scratch(PathBuf);

    impl Scratch {
        fn new(name: &str) -> Scratch {
            let dir =
                std::env::temp_dir().join(format!("gooey-compiled-{name}-{}", std::process::id()));
            let _ = std::fs::remove_dir_all(&dir);
            Scratch(dir)
        }
    }

    impl Drop for Scratch {
        fn drop(&mut self) {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }

    /// A component that is not the same for each `n`.
    fn wasm(n: u32) -> Vec<u8> {
        wat::parse_str(format!(
            "(component (core module (func (export \"f\") (result i32) i32.const {n})))"
        ))
        .unwrap()
    }

    #[test]
    fn a_component_is_compiled_once_for_every_run() {
        let dir = Scratch::new("once");
        let name = {
            let engine = Engine::default();
            let packs = CompiledPacks::open(&dir.0).unwrap();
            let name = entry(&engine, "sha256:aa");
            assert!(packs.load(&engine, &name).is_none());
            packs.component(&engine, "sha256:aa", &wasm(1)).unwrap();
            name
        };
        // Another run has an engine of its own.
        let engine = Engine::default();
        assert_eq!(entry(&engine, "sha256:aa"), name);
        let packs = CompiledPacks::open(&dir.0).unwrap();
        assert!(packs.load(&engine, &name).is_some());
        for other in [
            wasmtime::Config::new().consume_fuel(true),
            wasmtime::Config::new().memory_guaranteed_dense_image_size(1),
        ] {
            let other = Engine::new(other).unwrap();
            assert_ne!(entry(&other, "sha256:aa"), name);
        }
    }

    #[test]
    fn a_damaged_file_is_not_run_and_is_replaced() {
        let dir = Scratch::new("damaged");
        let engine = Engine::default();
        let packs = CompiledPacks::open(&dir.0).unwrap();
        packs.component(&engine, "sha256:aa", &wasm(1)).unwrap();
        packs.component(&engine, "sha256:bb", &wasm(2)).unwrap();
        let name = entry(&engine, "sha256:aa");
        let path = dir.0.join(&name);
        let whole = std::fs::read(&path).unwrap();
        let mut bad = vec![
            Vec::new(),
            whole[..SUM - 1].to_vec(),
            whole[..whole.len() - 1].to_vec(),
            // Another pack's.
            std::fs::read(dir.0.join(entry(&engine, "sha256:bb"))).unwrap(),
        ];
        // One wrong bit, from the checksum to the last byte.
        for i in 0..16 {
            let mut one = whole.clone();
            one[i * (whole.len() - 1) / 15] ^= 1;
            bad.push(one);
        }
        for (i, bad) in bad.iter().enumerate() {
            std::fs::write(&path, bad).unwrap();
            assert!(packs.load(&engine, &name).is_none(), "damage {i} is run");
            packs.component(&engine, "sha256:aa", &wasm(1)).unwrap();
            assert!(packs.load(&engine, &name).is_some(), "damage {i} stays");
        }
    }

    #[test]
    fn the_file_used_longest_ago_makes_room() {
        let dir = Scratch::new("room");
        let engine = Engine::default();
        let mut packs = CompiledPacks::open(&dir.0).unwrap();
        let names = ["sha256:aa", "sha256:bb", "sha256:cc"].map(|d| entry(&engine, d));
        let age = |name: &str, seconds| {
            let file = std::fs::File::options().write(true).open(dir.0.join(name));
            let then = SystemTime::now() - std::time::Duration::from_secs(seconds);
            file.unwrap().set_modified(then).unwrap();
        };
        packs.component(&engine, "sha256:aa", &wasm(1)).unwrap();
        packs.component(&engine, "sha256:bb", &wasm(2)).unwrap();
        age(&names[0], 200);
        age(&names[1], 100);
        // Used again, so the other one is now the older.
        packs.component(&engine, "sha256:aa", &wasm(1)).unwrap();
        let one = std::fs::metadata(dir.0.join(&names[0])).unwrap().len();
        packs.limit = one * 5 / 2;
        packs.component(&engine, "sha256:cc", &wasm(3)).unwrap();
        assert_eq!(
            names.clone().map(|n| dir.0.join(n).exists()),
            [true, false, true]
        );
        // The new one stays, however little room there is.
        packs.limit = 0;
        packs.component(&engine, "sha256:bb", &wasm(2)).unwrap();
        assert_eq!(names.map(|n| dir.0.join(n).exists()), [false, true, false]);
    }

    #[test]
    fn what_wasmtimes_own_cache_left_is_removed() {
        let dir = Scratch::new("left");
        let left = dir.0.join("modules").join("wasmtime-52.0.0");
        std::fs::create_dir_all(&left).unwrap();
        std::fs::write(left.join("an-entry"), "code").unwrap();
        let engine = Engine::default();
        let packs = CompiledPacks::open(&dir.0).unwrap();
        packs.component(&engine, "sha256:aa", &wasm(1)).unwrap();
        CompiledPacks::open(&dir.0).unwrap();
        assert!(!dir.0.join("modules").exists());
        assert!(packs.load(&engine, &entry(&engine, "sha256:aa")).is_some());
    }

    #[test]
    fn a_directory_that_cannot_be_made_is_an_error() {
        let dir = Scratch::new("no-dir");
        std::fs::create_dir_all(&dir.0).unwrap();
        let file = dir.0.join("a-file");
        std::fs::write(&file, "").unwrap();
        assert!(CompiledPacks::open(&file.join("compiled")).is_err());
    }
}
