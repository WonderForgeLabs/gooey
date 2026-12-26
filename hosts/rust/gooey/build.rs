use std::path::{Path, PathBuf};

#[path = "src/page_scripts.rs"]
mod page_scripts;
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
        let page = embedded(
            "GOOEY_WEB_PAGE",
            "Build the page with hosts/web/build.sh, then set GOOEY_WEB_PAGE \
             to the absolute path of its dist/page.html, or build gooey with \
             --no-default-features for a console-only gooey.",
        );
        pin_scripts(&page);
    }
}

/// Gives main.rs the hashes of the page's scripts, `GOOEY_WEB_SCRIPT_SRC`,
/// for the policy the page is served with.
fn pin_scripts(page: &Path) {
    println!("cargo:rerun-if-changed=src/page_scripts.rs");
    let sources = std::fs::read_to_string(page)
        .map_err(|e| e.to_string())
        .and_then(|html| page_scripts::sources(&html));
    match sources {
        Ok(sources) => println!("cargo:rustc-env=GOOEY_WEB_SCRIPT_SRC={sources}"),
        Err(e) => {
            eprintln!(
                "{} is not a page of hosts/web/build.sh's: {e}",
                page.display()
            );
            std::process::exit(1);
        }
    }
}

/// Compiles the player for the system gooey is built for, into
/// `$OUT_DIR/player.cwasm`, which main.rs embeds. gooey used to compile it at
/// every start.
fn precompile(player: &Path) {
    println!("cargo:rerun-if-changed=../gooey-host/src/player_config.rs");
    let arch = std::env::var("CARGO_CFG_TARGET_ARCH").expect("cargo sets CARGO_CFG_TARGET_ARCH");
    if arch != std::env::consts::ARCH {
        eprintln!(
            "Build gooey for {arch} on a machine of that architecture: this one is {}, and the \
             compiler that turns the player into native code has only that architecture.",
            std::env::consts::ARCH
        );
        std::process::exit(1);
    }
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
