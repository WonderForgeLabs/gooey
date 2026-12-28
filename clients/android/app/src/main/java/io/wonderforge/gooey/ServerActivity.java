package io.wonderforge.gooey;

import android.app.Activity;
import android.app.ActivityManager;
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

/**
 * The page of one server, as the server sends it, with its login. It is a web
 * page like any other: this web view has nothing of the app's in it.
 */
public final class ServerActivity extends Activity {
    private static final String NAME = "name";
    private static final int UPLOAD = 1;

    private WebView web;
    private Uri server;
    private ValueCallback<Uri[]> upload;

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

    private void say(int text) {
        Toast.makeText(this, text, Toast.LENGTH_LONG).show();
    }

    private final class Pages extends WebViewClient {
        @Override
        public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
            Uri to = request.getUrl();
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
