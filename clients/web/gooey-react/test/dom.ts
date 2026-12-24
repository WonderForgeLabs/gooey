// A DOM for React, in Node. Import it before react-dom.
import { JSDOM } from "jsdom";

const { window } = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://host.example/status/", pretendToBeVisual: true });
for (const [name, value] of Object.entries({
  window, document: window.document, location: window.location, IS_REACT_ACT_ENVIRONMENT: true,
})) {
  Object.defineProperty(globalThis, name, { value, configurable: true, writable: true });
}
export { window };
