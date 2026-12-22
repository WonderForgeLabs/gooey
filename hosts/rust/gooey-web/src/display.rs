//! Whether there is a desktop to open a window on. Only the X11 and
//! Wayland platforms can lack one; GTK cannot start there without
//! `DISPLAY` or `WAYLAND_DISPLAY`.

use std::ffi::OsString;

use wasmtime::Result;

use crate::Usage;

/// The message when there is no desktop.
const NO_DESKTOP: &str = "there is no desktop to open a window on \
     (neither DISPLAY nor WAYLAND_DISPLAY is set, or GTK could not reach it); \
     run the document in the terminal with `gooey --engine console FILE.gooey`";

/// The no-desktop error: a [`Usage`], which `gooey` maps to exit 2.
pub(crate) fn no_desktop() -> wasmtime::Error {
    Usage(NO_DESKTOP.into()).into()
}

/// Fails when neither variable names a display. `var` reads the
/// environment.
pub(crate) fn check(var: impl Fn(&str) -> Option<OsString>) -> Result<()> {
    let set = |name| var(name).is_some_and(|v| !v.is_empty());
    if !set("DISPLAY") && !set("WAYLAND_DISPLAY") {
        return Err(no_desktop());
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
    fn no_desktop_is_usage_naming_the_console_engine() {
        for vars in [&[][..], &[("DISPLAY", ""), ("WAYLAND_DISPLAY", "")][..]] {
            let err = check(env(vars)).unwrap_err();
            let usage = err.downcast_ref::<Usage>().expect("a Usage");
            assert!(usage.0.contains("--engine console"), "{usage}");
        }
    }

    #[test]
    fn either_display_is_a_desktop() {
        check(env(&[("DISPLAY", ":0")])).unwrap();
        check(env(&[("WAYLAND_DISPLAY", "wayland-0")])).unwrap();
    }
}
