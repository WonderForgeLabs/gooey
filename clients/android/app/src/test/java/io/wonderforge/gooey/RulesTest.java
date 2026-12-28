package io.wonderforge.gooey;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;

import io.wonderforge.gooey.Rules.Link;
import org.junit.Test;

public final class RulesTest {
    @Test
    public void aPageOverHttpsNeverLeadsToHttp() {
        assertEquals(Link.OPEN, Rules.link("https", "gooey.example", "https", "login.example"));
        assertEquals(Link.NOT_HTTPS, Rules.link("https", "gooey.example", "http", "gooey.example"));
        assertEquals(Link.NOT_HTTPS, Rules.link("https", "gooey.example", "http", "other.example"));
    }

    @Test
    public void aServerWithHttpLeadsToItsOwnHostOnly() {
        assertEquals(Link.OPEN, Rules.link("http", "192.168.1.20", "http", "192.168.1.20"));
        assertEquals(Link.OPEN, Rules.link("http", "192.168.1.20", "https", "login.example"));
        assertEquals(Link.NOT_HTTPS, Rules.link("http", "192.168.1.20", "http", "192.168.1.21"));
        assertEquals(Link.NOT_HTTPS, Rules.link("http", "192.168.1.20:80", "http", "192.168.1.20:81"));
        assertEquals(Link.NOT_HTTPS, Rules.link("http", "192.168.1.20", "http", null));
    }

    @Test
    public void otherSchemesOpenNothingHere() {
        assertEquals(Link.HAND_OVER, Rules.link("https", "a", "mailto", null));
        assertEquals(Link.HAND_OVER, Rules.link("https", "a", "tel", null));
        for (String s : new String[] {"file", "content", "intent", "javascript", "market", "", null}) {
            assertEquals(s, Link.REFUSE, Rules.link("https", "a", s, "a"));
        }
    }

    @Test
    public void aPageLoadsNothingOverHttpFromElsewhere() {
        assertTrue(Rules.loads("http", "nas", "http", "nas"));
        assertTrue(Rules.loads("http", "nas", "https", "cdn.example"));
        assertTrue(Rules.loads("https", "a.example", "blob", null));
        assertFalse(Rules.loads("http", "nas", "http", "cdn.example"));
        assertFalse(Rules.loads("https", "a.example", "http", "a.example"));
    }

    @Test
    public void theAppsOwnPagesReadTheAppAndNothingElse() {
        String home = "https://app.invalid/";
        assertEquals("index.html", Rules.own(home, "GET", home));
        assertEquals("index.html", Rules.own(home, "GET", home + "?file=1"));
        assertEquals("files/1", Rules.own(home, "GET", home + "files/1"));
        assertNull(Rules.own(home, "POST", home + "files/1"));
        assertNull(Rules.own(home, "GET", "http://app.invalid/main.js"));
        assertNull(Rules.own(home, "GET", "https://app.invalid.example/main.js"));
        assertNull(Rules.own(home, "GET", "https://gooey.example/"));
        assertNull(Rules.own(home, "GET", "file:///data/data/x"));
    }

    @Test
    public void aFileIsTakenOnlyFromAnApp() {
        assertTrue(Rules.takes("content"));
        for (String s : new String[] {"file", "http", "https", "", null}) assertFalse(Rules.takes(s));
    }
}
