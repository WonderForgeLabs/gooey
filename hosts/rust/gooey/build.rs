use std::path::{Path, PathBuf};

#[path = "../gooey-host/src/player_config.rs"]
mod player_config;

fn main() {
    let player = embedded(
        "GOOEY_PLAYER_WASM",
        "Build the player with hosts/player/build.sh, then set GOOEY_PLAYER_WASM \
         to the absolute path of its player.wasm.",
    );
    precompile(&player);
    // Cargo sets CARGO_FEATURE_GUI for a build with the `gui` feature.
    if std::env::var_os("CARGO_FEATURE_GUI").is_some() {
        embedded(
            "GOOEY_WEB_PAGE",
            "Build the page with hosts/web/build.sh, then set GOOEY_WEB_PAGE \
             to the absolute path of its dist/page.html, or build gooey with \
             --no-default-features for a console-only gooey.",
        );
    }
}

/// Compiles the player for the system gooey is built for, into
/// `$OUT_DIR/player.cwasm`, which main.rs embeds. gooey used to compile it at
/// every start.
fn precompile(player: &Path) {
    println!("cargo:rerun-if-changed=../gooey-host/src/player_config.rs");
    let target = std::env::var("TARGET").expect("cargo sets TARGET");
    let out = PathBuf::from(std::env::var_os("OUT_DIR").expect("cargo sets OUT_DIR"));
    let compiled = std::fs::read(player)
        .map_err(Into::into)
        .and_then(|wasm| player_config::precompile(&wasm, &target));
    match compiled {
        Ok(native) => {
            let to = out.join("player.cwasm");
            std::fs::write(&to, native).unwrap_or_else(|e| panic!("writing {}: {e}", to.display()));
        }
        Err(e) => {
            eprintln!("Compiling {} for {target}: {e:#}", player.display());
            eprintln!(
                "gooey builds on a machine of the processor architecture it is for: \
                 the compiler that build.rs links has only that one."
            );
            std::process::exit(1);
        }
    }
}

/// The file `var` names, which the binary embeds. Stops the build, saying
/// how to fix it, when `var` is not set.
fn embedded(var: &str, how: &str) -> PathBuf {
    println!("cargo:rerun-if-env-changed={var}");
    match std::env::var(var) {
        Ok(path) => {
            println!("cargo:rerun-if-changed={path}");
            path.into()
        }
        Err(_) => {
            eprintln!("{var} is not set. {how}");
            std::process::exit(1);
        }
    }
}
