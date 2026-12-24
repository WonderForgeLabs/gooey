fn main() {
    embedded(
        "GOOEY_PLAYER_WASM",
        "Build the player with hosts/player/build.sh, then set GOOEY_PLAYER_WASM \
         to the absolute path of its player.wasm.",
    );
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

/// Stops the build, saying how to fix it, when `var` (a file the binary
/// embeds) is not set.
fn embedded(var: &str, how: &str) {
    println!("cargo:rerun-if-env-changed={var}");
    match std::env::var(var) {
        Ok(path) => println!("cargo:rerun-if-changed={path}"),
        Err(_) => {
            eprintln!("{var} is not set. {how}");
            std::process::exit(1);
        }
    }
}
