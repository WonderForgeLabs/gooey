//! `gooey register` and `gooey unregister`: gooey as the current user's
//! handler for `.gooey` files, on Linux (XDG), Windows (the registry) and
//! macOS (an app bundle) (`docs/specs/2026-12-21-gooey-web-engine.md`,
//! Surface 5). The text each one writes is built by plain functions, so
//! every platform's text is tested on Linux.
// The console-only build (no `gui`) registers nothing and starts no
// terminal, but keeps this code and its tests.
#![cfg_attr(not(feature = "gui"), allow(dead_code))]

#[cfg(any(test, all(unix, not(target_os = "macos"))))]
use std::ffi::OsStr;
#[cfg(any(test, unix))]
use std::path::Path;

/// The file manager's command for a document: the engine picker.
#[cfg(any(test, all(unix, not(target_os = "macos")), windows))]
const PICKER: &str = "--picker";

/// Makes the running executable the current user's handler for `.gooey`
/// files. A missing helper tool (Linux) is reported with `warn` and
/// skipped.
pub fn register(warn: &mut dyn FnMut(String)) -> Result<(), String> {
    let exe = std::env::current_exe().map_err(|e| format!("finding this executable: {e}"))?;
    imp::register(&exe, warn)
}

/// Undoes [`register`]: removes what it wrote and nothing else. Nothing
/// registered is not an error.
pub fn unregister(warn: &mut dyn FnMut(String)) -> Result<(), String> {
    imp::unregister(warn)
}

#[cfg(all(unix, not(target_os = "macos")))]
mod imp {
    use std::path::Path;

    fn data_dir() -> Result<std::path::PathBuf, String> {
        dirs::data_dir().ok_or_else(|| "no data directory: $HOME is not set".to_string())
    }

    pub fn register(exe: &Path, warn: &mut dyn FnMut(String)) -> Result<(), String> {
        // The link a shell found gooey by may move; its target is the file.
        let exe = exe.canonicalize().unwrap_or_else(|_| exe.to_path_buf());
        super::xdg::register(&data_dir()?, &exe, None, warn)
    }

    pub fn unregister(warn: &mut dyn FnMut(String)) -> Result<(), String> {
        super::xdg::unregister(&data_dir()?, None, warn)
    }
}

#[cfg(windows)]
mod imp {
    use std::path::Path;

    pub fn register(exe: &Path, _warn: &mut dyn FnMut(String)) -> Result<(), String> {
        let exe = exe
            .to_str()
            .ok_or_else(|| format!("{} is not valid Unicode", gooey_host::escape::path(exe)))?;
        super::registry::register(exe)
    }

    pub fn unregister(_warn: &mut dyn FnMut(String)) -> Result<(), String> {
        super::registry::unregister()
    }
}

#[cfg(target_os = "macos")]
mod imp {
    use std::path::Path;

    pub fn register(exe: &Path, _warn: &mut dyn FnMut(String)) -> Result<(), String> {
        super::bundle::register(exe)
    }

    pub fn unregister(warn: &mut dyn FnMut(String)) -> Result<(), String> {
        super::bundle::unregister(warn)
    }
}

#[cfg(not(any(unix, windows)))]
mod imp {
    use std::path::Path;

    const NONE: &str = "registering a file type is supported on Linux, Windows and macOS only";

    pub fn register(_exe: &Path, _warn: &mut dyn FnMut(String)) -> Result<(), String> {
        Err(NONE.into())
    }

    pub fn unregister(_warn: &mut dyn FnMut(String)) -> Result<(), String> {
        Err(NONE.into())
    }
}

/// Linux and the other XDG desktops: a shared-mime-info package and a
/// desktop entry under the user's data directory.
#[cfg(any(test, all(unix, not(target_os = "macos"))))]
// Elsewhere only the text builders are tested; the file writing is
// tested on unix.
#[cfg_attr(not(unix), allow(dead_code))]
mod xdg {
    use super::*;
    use std::io;
    use std::path::PathBuf;
    use std::process::{Command, Stdio};

    pub const MIME_TYPE: &str = "application/x-gooey";

    pub fn mime_file(data: &Path) -> PathBuf {
        data.join("mime").join("packages").join("gooey.xml")
    }

    pub fn desktop_file(data: &Path) -> PathBuf {
        data.join("applications").join("gooey.desktop")
    }

    /// The shared-mime-info package for `.gooey` files.
    pub fn mime_xml() -> String {
        format!(
            r#"<?xml version="1.0" encoding="UTF-8"?>
<mime-info xmlns="http://www.freedesktop.org/standards/shared-mime-info">
  <mime-type type="{MIME_TYPE}">
    <comment>Gooey document</comment>
    <glob pattern="*.gooey"/>
  </mime-type>
</mime-info>
"#
        )
    }

    /// The desktop entry that opens a `.gooey` file with `exe --picker`.
    pub fn desktop_entry(exe: &str) -> String {
        format!(
            "[Desktop Entry]\nType=Application\nName=Gooey\nExec={} {PICKER} %f\nMimeType={MIME_TYPE};\nNoDisplay=true\n",
            exec_arg(exe)
        )
    }

    /// `arg` as one argument of a desktop entry's `Exec` key: double
    /// quotes around an argument holding a reserved character, a
    /// backslash before `"`, `` ` ``, `$` and `\` inside them, `%%` for
    /// `%`, then the escapes of a string value (`\\`, `\n`, `\t`, `\r`)
    /// over the whole (Desktop Entry Specification 1.5, "The Exec key"
    /// and "Possible value types").
    pub fn exec_arg(arg: &str) -> String {
        const RESERVED: &str = " \t\n\"'\\><~|&;$*?#()`";
        let quoted = if arg.is_empty() || arg.chars().any(|c| RESERVED.contains(c)) {
            let mut q = String::from('"');
            for c in arg.chars() {
                if matches!(c, '"' | '`' | '$' | '\\') {
                    q.push('\\');
                }
                q.push(c);
            }
            q.push('"');
            q
        } else {
            arg.to_string()
        };
        let mut out = String::new();
        for c in quoted.chars() {
            match c {
                '%' => out.push_str("%%"),
                '\\' => out.push_str("\\\\"),
                '\n' => out.push_str("\\n"),
                '\t' => out.push_str("\\t"),
                '\r' => out.push_str("\\r"),
                c => out.push(c),
            }
        }
        out
    }

    /// Writes both files under `data` and runs the desktop's tools.
    /// `path`, when given, is the `PATH` the tools are found on.
    pub fn register(
        data: &Path,
        exe: &Path,
        path: Option<&OsStr>,
        warn: &mut dyn FnMut(String),
    ) -> Result<(), String> {
        let exe_text = exe
            .to_str()
            .ok_or_else(|| format!("{} is not valid UTF-8", gooey_host::escape::path(exe)))?;
        write(&mime_file(data), &mime_xml())?;
        write(&desktop_file(data), &desktop_entry(exe_text))?;
        refresh(data, path, warn);
        tool(
            "xdg-mime",
            &[
                OsStr::new("default"),
                OsStr::new("gooey.desktop"),
                OsStr::new(MIME_TYPE),
            ],
            path,
            warn,
        );
        Ok(())
    }

    /// Removes both files, if they are there, and refreshes the
    /// desktop's databases when one was.
    pub fn unregister(
        data: &Path,
        path: Option<&OsStr>,
        warn: &mut dyn FnMut(String),
    ) -> Result<(), String> {
        let mut removed = false;
        for file in [mime_file(data), desktop_file(data)] {
            match std::fs::remove_file(&file) {
                Ok(()) => removed = true,
                Err(e) if e.kind() == io::ErrorKind::NotFound => {}
                Err(e) => return Err(format!("removing {}: {e}", gooey_host::escape::path(&file))),
            }
        }
        if removed {
            refresh(data, path, warn);
        }
        Ok(())
    }

    fn write(file: &Path, text: &str) -> Result<(), String> {
        if let Some(dir) = file.parent() {
            std::fs::create_dir_all(dir)
                .map_err(|e| format!("creating {}: {e}", gooey_host::escape::path(dir)))?;
        }
        std::fs::write(file, text)
            .map_err(|e| format!("writing {}: {e}", gooey_host::escape::path(file)))
    }

    fn refresh(data: &Path, path: Option<&OsStr>, warn: &mut dyn FnMut(String)) {
        let mime = data.join("mime");
        let apps = data.join("applications");
        tool("update-mime-database", &[mime.as_os_str()], path, warn);
        tool("update-desktop-database", &[apps.as_os_str()], path, warn);
    }

    /// Runs a desktop tool. A missing or failing one is reported, not
    /// fatal: the files are in place, and the desktop reads them at its
    /// next start.
    fn tool(name: &str, args: &[&OsStr], path: Option<&OsStr>, warn: &mut dyn FnMut(String)) {
        let mut cmd = Command::new(name);
        cmd.args(args).stdin(Stdio::null()).stdout(Stdio::null());
        if let Some(path) = path {
            cmd.env("PATH", path);
        }
        match cmd.status() {
            Ok(s) if s.success() => {}
            Ok(s) => warn(format!("{name} failed ({s}); skipped")),
            Err(e) if e.kind() == io::ErrorKind::NotFound => {
                warn(format!("{name} is not installed; skipped"))
            }
            Err(e) => warn(format!("{name}: {e}; skipped")),
        }
    }
}

/// The registry values `register` writes on Windows.
#[cfg(any(test, windows))]
#[cfg_attr(not(windows), allow(dead_code))] // only its strings are tested elsewhere
mod windows_text {
    /// The file type's ProgID.
    pub const PROG_ID: &str = "Gooey.Document";

    /// `shell\open\command`: Explorer puts the document's path for `%1`.
    pub fn open_command(exe: &str) -> String {
        format!("\"{exe}\" {} \"%1\"", super::PICKER)
    }

    /// `DefaultIcon`: the executable's first icon.
    pub fn default_icon(exe: &str) -> String {
        format!("\"{exe}\",0")
    }

    /// What `unregister` does to the `.gooey` key.
    #[derive(Debug, PartialEq, Eq)]
    pub struct ExtPlan {
        /// Clear its default value.
        pub clear_default: bool,
        /// Then delete the key.
        pub delete_key: bool,
    }

    /// The plan for a `.gooey` key whose default value is `default` (None:
    /// none, or not a string), with `values` values (the default among
    /// them) and `subkeys` subkeys. The default value goes only while it
    /// names our ProgID; the key goes only when nothing else is left in
    /// it, such as another app's `OpenWithProgids`.
    pub fn ext_plan(default: Option<&str>, values: u32, subkeys: u32) -> ExtPlan {
        let clear_default = default == Some(PROG_ID);
        let left = values.saturating_sub(u32::from(clear_default));
        ExtPlan {
            clear_default,
            delete_key: left == 0 && subkeys == 0,
        }
    }
}

/// The `HKEY_CURRENT_USER\Software\Classes` keys.
#[cfg(windows)]
mod registry {
    use super::windows_text::{PROG_ID, default_icon, ext_plan, open_command};
    use windows_sys::Win32::Foundation::{ERROR_FILE_NOT_FOUND, ERROR_SUCCESS};
    use windows_sys::Win32::System::Registry::{
        HKEY, HKEY_CURRENT_USER, KEY_READ, KEY_WRITE, REG_OPTION_NON_VOLATILE, REG_SZ,
        RRF_RT_REG_SZ, RegCloseKey, RegCreateKeyExW, RegDeleteKeyValueW, RegDeleteKeyW,
        RegDeleteTreeW, RegGetValueW, RegOpenKeyExW, RegQueryInfoKeyW, RegSetValueExW,
    };
    use windows_sys::Win32::UI::Shell::{SHCNE_ASSOCCHANGED, SHCNF_IDLIST, SHChangeNotify};

    const EXT_KEY: &str = r"Software\Classes\.gooey";

    fn prog_key(sub: &str) -> String {
        format!(r"Software\Classes\{PROG_ID}{sub}")
    }

    fn wide(s: &str) -> Vec<u16> {
        s.encode_utf16().chain(std::iter::once(0)).collect()
    }

    /// Creates `key` under HKEY_CURRENT_USER, or opens it, and sets its
    /// default value.
    fn set_default(key: &str, value: &str) -> Result<(), String> {
        let name = wide(key);
        let mut h: HKEY = std::ptr::null_mut();
        // SAFETY: name is NUL-terminated; h receives the key.
        let r = unsafe {
            RegCreateKeyExW(
                HKEY_CURRENT_USER,
                name.as_ptr(),
                0,
                std::ptr::null(),
                REG_OPTION_NON_VOLATILE,
                KEY_WRITE,
                std::ptr::null(),
                &mut h,
                std::ptr::null_mut(),
            )
        };
        if r != ERROR_SUCCESS {
            return Err(format!(r"creating HKEY_CURRENT_USER\{key}: error {r}"));
        }
        let data = wide(value);
        // SAFETY: h is open; data is NUL-terminated and its byte length
        // includes the NUL, as REG_SZ wants.
        let r = unsafe {
            RegSetValueExW(
                h,
                std::ptr::null(),
                0,
                REG_SZ,
                data.as_ptr().cast(),
                (data.len() * 2) as u32,
            )
        };
        // SAFETY: h is open, and closed once.
        unsafe { RegCloseKey(h) };
        if r != ERROR_SUCCESS {
            return Err(format!(r"setting HKEY_CURRENT_USER\{key}: error {r}"));
        }
        Ok(())
    }

    fn delete_tree(key: &str) -> Result<(), String> {
        let name = wide(key);
        // SAFETY: name is NUL-terminated.
        let r = unsafe { RegDeleteTreeW(HKEY_CURRENT_USER, name.as_ptr()) };
        if r != ERROR_SUCCESS && r != ERROR_FILE_NOT_FOUND {
            return Err(format!(r"deleting HKEY_CURRENT_USER\{key}: error {r}"));
        }
        Ok(())
    }

    /// Tells Explorer the associations changed.
    fn notify() {
        // SAFETY: SHCNE_ASSOCCHANGED takes no items.
        unsafe {
            SHChangeNotify(
                SHCNE_ASSOCCHANGED as i32,
                SHCNF_IDLIST,
                std::ptr::null(),
                std::ptr::null(),
            )
        };
    }

    pub fn register(exe: &str) -> Result<(), String> {
        set_default(EXT_KEY, PROG_ID)?;
        set_default(&prog_key(""), "Gooey document")?;
        set_default(&prog_key(r"\DefaultIcon"), &default_icon(exe))?;
        set_default(&prog_key(r"\shell\open\command"), &open_command(exe))?;
        notify();
        Ok(())
    }

    /// `key`'s default value, or None when the key or the value is not
    /// there, or is not a string of at most 255 characters.
    fn default_value(key: &str) -> Option<String> {
        let name = wide(key);
        let mut buf = [0u16; 256];
        let mut len = (buf.len() * 2) as u32;
        // SAFETY: name is NUL-terminated; buf holds len bytes.
        let r = unsafe {
            RegGetValueW(
                HKEY_CURRENT_USER,
                name.as_ptr(),
                std::ptr::null(),
                RRF_RT_REG_SZ,
                std::ptr::null_mut(),
                buf.as_mut_ptr().cast(),
                &mut len,
            )
        };
        if r != ERROR_SUCCESS {
            return None;
        }
        let chars = (len as usize / 2).saturating_sub(1); // less the NUL
        Some(String::from_utf16_lossy(&buf[..chars.min(buf.len())]))
    }

    /// `key`'s (subkeys, values), or None when the key is not there.
    fn counts(key: &str) -> Option<(u32, u32)> {
        let name = wide(key);
        let mut h: HKEY = std::ptr::null_mut();
        // SAFETY: name is NUL-terminated; h receives the key.
        if unsafe { RegOpenKeyExW(HKEY_CURRENT_USER, name.as_ptr(), 0, KEY_READ, &mut h) }
            != ERROR_SUCCESS
        {
            return None;
        }
        let (mut subkeys, mut values) = (0u32, 0u32);
        let null: *mut u32 = std::ptr::null_mut();
        // SAFETY: h is open; every out-pointer is null or a valid u32.
        let r = unsafe {
            RegQueryInfoKeyW(
                h,
                null.cast(),
                null,
                std::ptr::null(),
                &mut subkeys,
                null,
                null,
                &mut values,
                null,
                null,
                null,
                null.cast(),
            )
        };
        // SAFETY: h is open, and closed once.
        unsafe { RegCloseKey(h) };
        (r == ERROR_SUCCESS).then_some((subkeys, values))
    }

    /// Undoes `.gooey` as [`ext_plan`] says.
    fn unregister_extension() -> Result<(), String> {
        let Some((subkeys, values)) = counts(EXT_KEY) else {
            return Ok(());
        };
        let plan = ext_plan(default_value(EXT_KEY).as_deref(), values, subkeys);
        if plan.clear_default {
            let name = wide(EXT_KEY);
            // SAFETY: name is NUL-terminated; a null value name is the default.
            let r =
                unsafe { RegDeleteKeyValueW(HKEY_CURRENT_USER, name.as_ptr(), std::ptr::null()) };
            if r != ERROR_SUCCESS && r != ERROR_FILE_NOT_FOUND {
                return Err(format!(
                    r"deleting HKEY_CURRENT_USER\{EXT_KEY}'s default value: error {r}"
                ));
            }
        }
        if plan.delete_key {
            let name = wide(EXT_KEY);
            // SAFETY: name is NUL-terminated.
            let r = unsafe { RegDeleteKeyW(HKEY_CURRENT_USER, name.as_ptr()) };
            if r != ERROR_SUCCESS && r != ERROR_FILE_NOT_FOUND {
                return Err(format!(r"deleting HKEY_CURRENT_USER\{EXT_KEY}: error {r}"));
            }
        }
        Ok(())
    }

    pub fn unregister() -> Result<(), String> {
        unregister_extension()?;
        delete_tree(&prog_key(""))?;
        notify();
        Ok(())
    }
}

/// The app bundle's `Info.plist` on macOS.
#[cfg(any(test, target_os = "macos"))]
mod macos_text {
    use std::path::Path;

    pub const BUNDLE_ID: &str = "io.wonderforge.gooey";
    pub const DOCUMENT_TYPE: &str = "io.wonderforge.gooey.document";

    /// The bundle's `Contents/Info.plist`: the app, the `.gooey` type it
    /// exports, and that it views that type as its owner.
    pub fn info_plist() -> String {
        format!(
            r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>{BUNDLE_ID}</string>
	<key>CFBundleExecutable</key>
	<string>gooey</string>
	<key>CFBundleName</key>
	<string>Gooey</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleShortVersionString</key>
	<string>{version}</string>
	<key>LSMinimumSystemVersion</key>
	<string>11.0</string>
	<key>UTExportedTypeDeclarations</key>
	<array>
		<dict>
			<key>UTTypeIdentifier</key>
			<string>{DOCUMENT_TYPE}</string>
			<key>UTTypeDescription</key>
			<string>Gooey document</string>
			<key>UTTypeConformsTo</key>
			<array>
				<string>public.xml</string>
			</array>
			<key>UTTypeTagSpecification</key>
			<dict>
				<key>public.filename-extension</key>
				<array>
					<string>gooey</string>
				</array>
			</dict>
		</dict>
	</array>
	<key>CFBundleDocumentTypes</key>
	<array>
		<dict>
			<key>CFBundleTypeName</key>
			<string>Gooey document</string>
			<key>CFBundleTypeRole</key>
			<string>Viewer</string>
			<key>LSHandlerRank</key>
			<string>Owner</string>
			<key>LSItemContentTypes</key>
			<array>
				<string>{DOCUMENT_TYPE}</string>
			</array>
		</dict>
	</array>
</dict>
</plist>
"#,
            version = env!("CARGO_PKG_VERSION"),
        )
    }

    /// The `CFBundleIdentifier` an XML `Info.plist` names: the string
    /// right after that key, exactly as written.
    pub fn bundle_identifier(plist: &str) -> Option<&str> {
        let (_, after) = plist.split_once("<key>CFBundleIdentifier</key>")?;
        let value = after.trim_start().strip_prefix("<string>")?;
        let (id, _) = value.split_once("</string>")?;
        Some(id)
    }

    /// What is at the bundle's path.
    #[derive(Debug, PartialEq)]
    pub enum Bundle {
        /// Nothing.
        Absent,
        /// An empty directory.
        Empty,
        /// This bundle: its Info.plist names [`BUNDLE_ID`].
        Ours,
        /// Something else, which `register` and `unregister` leave alone;
        /// the reason.
        Other(String),
    }

    pub fn bundle_at(app: &std::path::Path) -> Bundle {
        let Ok(mut entries) = std::fs::read_dir(app) else {
            return if app.exists() {
                Bundle::Other(format!(
                    "{} is not a directory",
                    gooey_host::escape::path(app)
                ))
            } else {
                Bundle::Absent
            };
        };
        if entries.next().is_none() {
            return Bundle::Empty;
        }
        let plist = app.join("Contents").join("Info.plist");
        match std::fs::read_to_string(&plist) {
            Ok(text) => match bundle_identifier(&text) {
                Some(BUNDLE_ID) => Bundle::Ours,
                Some(other) => Bundle::Other(format!(
                    "{} is another app's bundle ({other})",
                    gooey_host::escape::path(app)
                )),
                None => Bundle::Other(format!(
                    "{} names no CFBundleIdentifier",
                    gooey_host::escape::path(&plist)
                )),
            },
            Err(e) => Bundle::Other(format!(
                "cannot read {}: {e}",
                gooey_host::escape::path(&plist)
            )),
        }
    }

    /// What `register` does to a written bundle: sign it, register it
    /// with LaunchServices, and make it the default handler; and, for a
    /// rollback, unregister it.
    pub trait Finish {
        fn sign(&mut self, app: &Path) -> Result<(), String>;
        fn register(&mut self, app: &Path) -> Result<(), String>;
        fn set_default(&mut self) -> Result<(), String>;
        fn unregister(&mut self, app: &Path) -> Result<(), String>;
    }

    /// Writes the bundle at `app` around `exe`, then signs, registers and
    /// sets it as the handler. The Info.plist comes first, so the bundle
    /// is ours before anything else is in it. When there was no bundle
    /// before, any failure removes `app` again, unregistering it first
    /// once registering was tried, so a failed first `register` leaves
    /// nothing that a later one would refuse, and no stale registration.
    pub fn write_bundle(app: &Path, exe: &Path, finish: &mut dyn Finish) -> Result<(), String> {
        let fresh = match bundle_at(app) {
            Bundle::Other(why) => return Err(format!("{why}; leaving it alone")),
            Bundle::Ours => false,
            Bundle::Absent | Bundle::Empty => true,
        };
        let mut registered = false;
        let written = fill(app, exe)
            .and_then(|()| finish.sign(app))
            .and_then(|()| {
                registered = true;
                finish.register(app)
            })
            .and_then(|()| finish.set_default());
        if written.is_err() && fresh {
            if registered {
                let _ = finish.unregister(app);
            }
            let _ = std::fs::remove_dir_all(app);
        }
        written
    }

    fn fill(app: &Path, exe: &Path) -> Result<(), String> {
        let contents = app.join("Contents");
        let macos = contents.join("MacOS");
        std::fs::create_dir_all(&macos)
            .map_err(|e| format!("creating {}: {e}", gooey_host::escape::path(&macos)))?;
        let plist = contents.join("Info.plist");
        std::fs::write(&plist, info_plist())
            .map_err(|e| format!("writing {}: {e}", gooey_host::escape::path(&plist)))?;
        let target = macos.join("gooey");
        let same = match (exe.canonicalize(), target.canonicalize()) {
            (Ok(a), Ok(b)) => a == b,
            _ => false,
        };
        // `gooey register` run from the bundle itself has nothing to copy.
        if same {
            return Ok(());
        }
        // A copy beside it, then a rename: a running copy keeps its file.
        let part = macos.join(".gooey.part");
        let copied = std::fs::copy(exe, &part).and_then(|_| std::fs::rename(&part, &target));
        if let Err(e) = copied {
            let _ = std::fs::remove_file(&part);
            return Err(format!(
                "copying {} to {}: {e}",
                gooey_host::escape::path(exe),
                gooey_host::escape::path(&target)
            ));
        }
        Ok(())
    }
}

/// `~/Applications/Gooey.app` with LaunchServices.
#[cfg(target_os = "macos")]
mod bundle {
    use super::macos_text::{BUNDLE_ID, Bundle, DOCUMENT_TYPE, Finish, bundle_at, write_bundle};
    use super::*;
    use std::path::PathBuf;
    use std::process::Command;

    const LSREGISTER: &str = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister";

    fn app() -> Result<PathBuf, String> {
        let home = dirs::home_dir().ok_or("no home directory: $HOME is not set")?;
        Ok(home.join("Applications").join("Gooey.app"))
    }

    fn lsregister(flag: &str, app: &Path) -> Result<(), String> {
        let status = Command::new(LSREGISTER)
            .arg(flag)
            .arg(app)
            .status()
            .map_err(|e| format!("running lsregister: {e}"))?;
        if !status.success() {
            return Err(format!(
                "lsregister {flag} {} failed ({status})",
                gooey_host::escape::path(app)
            ));
        }
        Ok(())
    }

    /// Signs the bundle ad hoc: one signature over the copied executable
    /// and the Info.plist written beside it.
    fn codesign(app: &Path) -> Result<(), String> {
        let status = Command::new("/usr/bin/codesign")
            .args(["--force", "--sign", "-"])
            .arg(app)
            .status()
            .map_err(|e| format!("running codesign: {e}"))?;
        if !status.success() {
            return Err(format!(
                "codesign --force --sign - {} failed ({status})",
                gooey_host::escape::path(app)
            ));
        }
        Ok(())
    }

    /// The real [`Finish`]: codesign and LaunchServices.
    struct System;

    impl Finish for System {
        fn sign(&mut self, app: &Path) -> Result<(), String> {
            codesign(app)
        }

        fn register(&mut self, app: &Path) -> Result<(), String> {
            lsregister("-f", app)
        }

        fn set_default(&mut self) -> Result<(), String> {
            set_default_handler()
        }

        fn unregister(&mut self, app: &Path) -> Result<(), String> {
            lsregister("-u", app)
        }
    }

    pub fn register(exe: &Path) -> Result<(), String> {
        write_bundle(&app()?, exe, &mut System)
    }

    #[allow(deprecated)] // NSWorkspace's replacement needs AppKit (Task 0 report)
    fn set_default_handler() -> Result<(), String> {
        use objc2_core_foundation::CFString;
        use objc2_core_services::{LSRolesMask, LSSetDefaultRoleHandlerForContentType};
        let ty = CFString::from_static_str(DOCUMENT_TYPE);
        let id = CFString::from_static_str(BUNDLE_ID);
        // SAFETY: both strings are valid CFStrings for the call's length.
        let status = unsafe { LSSetDefaultRoleHandlerForContentType(&ty, LSRolesMask::All, &id) };
        if status != 0 {
            return Err(format!(
                "LSSetDefaultRoleHandlerForContentType({DOCUMENT_TYPE}) failed: OSStatus {status}"
            ));
        }
        Ok(())
    }

    pub fn unregister(warn: &mut dyn FnMut(String)) -> Result<(), String> {
        let app = app()?;
        match bundle_at(&app) {
            Bundle::Absent => return Ok(()),
            Bundle::Ours => {}
            Bundle::Empty => {
                return Err(format!(
                    "{} is an empty directory, not this bundle; leaving it alone",
                    gooey_host::escape::path(&app)
                ));
            }
            Bundle::Other(why) => return Err(format!("{why}; leaving it alone")),
        }
        if let Err(e) = lsregister("-u", &app) {
            warn(e);
        }
        std::fs::remove_dir_all(&app)
            .map_err(|e| format!("removing {}: {e}", gooey_host::escape::path(&app)))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn exec_line_quotes_spaces() {
        use xdg::{desktop_entry, exec_arg};
        assert_eq!(exec_arg("/usr/bin/gooey"), "/usr/bin/gooey");
        assert_eq!(exec_arg("/opt/my apps/gooey"), "\"/opt/my apps/gooey\"");
        // Non-ASCII needs no quoting: a desktop entry is UTF-8.
        assert_eq!(exec_arg("/opt/größe/gooey"), "/opt/größe/gooey");
        // Inside quotes `$` and `"` get a backslash, which the value's
        // own escaping then doubles; `%` is always `%%`.
        assert_eq!(exec_arg("/a $b/g"), "\"/a \\\\$b/g\"");
        assert_eq!(exec_arg("/a\"b/g"), "\"/a\\\\\"b/g\"");
        assert_eq!(exec_arg("/100%/g"), "/100%%/g");
        let entry = desktop_entry("/opt/my apps/gooey");
        assert!(
            entry.contains("\nExec=\"/opt/my apps/gooey\" --picker %f\n"),
            "{entry}"
        );
        for line in [
            "[Desktop Entry]",
            "Type=Application",
            "Name=Gooey",
            "MimeType=application/x-gooey;",
            "NoDisplay=true",
        ] {
            assert!(entry.lines().any(|l| l == line), "{line} in {entry}");
        }
    }

    #[test]
    fn mime_package_names_the_glob() {
        let xml = xdg::mime_xml();
        assert!(xml.contains(r#"<mime-type type="application/x-gooey">"#));
        assert!(xml.contains(r#"<glob pattern="*.gooey"/>"#));
        assert!(xml.contains("<comment>Gooey document</comment>"));
    }

    #[test]
    fn windows_command_quotes_the_path() {
        let exe = r"C:\Users\Zoë Q\Program Files\gooey.exe";
        assert_eq!(
            windows_text::open_command(exe),
            r#""C:\Users\Zoë Q\Program Files\gooey.exe" --picker "%1""#
        );
        assert_eq!(
            windows_text::default_icon(exe),
            r#""C:\Users\Zoë Q\Program Files\gooey.exe",0"#
        );
    }

    #[test]
    fn macos_info_plist_declares_the_type() {
        let plist = macos_text::info_plist();
        for want in [
            "<key>CFBundleIdentifier</key>\n\t<string>io.wonderforge.gooey</string>",
            "<key>CFBundleExecutable</key>\n\t<string>gooey</string>",
            "<key>CFBundleName</key>\n\t<string>Gooey</string>",
            "<key>CFBundlePackageType</key>\n\t<string>APPL</string>",
            "<key>LSMinimumSystemVersion</key>\n\t<string>11.0</string>",
            "<key>UTTypeIdentifier</key>\n\t\t\t<string>io.wonderforge.gooey.document</string>",
            "<key>UTTypeDescription</key>\n\t\t\t<string>Gooey document</string>",
            "<string>public.xml</string>",
            "<key>public.filename-extension</key>\n\t\t\t\t<array>\n\t\t\t\t\t<string>gooey</string>",
            "<key>CFBundleTypeRole</key>\n\t\t\t<string>Viewer</string>",
            "<key>LSHandlerRank</key>\n\t\t\t<string>Owner</string>",
            "<key>LSItemContentTypes</key>\n\t\t\t<array>\n\t\t\t\t<string>io.wonderforge.gooey.document</string>",
        ] {
            assert!(plist.contains(want), "{want}\nnot in\n{plist}");
        }
        assert_eq!(
            macos_text::bundle_identifier(&plist),
            Some("io.wonderforge.gooey")
        );
    }

    #[test]
    fn macos_bundle_ownership_is_strict() {
        use macos_text::{Bundle, bundle_at, bundle_identifier};
        // The identifier must be the key's own string, exactly.
        let plist = |id: &str| {
            format!("<dict>\n\t<key>CFBundleIdentifier</key>\n\t<string>{id}</string>\n</dict>")
        };
        assert_eq!(
            bundle_identifier(&plist("io.wonderforge.gooey")),
            Some("io.wonderforge.gooey")
        );
        assert_eq!(
            bundle_identifier(&plist("io.wonderforge.gooey.x")),
            Some("io.wonderforge.gooey.x")
        );
        assert_eq!(
            bundle_identifier(&plist(" io.wonderforge.gooey")),
            Some(" io.wonderforge.gooey")
        );
        // Our identifier elsewhere in the file does not make it ours.
        let elsewhere = "<key>CFBundleName</key><string>io.wonderforge.gooey</string>";
        assert_eq!(bundle_identifier(elsewhere), None);

        let root = std::env::temp_dir().join(format!("gooey-bundle-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&root);
        let app = root.join("Gooey.app");
        assert_eq!(bundle_at(&app), Bundle::Absent);
        std::fs::create_dir_all(&app).unwrap();
        assert_eq!(bundle_at(&app), Bundle::Empty);
        // Not empty, and no readable Info.plist: someone else's.
        std::fs::create_dir_all(app.join("Contents")).unwrap();
        assert!(matches!(bundle_at(&app), Bundle::Other(_)));
        let info = app.join("Contents").join("Info.plist");
        std::fs::write(&info, plist("com.example.gooey")).unwrap();
        assert!(matches!(bundle_at(&app), Bundle::Other(why) if why.contains("com.example.gooey")));
        std::fs::write(&info, "<dict/>").unwrap();
        assert!(matches!(bundle_at(&app), Bundle::Other(_)));
        std::fs::write(&info, macos_text::info_plist()).unwrap();
        assert_eq!(bundle_at(&app), Bundle::Ours);
        // A file where the bundle should be.
        std::fs::remove_dir_all(&app).unwrap();
        std::fs::write(&app, "x").unwrap();
        assert!(matches!(bundle_at(&app), Bundle::Other(_)));
        std::fs::remove_dir_all(&root).unwrap();
    }

    /// A [`macos_text::Finish`] that records each step and fails the one
    /// named.
    struct FakeFinish {
        fail: Option<&'static str>,
        steps: Vec<String>,
    }

    impl FakeFinish {
        fn new(fail: Option<&'static str>) -> FakeFinish {
            FakeFinish {
                fail,
                steps: Vec::new(),
            }
        }

        fn step(&mut self, name: &'static str, app: Option<&Path>) -> Result<(), String> {
            // Each step sees the bundle as it is then.
            let state = app.map(|a| format!(" {:?}", macos_text::bundle_at(a)));
            self.steps
                .push(format!("{name}{}", state.unwrap_or_default()));
            match self.fail {
                Some(f) if f == name => Err(format!("{name} failed")),
                _ => Ok(()),
            }
        }
    }

    impl macos_text::Finish for FakeFinish {
        fn sign(&mut self, app: &Path) -> Result<(), String> {
            self.step("sign", Some(app))
        }
        fn register(&mut self, app: &Path) -> Result<(), String> {
            self.step("register", Some(app))
        }
        fn set_default(&mut self) -> Result<(), String> {
            self.step("set_default", None)
        }
        fn unregister(&mut self, app: &Path) -> Result<(), String> {
            self.step("unregister", Some(app))
        }
    }

    #[test]
    fn a_failed_first_register_leaves_no_bundle() {
        use macos_text::{Bundle, bundle_at, write_bundle};
        let root = std::env::temp_dir().join(format!("gooey-bundle-w-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&root);
        std::fs::create_dir_all(&root).unwrap();
        let app = root.join("Gooey.app");
        let exe = root.join("gooey-exe");
        std::fs::write(&exe, "binary").unwrap();
        let missing = root.join("no such exe");

        // The copy fails: nothing ran, and nothing is left behind.
        let mut f = FakeFinish::new(None);
        let e = write_bundle(&app, &missing, &mut f).unwrap_err();
        assert!(e.contains("copying"), "{e}");
        assert!(f.steps.is_empty(), "{:?}", f.steps);
        assert_eq!(bundle_at(&app), Bundle::Absent);

        // Signing fails: removed, and nothing to unregister.
        let mut f = FakeFinish::new(Some("sign"));
        assert_eq!(write_bundle(&app, &exe, &mut f).unwrap_err(), "sign failed");
        assert_eq!(f.steps, ["sign Ours"]);
        assert_eq!(bundle_at(&app), Bundle::Absent);

        // After lsregister -f ran (it failed, or a later step did), the
        // rollback unregisters while the bundle is still there, then
        // removes it.
        for fail in ["register", "set_default"] {
            let mut f = FakeFinish::new(Some(fail));
            let e = write_bundle(&app, &exe, &mut f).unwrap_err();
            assert_eq!(e, format!("{fail} failed"));
            let want: &[&str] = if fail == "register" {
                &["sign Ours", "register Ours", "unregister Ours"]
            } else {
                &[
                    "sign Ours",
                    "register Ours",
                    "set_default",
                    "unregister Ours",
                ]
            };
            assert_eq!(f.steps, want);
            assert_eq!(bundle_at(&app), Bundle::Absent);
        }

        // A second register succeeds, with the plist and the copy.
        let mut f = FakeFinish::new(None);
        write_bundle(&app, &exe, &mut f).unwrap();
        assert_eq!(f.steps, ["sign Ours", "register Ours", "set_default"]);
        assert_eq!(bundle_at(&app), Bundle::Ours);
        let copy = app.join("Contents/MacOS/gooey");
        assert_eq!(std::fs::read_to_string(&copy).unwrap(), "binary");
        assert!(!app.join("Contents/MacOS/.gooey.part").exists());

        // A failure on our existing bundle keeps it, and its registration.
        let mut f = FakeFinish::new(Some("set_default"));
        assert!(write_bundle(&app, &exe, &mut f).is_err());
        assert!(!f.steps.iter().any(|s| s.starts_with("unregister")));
        assert_eq!(bundle_at(&app), Bundle::Ours);

        // Someone else's bundle is not touched.
        std::fs::write(
            app.join("Contents/Info.plist"),
            "<key>CFBundleIdentifier</key><string>com.example</string>",
        )
        .unwrap();
        let mut f = FakeFinish::new(None);
        assert!(write_bundle(&app, &exe, &mut f).is_err());
        assert!(f.steps.is_empty());
        assert!(app.join("Contents/MacOS/gooey").exists());
        std::fs::remove_dir_all(&root).unwrap();
    }

    #[test]
    fn windows_unregister_plan_keeps_other_values() {
        use windows_text::{ExtPlan, ext_plan};
        let plan = |clear_default, delete_key| ExtPlan {
            clear_default,
            delete_key,
        };
        // Only our default value: clear it, and the key goes.
        assert_eq!(ext_plan(Some("Gooey.Document"), 1, 0), plan(true, true));
        // Our default plus another value (OpenWithProgids is a subkey; a
        // Content Type value is a value): clear ours, keep the key.
        assert_eq!(ext_plan(Some("Gooey.Document"), 2, 0), plan(true, false));
        assert_eq!(ext_plan(Some("Gooey.Document"), 1, 1), plan(true, false));
        // Another app's default: touch nothing.
        assert_eq!(ext_plan(Some("Other.Doc"), 1, 0), plan(false, false));
        assert_eq!(ext_plan(Some("gooey.document"), 1, 0), plan(false, false));
        // No default value, or not a string: the values stay.
        assert_eq!(ext_plan(None, 1, 0), plan(false, false));
        assert_eq!(ext_plan(None, 0, 1), plan(false, false));
        // An empty key is ours to remove.
        assert_eq!(ext_plan(None, 0, 0), plan(false, true));
    }

    /// The XDG registration with its tools faked on `PATH`.
    #[cfg(unix)]
    mod linux {
        use super::super::xdg;
        use std::ffi::{OsStr, OsString};
        use std::os::unix::fs::PermissionsExt;
        use std::path::{Path, PathBuf};

        struct Fake {
            root: PathBuf,
            data: PathBuf,
            bin: PathBuf,
            log: PathBuf,
        }

        impl Fake {
            /// A data directory and a `bin` with `tools`, each a script
            /// that records its name and arguments in `log`.
            fn new(name: &str, tools: &[&str]) -> Fake {
                let root = std::env::temp_dir()
                    .join(format!("gooey-register-{}-{name}", std::process::id()));
                let _ = std::fs::remove_dir_all(&root);
                let data = root.join("data dir");
                let bin = root.join("bin");
                let log = root.join("log");
                std::fs::create_dir_all(&bin).unwrap();
                for tool in tools {
                    let script = bin.join(tool);
                    std::fs::write(
                        &script,
                        format!(
                            "#!/bin/sh\nprintf '%s' '{tool}' >> '{}'\nfor a in \"$@\"; do printf ' [%s]' \"$a\" >> '{}'; done\necho >> '{}'\n",
                            log.display(),
                            log.display(),
                            log.display()
                        ),
                    )
                    .unwrap();
                    std::fs::set_permissions(&script, std::fs::Permissions::from_mode(0o755))
                        .unwrap();
                }
                Fake {
                    root,
                    data,
                    bin,
                    log,
                }
            }

            fn path(&self) -> OsString {
                self.bin.clone().into_os_string()
            }

            fn log(&self) -> String {
                std::fs::read_to_string(&self.log).unwrap_or_default()
            }

            fn register(&self, exe: &Path) -> Vec<String> {
                let mut warned = Vec::new();
                xdg::register(&self.data, exe, Some(&self.path()), &mut |w| warned.push(w))
                    .unwrap();
                warned
            }

            fn unregister(&self) -> Vec<String> {
                let mut warned = Vec::new();
                xdg::unregister(&self.data, Some(&self.path()), &mut |w| warned.push(w)).unwrap();
                warned
            }
        }

        impl Drop for Fake {
            fn drop(&mut self) {
                let _ = std::fs::remove_dir_all(&self.root);
            }
        }

        const TOOLS: &[&str] = &[
            "update-mime-database",
            "update-desktop-database",
            "xdg-mime",
        ];

        /// A path in a message shows a byte that is not UTF-8 as `\xNN`,
        /// not as U+FFFD, which hides the byte.
        #[test]
        fn a_path_in_an_error_shows_its_invalid_bytes() {
            use std::os::unix::ffi::OsStrExt;
            let f = Fake::new("bytes", &[]);
            let bad = Path::new(OsStr::from_bytes(b"a\xffb"));
            let fails = |data: &Path, exe: &Path| {
                xdg::register(data, exe, Some(&f.path()), &mut |w| panic!("warned {w}"))
                    .unwrap_err()
            };
            let e = fails(&f.data, bad);
            assert_eq!(e, r"a\xffb is not valid UTF-8");
            // No directory can be made below a file.
            let file = f.root.join("file");
            std::fs::write(&file, "").unwrap();
            let e = fails(&file.join(bad), Path::new("/usr/bin/gooey"));
            assert!(e.contains(r"/file/a\xffb/"), "{e}");
        }

        #[test]
        fn linux_register_writes_mime_and_desktop() {
            let f = Fake::new("writes", TOOLS);
            let warned = f.register(Path::new("/opt/my apps/gooey"));
            assert!(warned.is_empty(), "{warned:?}");
            assert_eq!(
                std::fs::read_to_string(f.data.join("mime/packages/gooey.xml")).unwrap(),
                xdg::mime_xml()
            );
            assert_eq!(
                std::fs::read_to_string(f.data.join("applications/gooey.desktop")).unwrap(),
                xdg::desktop_entry("/opt/my apps/gooey")
            );
            let data = f.data.display();
            assert_eq!(
                f.log(),
                format!(
                    "update-mime-database [{data}/mime]\nupdate-desktop-database [{data}/applications]\nxdg-mime [default] [gooey.desktop] [application/x-gooey]\n"
                )
            );
        }

        #[test]
        fn a_missing_tool_is_reported_and_skipped() {
            let f = Fake::new("missing", &["update-mime-database"]);
            let warned = f.register(Path::new("/usr/bin/gooey"));
            assert_eq!(
                warned,
                [
                    "update-desktop-database is not installed; skipped",
                    "xdg-mime is not installed; skipped"
                ]
            );
            assert!(f.data.join("applications/gooey.desktop").is_file());
            assert!(f.log().starts_with("update-mime-database "));
        }

        #[test]
        fn register_twice_is_idempotent() {
            let f = Fake::new("twice", TOOLS);
            f.register(Path::new("/usr/bin/gooey"));
            f.register(Path::new("/usr/bin/gooey"));
            let mut files = Vec::new();
            for dir in ["mime/packages", "applications"] {
                for e in std::fs::read_dir(f.data.join(dir)).unwrap() {
                    files.push(e.unwrap().file_name().into_string().unwrap());
                }
            }
            files.sort();
            assert_eq!(files, ["gooey.desktop", "gooey.xml"]);
            let desktop =
                std::fs::read_to_string(f.data.join("applications/gooey.desktop")).unwrap();
            assert_eq!(desktop, xdg::desktop_entry("/usr/bin/gooey"));
        }

        #[test]
        fn unregister_without_register_is_ok() {
            let f = Fake::new("unreg-none", TOOLS);
            assert!(f.unregister().is_empty());
            // Nothing was there, so no database needed a refresh.
            assert_eq!(f.log(), "");
        }

        #[test]
        fn unregister_removes_only_its_own_files() {
            let f = Fake::new("unreg", TOOLS);
            f.register(Path::new("/usr/bin/gooey"));
            let other = f.data.join("applications/other.desktop");
            std::fs::write(&other, "[Desktop Entry]\n").unwrap();
            let other_mime = f.data.join("mime/packages/other.xml");
            std::fs::write(&other_mime, "<mime-info/>").unwrap();
            assert!(f.unregister().is_empty());
            assert!(!f.data.join("applications/gooey.desktop").exists());
            assert!(!f.data.join("mime/packages/gooey.xml").exists());
            assert!(other.is_file() && other_mime.is_file());
            let data = f.data.display();
            let log = f.log();
            assert!(
                log.ends_with(&format!("update-desktop-database [{data}/applications]\n")),
                "{log}"
            );
        }
    }
}
