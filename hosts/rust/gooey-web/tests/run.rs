//! `run`'s refusals before anything shows: these need no display.

use gooey_web::{Gui, Page, run};

const NO_PAGE: Page = Page {
    html: "",
    script_src: "'none'",
};

fn never_picks(_: &std::path::Path, _: &gooey_web::Pick) -> wasmtime::Result<bool> {
    panic!("on_pick ran")
}

fn never_asks(_: &std::path::Path) -> wasmtime::Result<Option<gooey_web::Ask>> {
    panic!("the question was looked for")
}

fn never_plays(
    _: &std::path::Path,
    _: std::sync::Arc<dyn gooey_host::View>,
) -> wasmtime::Result<i32> {
    panic!("the player ran")
}

#[cfg(not(target_os = "macos"))]
#[test]
fn no_file_off_macos_is_an_error_at_once() {
    let gui = Gui {
        page: NO_PAGE,
        file: None,
        picker: Some(vec![gooey_web::Engine::Console, gooey_web::Engine::Web]),
        preset: None,
    };
    let err = run(gui, never_picks, never_asks, never_plays).unwrap_err();
    assert!(err.downcast_ref::<gooey_web::Usage>().is_none(), "{err}");
}

#[test]
fn an_empty_picker_is_an_error_at_once() {
    let gui = Gui {
        page: NO_PAGE,
        file: Some("/docs/hello.gooey".into()),
        picker: Some(Vec::new()),
        preset: None,
    };
    let err = run(gui, never_picks, never_asks, never_plays).unwrap_err();
    assert!(err.downcast_ref::<gooey_web::Usage>().is_none(), "{err}");
}
