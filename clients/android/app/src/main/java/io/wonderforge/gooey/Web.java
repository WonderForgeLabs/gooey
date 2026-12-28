package io.wonderforge.gooey;

import android.app.Activity;
import android.graphics.Insets;
import android.view.WindowInsets;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.Map;

/** The web views of the app, and what the app's own pages are made of. */
final class Web {
    /** The address of the app's own pages. Google keeps this host for the purpose, so no site has it. */
    static final String HOME = "https://appassets.androidplatform.net/";

    /** What the app's own pages may load: the app's files, and nothing from a network. */
    private static final String POLICY =
            "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; connect-src 'self'; "
                    + "img-src 'self' data: blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'";

    private Web() {}

    /** Fills the activity with a web view that keeps clear of the system's bars and of the keyboard. */
    static WebView fill(Activity activity) {
        WebView web = new WebView(activity);
        web.getSettings().setAllowFileAccess(false);
        web.getSettings().setAllowContentAccess(false);
        web.setBackgroundColor(android.graphics.Color.TRANSPARENT);
        FrameLayout frame = new FrameLayout(activity);
        frame.addView(web);
        frame.setOnApplyWindowInsetsListener((view, insets) -> {
            Insets in = insets.getInsets(WindowInsets.Type.systemBars()
                    | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
            view.setPadding(in.left, in.top, in.right, in.bottom);
            return WindowInsets.CONSUMED;
        });
        activity.setContentView(frame);
        return web;
    }

    /** Shows only the app's own pages: every request is answered here, and none leaves the phone. */
    static final class Own extends WebViewClient {
        private final Activity activity;
        private final Files files;

        Own(Activity activity, Files files) {
            this.activity = activity;
            this.files = files;
        }

        @Override
        public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
            return true;
        }

        @Override
        public WebResourceResponse shouldInterceptRequest(WebView view, WebResourceRequest request) {
            String url = request.getUrl().buildUpon().clearQuery().fragment(null).build().toString();
            if (url.startsWith(HOME) && request.getMethod().equals("GET")) {
                try {
                    return answer(url.substring(HOME.length()));
                } catch (IOException e) {
                    // It is not there, as for a server.
                }
            }
            return new WebResourceResponse("text/plain", "utf-8", 404, "Not Found", Map.of(),
                    new ByteArrayInputStream(new byte[0]));
        }

        private WebResourceResponse answer(String path) throws IOException {
            if (path.startsWith("files/")) {
                return ok("text/xml", files.open(path.substring("files/".length())));
            }
            String name = path.isEmpty() ? "index.html" : path;
            return ok(type(name), activity.getAssets().open("web/" + name));
        }

        private static WebResourceResponse ok(String type, InputStream body) {
            return new WebResourceResponse(type, "utf-8", 200, "OK", Map.of(
                    "Content-Security-Policy", POLICY,
                    "X-Content-Type-Options", "nosniff",
                    "Cache-Control", "no-store"), body);
        }

        private static String type(String name) {
            switch (name.substring(name.lastIndexOf('.') + 1)) {
                case "html":
                    return "text/html";
                case "js":
                    return "text/javascript";
                case "css":
                    return "text/css";
                case "wasm":
                    return "application/wasm";
                default:
                    return "application/octet-stream";
            }
        }
    }
}
