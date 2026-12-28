package io.wonderforge.gooey;

/**
 * Who may reach what: the decisions that clients/android/README.md, "Who is
 * trusted", promises. They take text and no Android type, so that plain unit
 * tests hold them (RulesTest).
 */
final class Rules {
    /** What becomes of a link on a server's page. */
    enum Link {
        /** The web view opens it. */
        OPEN,
        /** Another app does, such as the one for mail. */
        HAND_OVER,
        /** It leads to http, away from the server. */
        NOT_HTTPS,
        /** Nothing opens it. */
        REFUSE
    }

    private Rules() {}

    /** A page may lead to another site, as a login does, over https only. */
    static Link link(String serverScheme, String serverHost, String scheme, String host) {
        switch (scheme == null ? "" : scheme) {
            case "https":
                return Link.OPEN;
            case "http":
                return loads(serverScheme, serverHost, scheme, host) ? Link.OPEN : Link.NOT_HTTPS;
            case "mailto":
            case "tel":
                return Link.HAND_OVER;
            default:
                return Link.REFUSE;
        }
    }

    /** What a server's page loads comes over https, or over http from the server that itself has only http. */
    static boolean loads(String serverScheme, String serverHost, String scheme, String host) {
        return !"http".equals(scheme) || "http".equals(serverScheme) && host != null && host.equals(serverHost);
    }

    /**
     * What the app's own pages ask for, as a path in the app, or null for
     * what no such page may have: anything on another host, and anything that
     * is not a read. home is the address that they are all under.
     */
    static String own(String home, String method, String url) {
        if (!"GET".equals(method) || !url.startsWith(home)) return null;
        String path = url.substring(home.length()).replaceAll("[?#].*", "");
        return path.isEmpty() ? "index.html" : path;
    }

    /** A file from another app has an address that the app answers. A path could name a file of this app. */
    static boolean takes(String scheme) {
        return "content".equals(scheme);
    }
}
