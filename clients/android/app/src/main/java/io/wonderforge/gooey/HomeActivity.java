package io.wonderforge.gooey;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.database.Cursor;
import android.net.Uri;
import android.os.Bundle;
import android.provider.OpenableColumns;
import android.webkit.JavascriptInterface;
import android.webkit.WebView;
import android.widget.Toast;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * The home page: a gooey page of the app's own (program/phone/home.gooey).
 * This is the only web view with {@link Bridge}, and it shows nothing that is
 * not in the app.
 */
public final class HomeActivity extends Activity {
    private static final int PICK = 1;

    private WebView web;
    private Files files;

    static Files files(Context context) {
        return new Files(new File(context.getFilesDir(), "gooey"));
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        files = files(this);
        web = Web.fill(this);
        enableScripts(web);
        web.setWebViewClient(new Web.Own(this, files));
        web.addJavascriptInterface(new Bridge(), "gooeyPhone");
        web.loadUrl(Web.HOME);
        if (state == null) take(getIntent());
    }

    /** The pages are programs: gooey itself runs in them. */
    @SuppressLint("SetJavaScriptEnabled")
    static void enableScripts(WebView web) {
        web.getSettings().setJavaScriptEnabled(true);
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        take(intent);
    }

    @Override
    protected void onDestroy() {
        web.destroy();
        super.onDestroy();
    }

    /** Opens the file that another app sent. */
    private void take(Intent intent) {
        if (Intent.ACTION_VIEW.equals(intent.getAction())) {
            open(intent.getData());
        } else if (Intent.ACTION_SEND.equals(intent.getAction())) {
            Object sent = intent.getExtras() == null ? null : intent.getExtras().get(Intent.EXTRA_STREAM);
            open(sent instanceof Uri ? (Uri) sent : null);
        }
    }

    @Override
    protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == PICK && result == RESULT_OK && data != null) open(data.getData());
    }

    /**
     * Keeps a copy of the file and shows its page. The file is another app's,
     * so its address has to be one that an app answers: a path could name a
     * file of this app.
     */
    private void open(Uri uri) {
        if (uri == null || !"content".equals(uri.getScheme())) {
            say(R.string.file_failed);
            return;
        }
        new Thread(() -> {
            Files.Entry added;
            try (InputStream in = getContentResolver().openInputStream(uri)) {
                if (in == null) throw new IOException("no file");
                added = files.add(nameOf(uri), in);
            } catch (Files.TooLarge e) {
                runOnUiThread(() -> say(R.string.file_large));
                return;
            } catch (IOException | RuntimeException e) {
                // What answers is another app, and it may throw anything.
                runOnUiThread(() -> say(R.string.file_failed));
                return;
            }
            runOnUiThread(() -> {
                if (isDestroyed()) return;
                web.evaluateJavascript("globalThis.gooeyFilesChanged?.()", null);
                startActivity(FileActivity.intent(this, added.id, added.name));
            });
        }).start();
    }

    private String nameOf(Uri uri) {
        String[] name = {OpenableColumns.DISPLAY_NAME};
        try (Cursor c = getContentResolver().query(uri, name, null, null, null)) {
            if (c != null && c.moveToFirst() && !c.isNull(0)) return c.getString(0);
        }
        return uri.getLastPathSegment();
    }

    private void say(int text) {
        Toast.makeText(this, text, Toast.LENGTH_LONG).show();
    }

    /**
     * What the home page asks of the phone: phone.Phone of program/phone. Each
     * method runs on a thread of the web view's.
     */
    private final class Bridge {
        private final SharedPreferences kept = getSharedPreferences("home", MODE_PRIVATE);

        @JavascriptInterface
        public String servers() {
            return kept.getString("servers", "");
        }

        @JavascriptInterface
        public void saveServers(String json) {
            kept.edit().putString("servers", json).apply();
        }

        @JavascriptInterface
        public String files() throws JSONException {
            JSONArray out = new JSONArray();
            for (Files.Entry e : files.list()) {
                out.put(new JSONObject().put("id", e.id).put("name", e.name));
            }
            return out.toString();
        }

        @JavascriptInterface
        public void removeFile(String id) {
            files.remove(id);
        }

        @JavascriptInterface
        public void pickFile() {
            Intent pick = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
            runOnUiThread(() -> {
                try {
                    startActivityForResult(pick, PICK);
                } catch (ActivityNotFoundException e) {
                    say(R.string.no_file_app);
                }
            });
        }

        @JavascriptInterface
        public void openFile(String id) {
            for (Files.Entry e : files.list()) {
                if (e.id.equals(id)) runOnUiThread(() -> startActivity(FileActivity.intent(HomeActivity.this, e.id, e.name)));
            }
        }

        @JavascriptInterface
        public void openServer(String address, String name) {
            runOnUiThread(() -> startActivity(ServerActivity.intent(HomeActivity.this, address, name)));
        }
    }
}
