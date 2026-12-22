//! The scripts the host runs in the page with `evaluate_script`
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surface 3). Every value
//! goes in as JSON with `<`, U+2028 and U+2029 escaped, so no text in it
//! can end the call early, close a `<script>` element, or end a line in
//! an engine older than ES2019.

use std::path::Path;

use serde_json::{Value, json};

use crate::Engine;

/// `window.gooey.tree(msg)`. Fails when `msg` is not JSON.
pub(crate) fn tree(msg: &str) -> serde_json::Result<String> {
    let msg: Value = serde_json::from_str(msg)?;
    Ok(format!("window.gooey.tree({});", js(&msg)))
}

/// `window.gooey.picker(req)` for `file` and the engines on offer.
pub(crate) fn picker(file: &Path, engines: &[Engine]) -> String {
    let req = json!({
        "file": shown_name(file),
        "engines": engines.iter().map(|e| name(*e)).collect::<Vec<_>>(),
    });
    format!("window.gooey.picker({});", js(&req))
}

/// Puts `message` in place of the page's content: the document did not
/// run, and the window shows why.
pub(crate) fn error(message: &str) -> String {
    let message = js(&Value::from(message));
    format!(
        r#"(function (message) {{
  var main = document.createElement("main");
  main.setAttribute("role", "alert");
  main.style.cssText = "font: 15px/1.5 system-ui, sans-serif; padding: 2em; max-width: 60em;";
  var heading = document.createElement("h1");
  heading.style.cssText = "font-size: 1.25em; margin: 0 0 1em;";
  heading.textContent = "The document could not run";
  var text = document.createElement("pre");
  text.style.cssText = "font: 13px/1.5 ui-monospace, monospace; white-space: pre-wrap; margin: 0;";
  text.textContent = message;
  main.append(heading, text);
  document.documentElement.style.colorScheme = "light dark";
  document.body.replaceChildren(main);
}})({message});"#
    )
}

/// The name the picker and the window title show for `file`.
pub(crate) fn shown_name(file: &Path) -> String {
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

/// `value` as a JS expression that evaluates to it.
fn js(value: &Value) -> String {
    let json = value.to_string();
    let mut out = String::with_capacity(json.len());
    for c in json.chars() {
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

    use super::*;

    /// The argument of `window.gooey.<call>(…);`.
    fn argument<'a>(script: &'a str, call: &str) -> &'a str {
        let open = format!("window.gooey.{call}(");
        script
            .strip_prefix(&open)
            .and_then(|s| s.strip_suffix(");"))
            .unwrap_or_else(|| panic!("not one {call} call: {script}"))
    }

    #[test]
    fn tree_script_escapes_the_message() {
        let msg = json!({
            "v": 0,
            "rev": 1,
            "title": "</script><script>alert(1)</script>",
            "root": {
                "id": "r",
                "role": "text",
                "label": "say \"hi\" and 'bye'\\ \u{2028}line\u{2029}para <!-- x -->",
                "bounds": {"x": 0, "y": 0, "w": 120, "h": 1}
            }
        });
        let script = tree(&msg.to_string()).unwrap();
        let arg = argument(&script, "tree");
        // Nothing that could end the call, a <script> element or a line.
        assert!(!arg.contains('<'), "{arg}");
        assert!(
            !arg.contains('\u{2028}') && !arg.contains('\u{2029}'),
            "{arg}"
        );
        // The argument is JSON, so it is a JS expression for the same
        // object (ECMA-262 JSON superset).
        let back: Value = serde_json::from_str(arg).unwrap();
        assert_eq!(back, msg);

        // Where Node is installed, it runs the script and gets the same object.
        if let Ok(out) = Command::new("node")
            .arg("-e")
            .arg(format!(
                "var got; var window = {{gooey: {{tree: function (m) {{ got = m; }}}}}};\n{script}\nprocess.stdout.write(JSON.stringify(got));"
            ))
            .output()
        {
            assert!(out.status.success(), "{}", String::from_utf8_lossy(&out.stderr));
            let got: Value = serde_json::from_slice(&out.stdout).unwrap();
            assert_eq!(got, msg);
        }
    }

    #[test]
    fn a_tree_that_is_not_json_is_refused() {
        assert!(tree(r#"1); window.ipc.postMessage("x"); ("#).is_err());
    }

    #[test]
    fn picker_script_names_the_file_and_the_engines() {
        let script = picker(
            Path::new("/home/a b/notes ü.gooey"),
            &[Engine::Console, Engine::Web],
        );
        let arg: Value = serde_json::from_str(argument(&script, "picker")).unwrap();
        assert_eq!(
            arg,
            json!({"file": "notes ü.gooey", "engines": ["console", "web"]})
        );
    }

    #[test]
    fn error_script_carries_the_message_as_a_string() {
        let script = error("bad.gooey:3: unknown element </script>\u{2028}");
        assert!(!script.contains("</script>"), "{script}");
        assert!(!script.contains('\u{2028}'), "{script}");
        let tail = "})(\"bad.gooey:3: unknown element \\u003c/script>\\u2028\");";
        assert!(script.ends_with(tail), "{script}");
    }
}
