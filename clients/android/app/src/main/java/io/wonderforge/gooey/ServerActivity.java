package io.wonderforge.gooey;

import android.app.Activity;
import android.app.ActivityManager;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.net.http.SslError;
import android.os.Build;
import android.os.Bundle;
import android.view.KeyEvent;
import android.webkit.CookieManager;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.SslErrorHandler;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Toast;
import android.window.OnBackInvokedDispatcher;
import java.io.IOException;

/**
 * The page of one server, as the server sends it, with its login. It is a web
 * page like any other: this web view has nothing of the app's in it. One thing
 * is the app's: a sign-in at Pomerium runs in the phone's browser (FrontDoor).
 */
public final class ServerActivity extends Activity {
    private static final String NAME = "name";
    private static final int UPLOAD = 1;

    private WebView web;
    private Uri server;
    private ValueCallback<Uri[]> upload;

    /** The page to show after the sign-in that the server asks for, or null when it asks for none. */
    private String afterSignIn;
    /** Where the browser comes back to, while it has the sign-in. */
    private FrontDoor.Return signIn;
    private AlertDialog question;
    /** The person signs in on the page itself, as at any other login. */
    private boolean signInHere;
    /** They came back signed in, and no page has shown since. */
    private boolean signedIn;
    /** The server has shown a page. */
    private boolean shown;

    static Intent intent(Context context, String address, String name) {
        return new Intent(context, ServerActivity.class).setData(Uri.parse(address)).putExtra(NAME, name);
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = getIntent().getData();
        name(getIntent());

        web = Web.fill(this);
        HomeActivity.enableScripts(web);
        WebSettings settings = web.getSettings();
        settings.setDomStorageEnabled(true);
        settings.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        web.setWebViewClient(new Pages());
        web.setWebChromeClient(new Uploads());
        web.setDownloadListener((url, agent, disposition, type, length) -> say(R.string.no_download));
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                    OnBackInvokedDispatcher.PRIORITY_DEFAULT, this::back);
        }
        if (state == null || web.restoreState(state) == null) web.loadUrl(server.toString());
    }

    /** The same server again, maybe with a new name. Its page stays as it is. */
    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        name(intent);
    }

    private void name(Intent intent) {
        String name = intent.getStringExtra(NAME);
        setTitle(name);
        setTaskDescription(new ActivityManager.TaskDescription(name));
    }

    /** Back from the browser with no sign-in: the question is still open. */
    @Override
    protected void onResume() {
        super.onResume();
        if (signIn != null) askToSignIn();
    }

    @Override
    protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        web.saveState(state);
    }

    @Override
    protected void onPause() {
        super.onPause();
        // A login that the server has just given is kept, even if the system
        // ends the app now.
        CookieManager.getInstance().flush();
    }

    @Override
    protected void onDestroy() {
        endSignIn();
        web.destroy();
        super.onDestroy();
    }

    /** Before Android 13, Back is a key. */
    @Override
    public boolean onKeyUp(int code, KeyEvent event) {
        if (code == KeyEvent.KEYCODE_BACK && !event.isCanceled()
                && Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            back();
            return true;
        }
        return super.onKeyUp(code, event);
    }

    private void back() {
        if (web.canGoBack()) {
            web.goBack();
        } else {
            finish();
        }
    }

    private void askToSignIn() {
        if (question != null) question.dismiss();
        question = new AlertDialog.Builder(this)
                .setTitle(getString(R.string.sign_in_title, server.getHost()))
                .setMessage(signedIn ? R.string.sign_in_again : R.string.sign_in_text)
                .setPositiveButton(R.string.sign_in, (d, which) -> signIn())
                .setNegativeButton(R.string.sign_in_here, (d, which) -> {
                    signInHere = true;
                    endSignIn();
                    web.loadUrl(afterSignIn);
                })
                .setOnCancelListener(d -> {
                    endSignIn();
                    // Behind the question is the page that asked, or none yet.
                    if (!shown) finish();
                })
                .show();
    }

    /** Opens the sign-in in the phone's browser. */
    private void signIn() {
        endSignIn();
        FrontDoor.Return back;
        try {
            back = new FrontDoor.Return(session -> runOnUiThread(() -> keep(session)));
        } catch (IOException e) {
            signInFailed();
            return;
        }
        signIn = back;
        new Thread(() -> {
            String address;
            try {
                address = FrontDoor.ask(server.toString(), back.address());
            } catch (IOException e) {
                address = null;
            }
            String to = address;
            runOnUiThread(() -> {
                if (signIn != back) return; // the person left, or tried again
                if (to == null) {
                    signInFailed();
                    return;
                }
                try {
                    startActivity(Web.tab(to));
                } catch (ActivityNotFoundException e) {
                    signInFailed();
                }
            });
        }).start();
    }

    private void signInFailed() {
        say(R.string.sign_in_failed);
        endSignIn();
        if (!isFinishing()) askToSignIn();
    }

    /** Gives the web view the session that the browser brought, and shows the page. */
    private void keep(String session) {
        if (signIn == null) return;
        endSignIn();
        CookieManager cookies = CookieManager.getInstance();
        cookies.setCookie(server.toString(), FrontDoor.cookie(session), kept -> {
            if (isDestroyed()) return;
            cookies.flush();
            signedIn = true;
            web.loadUrl(afterSignIn);
            // This page again, in place of the browser's tab over it.
            startActivity(intent(this, server.toString(), getTitle().toString())
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP));
        });
    }

    private void endSignIn() {
        if (question != null) question.dismiss();
        question = null;
        if (signIn != null) signIn.close();
        signIn = null;
    }

    private void say(int text) {
        Toast.makeText(this, text, Toast.LENGTH_LONG).show();
    }

    private final class Pages extends WebViewClient {
        @Override
        public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
            Uri to = request.getUrl();
            if (request.isForMainFrame() && !signInHere && FrontDoor.asks(server.toString(), to.toString())) {
                String page = FrontDoor.page(server.toString(), to.toString());
                afterSignIn = page == null ? server.toString() : page;
                askToSignIn();
                return true;
            }
            switch (Rules.link(server.getScheme(), server.getAuthority(), to.getScheme(), to.getAuthority())) {
                case OPEN:
                    return false;
                case NOT_HTTPS:
                    if (request.isForMainFrame()) say(R.string.not_https);
                    return true;
                case HAND_OVER:
                    if (request.hasGesture()) handOver(to);
                    return true;
                default:
                    return true;
            }
        }

        private void handOver(Uri to) {
            try {
                startActivity(new Intent(Intent.ACTION_VIEW, to));
            } catch (ActivityNotFoundException e) {
                say(R.string.no_app);
            }
        }

        @Override
        public WebResourceResponse shouldInterceptRequest(WebView view, WebResourceRequest request) {
            Uri to = request.getUrl();
            return Rules.loads(server.getScheme(), server.getAuthority(), to.getScheme(), to.getAuthority()) ? null : Web.nothing();
        }

        @Override
        public void onPageCommitVisible(WebView view, String url) {
            signedIn = false;
            shown = true;
        }

        @Override
        public boolean onRenderProcessGone(WebView view, RenderProcessGoneDetail detail) {
            return Web.ended(ServerActivity.this);
        }

        @Override
        public void onReceivedSslError(WebView view, SslErrorHandler handler, SslError error) {
            handler.cancel();
            say(R.string.not_trusted);
        }
    }

    /** A page's file field shows the phone's file picker. */
    private final class Uploads extends WebChromeClient {
        @Override
        public boolean onShowFileChooser(WebView view, ValueCallback<Uri[]> done, FileChooserParams params) {
            if (upload != null) upload.onReceiveValue(null);
            upload = done;
            try {
                startActivityForResult(params.createIntent(), UPLOAD);
            } catch (ActivityNotFoundException e) {
                upload = null;
                say(R.string.no_file_app);
                return false;
            }
            return true;
        }
    }

    @Override
    protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == UPLOAD && upload != null) {
            upload.onReceiveValue(WebChromeClient.FileChooserParams.parseResult(result, data));
            upload = null;
        }
    }
}
