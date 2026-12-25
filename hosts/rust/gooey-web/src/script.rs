//! The scripts the host runs in the page with `evaluate_script`
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surface 3): each is
//! `window.gooey.<function>(JSON.parse(<literal>))`, the message's JSON
//! text passed as a string and parsed in the page, never spliced in as an
//! object literal. In the literal `<`, U+2028 and U+2029 are escaped too,
//! so no text in it can close a `<script>` element or end a line in an
//! engine older than ES2019.

use std::path::Path;

use serde::de::IgnoredAny;
use serde_json::json;

use crate::Engine;

/// `window.gooey.tree(…)`, or None when `msg` is not JSON.
pub(crate) fn tree(msg: &str) -> Option<String> {
    serde_json::from_str::<IgnoredAny>(msg).ok()?;
    Some(call("tree", msg))
}

/// `window.gooey.picker(…)`: the document's base name and the engines on
/// offer, in order.
pub(crate) fn picker(file: &Path, engines: &[Engine]) -> String {
    let req = json!({
        "file": base_name(file),
        "engines": engines.iter().map(|e| name(*e)).collect::<Vec<_>>(),
    });
    call("picker", &req.to_string())
}

/// `window.gooey.ask(…)`: what the document wants, for an answer.
pub(crate) fn ask(file: &str, lines: &[String]) -> String {
    call("ask", &json!({ "file": file, "lines": lines }).to_string())
}

/// `window.gooey.error(…)`: `message` in place of the app or the picker.
pub(crate) fn error(message: &str) -> String {
    call("error", &json!({ "message": message }).to_string())
}

/// The name the picker and the window title show for `file`.
pub(crate) fn base_name(file: &Path) -> String {
    match file.file_name() {
        Some(name) => name.to_string_lossy().into_owned(),
        None => file.display().to_string(),
    }
}

fn name(engine: Engine) -> &'static str {
    match engine {
        Engine::Console => "console",
        Engine::Web => "web",
    }
}

fn call(function: &str, json: &str) -> String {
    format!("window.gooey.{function}(JSON.parse({}));", literal(json))
}

/// `text` as a JS string literal.
fn literal(text: &str) -> String {
    let quoted = serde_json::to_string(text).expect("a string always serializes");
    let mut out = String::with_capacity(quoted.len());
    for c in quoted.chars() {
        match c {
            '<' => out.push_str("\\u003c"),
            '\u{2028}' => out.push_str("\\u2028"),
            '\u{2029}' => out.push_str("\\u2029"),
            c => out.push(c),
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use std::process::Command;

    use serde_json::Value;

    use super::*;

    /// The JSON text a `window.gooey.<function>` script passes.
    fn passed(script: &str, function: &str) -> String {
        let open = format!("window.gooey.{function}(JSON.parse(");
        let literal = script
            .strip_prefix(&open)
            .and_then(|s| s.strip_suffix("));"))
            .unwrap_or_else(|| panic!("not one {function} call: {script}"));
        // The literal is a JSON string, so it is a JS string literal with
        // the same value (ECMA-262's JSON superset).
        serde_json::from_str(literal).unwrap()
    }

    /// Where Node is installed, it runs `script` against a page whose
    /// `window.gooey.<function>` keeps its argument, and returns the
    /// argument's JSON with the names of its own keys. None without Node;
    /// under CI (`CI` set) a missing Node fails instead, so CI never skips
    /// the check.
    fn in_node(script: &str, function: &str) -> Option<(Value, Vec<String>)> {
        let program = format!(
            "var got; var window = {{gooey: {{{function}: function (m) {{ got = m; }}}}}};\n\
             {script}\n\
             process.stdout.write(JSON.stringify([got, Object.keys(got)]));"
        );
        let out = match Command::new("node").arg("-e").arg(program).output() {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                assert!(
                    std::env::var_os("CI").is_none(),
                    "node is not on PATH, and CI must run the script in it"
                );
                eprintln!("skipped: node is not on PATH, so the script is not run");
                return None;
            }
            Err(e) => panic!("running node: {e}"),
            Ok(out) => out,
        };
        assert!(
            out.status.success(),
            "{}",
            String::from_utf8_lossy(&out.stderr)
        );
        let (got, keys): (Value, Vec<String>) = serde_json::from_slice(&out.stdout).unwrap();
        Some((got, keys))
    }

    #[test]
    fn tree_script_escapes_the_message() {
        let msg = json!({
            "v": 0,
            "rev": 1,
            "title": "</script><script>alert(1)</script>",
            "__proto__": {"polluted": true},
            "root": {
                "id": "r",
                "role": "text",
                "label": "say \"hi\" and 'bye'\\ \u{2028}line\u{2029}para <!-- x --> ${x} `y`",
                "bounds": {"x": 0, "y": 0, "w": 120, "h": 1}
            }
        });
        let text = msg.to_string();
        let script = tree(&text).unwrap();
        // Nothing that could close a <script> element or end a line.
        assert!(!script.contains('<'), "{script}");
        assert!(
            !script.contains('\u{2028}') && !script.contains('\u{2029}'),
            "{script}"
        );
        // The page gets the published text itself.
        assert_eq!(passed(&script, "tree"), text);
        if let Some((got, keys)) = in_node(&script, "tree") {
            assert_eq!(got, msg);
            // JSON.parse makes __proto__ an own key, as an object literal
            // would not.
            assert!(keys.contains(&"__proto__".to_owned()), "{keys:?}");
        }
    }

    #[test]
    fn a_tree_that_is_not_json_is_dropped() {
        assert_eq!(tree(r#"1); window.ipc.postMessage("x"); ("#), None);
        assert_eq!(tree(""), None);
    }

    #[test]
    fn picker_script_names_the_base_name_and_the_engines_in_order() {
        let file = Path::new("/home/a b/notes ü.gooey");
        let script = picker(file, &[Engine::Web, Engine::Console]);
        let req: Value = serde_json::from_str(&passed(&script, "picker")).unwrap();
        assert_eq!(
            req,
            json!({"file": "notes ü.gooey", "engines": ["web", "console"]})
        );
    }

    #[test]
    fn error_script_passes_the_message_as_text() {
        let message = "bad.gooey:3: unknown element </script>\u{2028}<b>x</b>";
        let script = error(message);
        assert!(!script.contains('<'), "{script}");
        let arg: Value = serde_json::from_str(&passed(&script, "error")).unwrap();
        assert_eq!(arg, json!({ "message": message }));
        if let Some((got, _)) = in_node(&script, "error") {
            assert_eq!(got, json!({ "message": message }));
        }
    }
}
