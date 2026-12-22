//! The errors from `run` that are the user's to fix, not the program's.

use std::fmt;

/// No display to open a window on, or no document handed over in time
/// (macOS). `run` returns it inside its error; `gooey` maps it to exit 2.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Usage(pub String);

impl fmt::Display for Usage {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

impl std::error::Error for Usage {}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn usage_survives_the_crate_error_type() {
        let err: wasmtime::Error = Usage("no display".into()).into();
        assert_eq!(
            err.downcast_ref::<Usage>(),
            Some(&Usage("no display".into()))
        );
    }
}
