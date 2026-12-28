package io.wonderforge.gooey;

import android.app.Activity;
import android.app.ActivityManager;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.webkit.WebView;

/**
 * The page of one .gooey file. Somebody else wrote the file, so its web view
 * has no bridge to the phone and no network.
 */
public final class FileActivity extends Activity {
    private static final String NAME = "name";

    private WebView web;

    static Intent intent(Context context, String id, String name) {
        // The address tells the pages apart in the list of recent apps.
        return new Intent(context, FileActivity.class)
                .setData(new Uri.Builder().scheme("gooey-file").authority(id).build())
                .putExtra(NAME, name);
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        String name = getIntent().getStringExtra(NAME);
        setTitle(name);
        setTaskDescription(new ActivityManager.TaskDescription(name));
        web = Web.fill(this);
        HomeActivity.enableScripts(web);
        web.setWebViewClient(new Web.Own(this, HomeActivity.files(this)));
        web.loadUrl(Uri.parse(Web.HOME).buildUpon()
                .appendQueryParameter("file", getIntent().getData().getAuthority()).build().toString());
    }

    @Override
    protected void onDestroy() {
        web.destroy();
        super.onDestroy();
    }
}
