//! The macOS menu bar: an Edit menu whose Paste item routes Cmd+V to the
//! web view. AppKit sends a Command key equivalent to the menus, not to
//! the key window's views, and tao installs no menu, so without one Cmd+V
//! reaches no `paste:`. The page then gets its `paste` event and sends the
//! text as one `{"paste"}` (`hosts/web/src/main.ts`), never as keys.

use objc2::rc::Retained;
use objc2::{MainThreadMarker, MainThreadOnly, sel};
use objc2_app_kit::{NSApplication, NSMenu, NSMenuItem};
use objc2_foundation::ns_string;

/// Makes [`menu_bar`] the application's menu bar. On the main thread
/// only, where `run` is on macOS; elsewhere it does nothing.
pub(crate) fn install() {
    if let Some(mtm) = MainThreadMarker::new() {
        NSApplication::sharedApplication(mtm).setMainMenu(Some(&menu_bar(mtm)));
    }
}

/// The application menu (the bar's first item, empty), then Edit with one
/// item: Paste, Cmd+V, sent to the first responder (no target).
fn menu_bar(mtm: MainThreadMarker) -> Retained<NSMenu> {
    let bar = NSMenu::new(mtm);
    bar.addItem(&NSMenuItem::new(mtm));
    let edit = NSMenu::initWithTitle(NSMenu::alloc(mtm), ns_string!("Edit"));
    // SAFETY: `paste:` is NSResponder's paste action, which takes the
    // sender, as a menu item's action must.
    let paste = unsafe {
        NSMenuItem::initWithTitle_action_keyEquivalent(
            NSMenuItem::alloc(mtm),
            ns_string!("Paste"),
            Some(sel!(paste:)),
            ns_string!("v"),
        )
    };
    edit.addItem(&paste);
    let item = NSMenuItem::new(mtm);
    item.setSubmenu(Some(&edit));
    bar.addItem(&item);
    bar
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_edit_menu_sends_cmd_v_to_paste() {
        // SAFETY: the menus are built and read on this thread only, and
        // no application runs.
        let mtm = unsafe { MainThreadMarker::new_unchecked() };
        let bar = menu_bar(mtm);
        let items = bar.itemArray();
        assert_eq!(items.len(), 2);
        let edit = items.objectAtIndex(1).submenu().expect("an Edit menu");
        assert_eq!(edit.title().to_string(), "Edit");
        let paste = edit.itemArray().objectAtIndex(0);
        assert_eq!(paste.action(), Some(sel!(paste:)));
        assert_eq!(paste.keyEquivalent().to_string(), "v");
        assert!(paste.target().is_none());
    }
}
