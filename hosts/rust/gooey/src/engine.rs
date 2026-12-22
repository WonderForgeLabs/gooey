//! The remembered engine: the picker's "always" answer, one line
//! (`console` or `web`) in `<config dir>/gooey/engine`
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surface 5).
// The console-only build (no `gui`) only forgets; it keeps the rest and
// its tests.
#![cfg_attr(not(feature = "gui"), allow(dead_code))]

use std::io;
use std::path::{Path, PathBuf};

use crate::args::Engine;

/// The current user's config directory: `$XDG_CONFIG_HOME` or
/// `~/.config` on Linux, `%APPDATA%` on Windows, `~/Library/Application
/// Support` on macOS.
pub fn config_dir() -> Option<PathBuf> {
    dirs::config_dir()
}

/// The file that holds the engine, under `config`.
pub fn file(config: &Path) -> PathBuf {
    config.join("gooey").join("engine")
}

/// The remembered engine. A missing file, or one that names no engine,
/// is none.
pub fn load(config: &Path) -> Option<Engine> {
    let text = std::fs::read_to_string(file(config)).ok()?;
    match text.trim() {
        "console" => Some(Engine::Console),
        "web" => Some(Engine::Web),
        _ => None,
    }
}

/// Remembers `engine`.
pub fn save(config: &Path, engine: Engine) -> io::Result<()> {
    let path = file(config);
    if let Some(dir) = path.parent() {
        std::fs::create_dir_all(dir)?;
    }
    let name = match engine {
        Engine::Console => "console",
        Engine::Web => "web",
    };
    std::fs::write(path, format!("{name}\n"))
}

/// Forgets the remembered engine. Nothing remembered is not an error.
pub fn forget(config: &Path) -> io::Result<()> {
    match std::fs::remove_file(file(config)) {
        Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(()),
        other => other,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn scratch(name: &str) -> PathBuf {
        let d = std::env::temp_dir().join(format!("gooey-engine-{}-{name}", std::process::id()));
        let _ = std::fs::remove_dir_all(&d);
        std::fs::create_dir_all(&d).unwrap();
        d
    }

    #[test]
    fn remembered_engine_round_trips() {
        let config = scratch("round");
        assert_eq!(load(&config), None);
        save(&config, Engine::Web).unwrap();
        assert_eq!(load(&config), Some(Engine::Web));
        assert_eq!(
            std::fs::read_to_string(config.join("gooey").join("engine")).unwrap(),
            "web\n"
        );
        save(&config, Engine::Console).unwrap();
        assert_eq!(load(&config), Some(Engine::Console));
        std::fs::remove_dir_all(&config).unwrap();
    }

    #[test]
    fn forget_removes_it() {
        let config = scratch("forget");
        // Nothing to forget is fine.
        forget(&config).unwrap();
        save(&config, Engine::Console).unwrap();
        forget(&config).unwrap();
        assert_eq!(load(&config), None);
        assert!(!file(&config).exists());
        forget(&config).unwrap();
        std::fs::remove_dir_all(&config).unwrap();
    }

    #[test]
    fn an_unknown_line_is_no_engine() {
        let config = scratch("unknown");
        std::fs::create_dir_all(config.join("gooey")).unwrap();
        std::fs::write(file(&config), "gtk\n").unwrap();
        assert_eq!(load(&config), None);
        std::fs::remove_dir_all(&config).unwrap();
    }
}
