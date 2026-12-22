//! Whether there is a desktop to open a window on. Only the X11 and
//! Wayland platforms can lack one; GTK cannot start there without
//! `DISPLAY` or `WAYLAND_DISPLAY`.

use std::ffi::OsString;

use wasmtime::{Result, bail};

/// The error when there is no desktop. The caller exits 2 with it.
pub(crate) const NO_DESKTOP: &str = "there is no desktop to open a window on \
     (neither DISPLAY nor WAYLAND_DISPLAY is set, or GTK could not reach it); \
     run the document in the terminal with `gooey --engine console FILE.gooey`";

/// Fails when neither variable names a display. `var` reads the
/// environment.
pub(crate) fn check(var: impl Fn(&str) -> Option<OsString>) -> Result<()> {
    let set = |name| var(name).is_some_and(|v| !v.is_empty());
    if !set("DISPLAY") && !set("WAYLAND_DISPLAY") {
        bail!(NO_DESKTOP);
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn env<'a>(vars: &'a [(&'a str, &'a str)]) -> impl Fn(&str) -> Option<OsString> + 'a {
        move |name| {
            vars.iter()
                .find(|(k, _)| *k == name)
                .map(|(_, v)| OsString::from(v))
        }
    }

    #[test]
    fn no_desktop_names_the_console_engine() {
        for vars in [&[][..], &[("DISPLAY", ""), ("WAYLAND_DISPLAY", "")][..]] {
            let err = check(env(vars)).unwrap_err().to_string();
            assert!(err.contains("--engine console"), "{err}");
        }
    }

    #[test]
    fn either_display_is_a_desktop() {
        check(env(&[("DISPLAY", ":0")])).unwrap();
        check(env(&[("WAYLAND_DISPLAY", "wayland-0")])).unwrap();
    }
}
