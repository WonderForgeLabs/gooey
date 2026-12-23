//! The demo embeds the player and the packs, so it is one file to copy.
fn main() {
    for (var, build) in [
        ("GOOEY_PLAYER_WASM", "hosts/player/build.sh"),
        ("GOOEY_PACKS_DIR", "hosts/packs/build.sh"),
    ] {
        println!("cargo:rerun-if-env-changed={var}");
        match std::env::var(var) {
            Ok(path) => println!("cargo:rerun-if-changed={path}"),
            Err(_) => {
                eprintln!(
                    "{var} is not set. Run {build}, then set {var} to the absolute path of what it built."
                );
                std::process::exit(1);
            }
        }
    }
}
