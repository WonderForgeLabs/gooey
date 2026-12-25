//! What the page sends the host with `window.ipc.postMessage(json)`
//! (`docs/specs/2026-12-21-gooey-web-engine.md`, Surface 3).

use serde::Deserialize;
use serde::de::IgnoredAny;

use crate::{Engine, Pick};

/// One message from the page.
#[derive(Debug, PartialEq, Eq)]
pub(crate) enum Ipc {
    /// The picker's answer.
    Pick(Pick),
    /// What the document asks for is allowed.
    Allow,
    /// The picker was dismissed, or the question was answered with no.
    Cancel,
    /// A `gooey.view.v0` input event, as the page sent it.
    Input(String),
    /// Not JSON, or not an object of one known key.
    Ignored,
}

/// The wire form: an object of exactly one key. `close` is not one: it
/// comes only from the host (Surface 2).
#[derive(Deserialize)]
#[serde(rename_all = "lowercase")]
enum Message {
    Pick(WirePick),
    Allow(IgnoredAny),
    Cancel(IgnoredAny),
    Keys(IgnoredAny),
    Click(IgnoredAny),
    Mouse(IgnoredAny),
    Resize(IgnoredAny),
    Paste(IgnoredAny),
    Render(IgnoredAny),
}

#[derive(Deserialize)]
struct WirePick {
    engine: String,
    #[serde(default)]
    always: bool,
}

/// Reads one message. Input events pass on as the page wrote them; the
/// player parses them.
pub(crate) fn parse(text: &str) -> Ipc {
    match serde_json::from_str::<Message>(text) {
        Ok(Message::Pick(pick)) => match engine(&pick.engine) {
            Some(engine) => Ipc::Pick(Pick {
                engine,
                always: pick.always,
            }),
            None => Ipc::Ignored,
        },
        Ok(Message::Allow(_)) => Ipc::Allow,
        Ok(Message::Cancel(_)) => Ipc::Cancel,
        Ok(
            Message::Keys(_)
            | Message::Click(_)
            | Message::Mouse(_)
            | Message::Resize(_)
            | Message::Paste(_)
            | Message::Render(_),
        ) => Ipc::Input(text.to_owned()),
        Err(_) => Ipc::Ignored,
    }
}

fn engine(name: &str) -> Option<Engine> {
    match name {
        "console" => Some(Engine::Console),
        "web" => Some(Engine::Web),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn pick_message_parses() {
        assert_eq!(
            parse(r#"{"pick":{"engine":"web","always":true}}"#),
            Ipc::Pick(Pick {
                engine: Engine::Web,
                always: true
            })
        );
        assert_eq!(
            parse(r#"{"pick":{"engine":"console","always":false}}"#),
            Ipc::Pick(Pick {
                engine: Engine::Console,
                always: false
            })
        );
    }

    #[test]
    fn allow_and_cancel_messages_parse() {
        assert_eq!(parse(r#"{"allow":{}}"#), Ipc::Allow);
        assert_eq!(parse(r#"{"cancel":{}}"#), Ipc::Cancel);
    }

    #[test]
    fn input_events_pass_on_unchanged() {
        for event in [
            r#"{"keys":{"text":"abc"}}"#,
            r#"{"keys":{"gestures":["tab","ctrl+n"]}}"#,
            r#"{"click":{"x":12,"y":3}}"#,
            r#"{"mouse":{"kind":"press","x":1,"y":2,"button":"left"}}"#,
            r#"{"resize":{"cols":100,"rows":30}}"#,
            r#"{"paste":{"text":"two\nlines"}}"#,
            r#"{"render":"desktop"}"#,
        ] {
            assert_eq!(parse(event), Ipc::Input(event.to_owned()), "{event}");
        }
    }

    #[test]
    fn a_close_from_the_page_is_dropped() {
        assert_eq!(parse(r#"{"close":{}}"#), Ipc::Ignored);
    }

    #[test]
    fn unknown_ipc_is_ignored() {
        for text in [
            "",
            "not json",
            "[]",
            "{}",
            r#"{"scroll":{"y":3}}"#,
            r#"{"pick":{"engine":"vr","always":true}}"#,
            r#"{"pick":{"always":true}}"#,
            r#"{"cancel":{},"keys":{"text":"a"}}"#,
        ] {
            assert_eq!(parse(text), Ipc::Ignored, "{text:?}");
        }
    }
}
