// The Web engine's page: it draws the running app's gooey.view.v0 tree
// and sends the window's input to the host
// (docs/specs/2026-12-21-gooey-web-engine.md, Surfaces 2 and 3). This
// stub shows only the name.

const name = document.createElement("main");
name.textContent = "gooey";
document.body.append(name);
