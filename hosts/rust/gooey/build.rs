fn main() {
    println!("cargo:rerun-if-env-changed=GOOEY_PLAYER_WASM");
    match std::env::var("GOOEY_PLAYER_WASM") {
        Ok(path) => println!("cargo:rerun-if-changed={path}"),
        Err(_) => {
            eprintln!(
                "GOOEY_PLAYER_WASM is not set. Build the player with hosts/player/build.sh, \
                 then set GOOEY_PLAYER_WASM to the absolute path of its player.wasm."
            );
            std::process::exit(1);
        }
    }
}
