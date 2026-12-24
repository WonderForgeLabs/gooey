// The page that the Go package grpc/web serves: one surface, over the same
// address the page came from.

import { createRoot } from "react-dom/client";
import { connectTransport, Gooey } from "../src/index.ts";
import "../src/gooey.css";
import "./page.css";

const main = document.getElementById("gooey")!;
const transport = connectTransport({
  surface: main.dataset.surface ?? "",
  // The page's own directory, so any prefix works. connect-web adds the slash.
  baseUrl: new URL(".", location.href).href.replace(/\/$/, ""),
});
createRoot(main).render(<Gooey transport={transport} client="gooey-web-page" />);
