# Forms, settings and formatting

Three small packages that sit on the property graph and add nothing to it:
`validate` says whether a value is good, `settings` keeps values between
runs, and `format` turns a value into text. Each returns ordinary
properties, so a page binds them like any other and repaints by the same
rule.

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **format** | Foundations | `format` | prop | programs |
| **validate** | Foundations | `validate` | prop | markup, programs |
| **settings** | Foundations | `settings` | prop | programs |

<!-- /arch:card -->

```mermaid
flowchart LR
  value["a source property,<br/>such as a name"] --> error["validate.Field:<br/>a message, or nothing"]
  error --> all["validate.All"]
  all -->|"NewCommand(save).When(valid)"| button["the save button dims itself"]
  error --> shown["the field, and a Text under it"]
  number["a size, a time"] --> text["format.Bytes, format.RelTime"]
  text --> label["a Text"]
  store["settings.Store"] -->|"Value(key, default)"| value
  value -->|"a change marks the store"| save["one write, of the whole document"]
  save --> provider["a Provider: a file, memory, or the host's own"]
```

## Validation is a computed

A rule is a function from a value to a message, and an empty message means
valid. `validate.Field` runs a list of rules over a property and returns the
first message as a computed. There is no event and no interface to
implement.

- **When it runs**: when something reads the message, which is at a frame.
  It is not a hook on keys.
- **A rule about two fields** reads the other one (`validate.Compare`), and
  that read is the subscription. Changing the password checks its repeat.
- **A whole form** is `validate.All` over its fields. Bound to a command's
  `When`, it dims the button and refuses the press. It is the one eager part:
  it looks when a field changes and sets its own property only when the answer
  turns, so typing in a valid form does not repaint the button.
- **In markup**, `<Validate>` on a `TextBox` builds the same thing, from
  `markup/validate.go`. An app adds its own rules by name in
  `Context.Rules`.

The message can show in the form as a bound `Text`, or float beside the
field as a `ValidationMarker`
([The built-in components](components.md)).

## Settings are properties that last

`settings.Value` returns the property for one key of a JSON document, such
as `"browser.lastSource"`. The document is flat: a key is one string, and no
tree has to be merged.

- **The app says where it is kept.** A `Provider` loads and saves bytes and
  knows nothing else. `File`, `UserFile` and `Memory` are given.
- **A change is saved once, later.** `Set` does not compare, so writing on
  each one would write for nothing. A change marks the store, the store
  encodes the whole document at most once for each batch of UI work, and it
  is written only if it differs from the last one.
- **The disk is not on the UI goroutine.** Writes run on a goroutine that
  `Start` begins and its stop ends, and an error comes back through `post`.
- **State is a second store.** What a program remembers about itself, such
  as a scroll position, goes in a document of its own, not among what a
  person edits.

## Formatting is a computed

Each formatter has two forms: a function (`format.FormatBytes`) and a
property over a property (`format.Bytes`). XAML has converters for this. Here
it is one more computed, made where the app wires its values.

Relative time is the one that needs care. "3 minutes ago" changes while the
time it describes does not, so `RelTime` also takes a clock property, and
something must set that clock.

## How to use them

[Forms](../learn/howto/howto-forms.md),
[Formatting](../learn/howto/howto-format.md), and `cmd/prefs` for settings.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-12 | [A setting is an ordinary property, and the host owns where it is kept](../specs/2026-08-12-settings-store.md) | Built |  |
| 2026-08-10 | [A validator is a computed property, so the graph is what notifies](../specs/2026-08-10-validation-core.md) | Built |  |
| 2026-08-10 | [A formatter is a computed property, so formatted text repaints itself](../specs/2026-08-10-format-constructors.md) | Built |  |

<!-- /arch:records -->
