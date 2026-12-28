package io.wonderforge.gooey;

import android.app.Activity;
import android.content.Intent;
import android.content.res.Configuration;
import android.graphics.Insets;
import android.net.Uri;
import android.os.Bundle;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.Toast;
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
        Frame frame = new Frame(activity);
        frame.addView(web);
        frame.setOnApplyWindowInsetsListener((view, insets) -> {
            Insets in = insets.getInsets(WindowInsets.Type.systemBars()
                    | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
            view.setPadding(in.left, in.top, in.right, in.bottom);
            return WindowInsets.CONSUMED;
        });
        activity.setContentView(frame);
        frame.paint();
        return web;
    }

    /**
     * What shows around the page: its paper, under the system's bars. The
     * page itself turns dark with the phone while it is open, so this does.
     */
    private static final class Frame extends FrameLayout {
        private static final int BARS = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
                | WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;

        private final Activity activity;

        Frame(Activity activity) {
            super(activity);
            this.activity = activity;
        }

        void paint() {
            setBackgroundColor(activity.getColor(R.color.paper));
            WindowInsetsController bars = activity.getWindow().getInsetsController();
            if (bars != null) bars.setSystemBarsAppearance(getResources().getBoolean(R.bool.light) ? BARS : 0, BARS);
        }

        @Override
        protected void onConfigurationChanged(Configuration to) {
            super.onConfigurationChanged(to);
            paint();
        }
    }

    /**
     * Android ended the program that draws the pages: one asked for too much
     * memory, say. It draws every page of the app, so each web view is told,
     * and one that says nothing ends the app with it. The home page starts
     * again. Any other page closes, because it may be the one that did it.
     */
    static boolean ended(Activity activity) {
        if (activity instanceof HomeActivity) {
            activity.recreate();
        } else {
            Toast.makeText(activity, R.string.page_ended, Toast.LENGTH_LONG).show();
            activity.finish();
        }
        return true;
    }

    /** Opens address in a tab of the phone's browser, over the page that asks for it. */
    static Intent tab(String address) {
        Bundle extras = new Bundle();
        // A browser that knows no such tab opens an ordinary one.
        extras.putBinder("android.support.customtabs.extra.SESSION", null);
        extras.putInt("android.support.customtabs.extra.TITLE_VISIBILITY", 1);
        return new Intent(Intent.ACTION_VIEW, Uri.parse(address)).putExtras(extras);
    }

    /** The answer to a request that is refused. */
    static WebResourceResponse nothing() {
        return new WebResourceResponse("text/plain", "utf-8", 404, "Not Found", Map.of(),
                new ByteArrayInputStream(new byte[0]));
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
        public boolean onRenderProcessGone(WebView view, RenderProcessGoneDetail detail) {
            return ended(activity);
        }

        @Override
        public WebResourceResponse shouldInterceptRequest(WebView view, WebResourceRequest request) {
            String path = Rules.own(HOME, request.getMethod(), request.getUrl().toString());
            try {
                if (path != null) return answer(path);
            } catch (IOException e) {
                // It is not there, as for a server.
            }
            return nothing();
        }

        private WebResourceResponse answer(String path) throws IOException {
            if (path.startsWith("files/")) {
                return ok("text/xml", files.open(path.substring("files/".length())));
            }
            return ok(type(path), activity.getAssets().open("web/" + path));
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
