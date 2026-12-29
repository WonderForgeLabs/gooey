package io.wonderforge.gooey;

import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.Closeable;
import java.io.IOException;
import java.io.InputStream;
import java.io.UnsupportedEncodingException;
import java.net.HttpURLConnection;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.net.URI;
import java.net.URISyntaxException;
import java.net.URL;
import java.net.URLDecoder;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.Locale;
import java.util.concurrent.Semaphore;
import java.util.function.Consumer;

/**
 * Signing in to a server that has Pomerium in front of it. The sign-in runs in
 * the phone's browser, because a provider may refuse a web view, and passkeys
 * do not work in one. It comes back through Pomerium's programmatic login:
 *
 * <ol>
 *   <li>the app asks the server for a sign-in address that ends at a port on
 *       this phone ({@link #ask});
 *   <li>the browser signs the person in, and Pomerium sends it to that port
 *       with the session ({@link Return});
 *   <li>the app keeps the session as the cookie of that one server
 *       ({@link #cookie}).
 * </ol>
 *
 * It takes no Android type, so that plain unit tests hold it (FrontDoorTest).
 */
final class FrontDoor {
    private static final String SIGN_IN = "/.pomerium/sign_in";
    private static final String LOGIN = "/.pomerium/api/v1/login";
    private static final String PAGE = "pomerium_redirect_uri";
    private static final String SESSION = "pomerium_jwt";

    /** The most that is read of a request or an answer. */
    private static final int MAX_BYTES = 1 << 14;

    /** How long one read may take. */
    private static final int WAIT = 20_000;

    /** Longer than a session lives: Pomerium says when one ends, and not its cookie. */
    private static final int COOKIE_SECONDS = 400 * 24 * 60 * 60;

    private FrontDoor() {}

    /**
     * Says that to is where Pomerium signs a person in to server, on whatever
     * host that is. One for another site behind the same Pomerium is not this
     * server's. One that names no page counts: Pomerium can seal the page up.
     */
    static boolean asks(String server, String to) {
        URI uri = https(to);
        return uri != null && https(server) != null && SIGN_IN.equals(uri.getPath())
                && (value(uri.getRawQuery(), PAGE) == null || page(server, to) != null);
    }

    /** The page of server that the sign-in to comes back to, or null for one that is not the server's. */
    static String page(String server, String to) {
        URI uri = https(to);
        String page = uri == null ? null : value(uri.getRawQuery(), PAGE);
        URI back = page == null ? null : https(page);
        return back != null && origin(back).equals(origin(https(server))) ? page : null;
    }

    /** Asks server for the address of a sign-in that comes back to back. */
    static String ask(String server, String back) throws IOException {
        HttpURLConnection http = (HttpURLConnection) new URL(login(server, back)).openConnection();
        try {
            // A server without Pomerium must not pass for one with it.
            http.setInstanceFollowRedirects(false);
            http.setConnectTimeout(WAIT);
            http.setReadTimeout(WAIT);
            if (http.getResponseCode() != HttpURLConnection.HTTP_OK) throw new IOException("no sign-in");
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            try (InputStream in = http.getInputStream()) {
                byte[] buffer = new byte[1 << 12];
                for (int n; (n = in.read(buffer)) >= 0; ) {
                    out.write(buffer, 0, n);
                    if (out.size() > MAX_BYTES) throw new IOException("no sign-in");
                }
            }
            String address = address(new String(out.toByteArray(), StandardCharsets.UTF_8));
            if (address == null) throw new IOException("no sign-in");
            return address;
        } finally {
            http.disconnect();
        }
    }

    static String login(String server, String back) {
        return origin(https(server)) + LOGIN + "?" + PAGE + "=" + encoded(back);
    }

    /** The sign-in address that a server answered, or null when it answered anything else. */
    static String address(String answer) {
        URI uri = https(answer.trim());
        return uri != null && SIGN_IN.equals(uri.getPath()) ? uri.toString() : null;
    }

    /** The session as Pomerium's own cookie, but for the one host that it is set on. */
    static String cookie(String session) {
        return "_pomerium=" + session + "; Path=/; Max-Age=" + COOKIE_SECONDS + "; Secure; HttpOnly; SameSite=Lax";
    }

    /** The session that a request brings, or null when it does not know secret or brings none. */
    static String session(String target, String secret) {
        int cut = target.indexOf('?');
        if (cut < 0 || !MessageDigest.isEqual(ascii(target.substring(0, cut)), ascii("/" + secret))) return null;
        String session = value(target.substring(cut + 1), SESSION);
        // A signed token and nothing else, because it becomes part of a cookie.
        return session != null && session.length() <= 3800
                && session.matches("[A-Za-z0-9_-]+\\.[A-Za-z0-9_-]+\\.[A-Za-z0-9_-]+") ? session : null;
    }

    /** s as an https address with a host and no name in it, or null. */
    private static URI https(String s) {
        try {
            URI uri = new URI(s);
            return "https".equalsIgnoreCase(uri.getScheme()) && uri.getHost() != null && uri.getRawUserInfo() == null
                    ? uri : null;
        } catch (URISyntaxException e) {
            return null;
        }
    }

    private static String origin(URI uri) {
        String host = "https://" + uri.getHost().toLowerCase(Locale.ROOT);
        return uri.getPort() < 0 || uri.getPort() == 443 ? host : host + ":" + uri.getPort();
    }

    /** The value of name in a query, or null when it has none. */
    private static String value(String query, String name) {
        for (String pair : query == null ? new String[0] : query.split("&")) {
            if (pair.startsWith(name + "=")) {
                try {
                    return URLDecoder.decode(pair.substring(name.length() + 1), "UTF-8");
                } catch (UnsupportedEncodingException | IllegalArgumentException e) {
                    return "";
                }
            }
        }
        return null;
    }

    private static String encoded(String s) {
        try {
            return URLEncoder.encode(s, "UTF-8");
        } catch (UnsupportedEncodingException e) {
            throw new IllegalStateException(e);
        }
    }

    private static byte[] ascii(String s) {
        return s.getBytes(StandardCharsets.US_ASCII);
    }

    /**
     * The port on this phone that the browser comes back to. Its path holds a
     * secret, so no other app or page can hand the app a session.
     */
    static final class Return implements Closeable {
        private static final String DONE = "/signed-in";

        private final ServerSocket listener;
        private final String secret;
        private final Consumer<String> signedIn;
        /** Another app on the phone can connect too, and it must not take more than these. */
        private final Semaphore free = new Semaphore(16);

        /** Tells signedIn each session that comes, on a thread of its own. */
        Return(Consumer<String> signedIn) throws IOException {
            this.signedIn = signedIn;
            byte[] random = new byte[16];
            new SecureRandom().nextBytes(random);
            StringBuilder hex = new StringBuilder();
            for (byte b : random) hex.append(String.format(Locale.ROOT, "%02x", b));
            secret = hex.toString();
            // This phone alone, and never the network that it is on.
            listener = new ServerSocket(0, 8, InetAddress.getByAddress(new byte[] {127, 0, 0, 1}));
            start(this::listen);
        }

        /** Pomerium comes back to the name localhost, and not to a number. */
        String address() {
            return "http://localhost:" + listener.getLocalPort() + "/" + secret;
        }

        @Override
        public void close() {
            try {
                listener.close();
            } catch (IOException e) {
                // It listens no more, which is all that is asked.
            }
        }

        private static void start(Runnable work) {
            Thread thread = new Thread(work, "sign-in");
            thread.setDaemon(true);
            thread.start();
        }

        private void listen() {
            try {
                while (true) {
                    // Each on its own: a browser may open a connection early and say nothing on it.
                    Socket socket = listener.accept();
                    if (!free.tryAcquire()) {
                        socket.close();
                        continue;
                    }
                    start(() -> {
                        try {
                            serve(socket);
                        } finally {
                            free.release();
                        }
                    });
                }
            } catch (IOException e) {
                // Closed.
            }
        }

        private void serve(Socket from) {
            String session = null;
            try (Socket socket = from) {
                socket.setSoTimeout(WAIT);
                String target = target(new BufferedInputStream(socket.getInputStream()));
                session = session(target, secret);
                String answer;
                if (session != null) {
                    // On to an address with no session in it, for the browser to show and to remember.
                    answer = answer("303 See Other", "Location: " + DONE + "\r\n", "");
                } else if (target.equals(DONE)) {
                    answer = page("200 OK", "You are signed in. Go back to the Gooey app.");
                } else {
                    answer = page("404 Not Found", "This is not a sign-in. Go back to the Gooey app and try again.");
                }
                socket.getOutputStream().write(answer.getBytes(StandardCharsets.UTF_8));
            } catch (IOException e) {
                // The browser went away. A session that it brought still counts.
            }
            if (session != null) signedIn.accept(session);
        }

        /** What a GET asks for, or nothing for any other request. */
        private static String target(InputStream in) throws IOException {
            // To the end of the headers: a socket closed on unread bytes loses its answer.
            StringBuilder head = new StringBuilder();
            while (head.indexOf("\r\n\r\n") < 0) {
                int b = in.read();
                if (b < 0 || head.length() == MAX_BYTES) return "";
                head.append((char) b);
            }
            String[] line = head.substring(0, head.indexOf("\r\n")).split(" ");
            return line.length == 3 && line[0].equals("GET") ? line[1] : "";
        }

        private static String page(String status, String text) {
            return answer(status, "Content-Type: text/html; charset=utf-8\r\n",
                    "<!doctype html><meta name=viewport content=\"width=device-width\"><title>Gooey</title>"
                            + "<p style=\"font:1.2rem system-ui;padding:2rem\">" + text + "</p>");
        }

        private static String answer(String status, String headers, String body) {
            return "HTTP/1.1 " + status + "\r\n" + headers
                    + "Content-Length: " + body.getBytes(StandardCharsets.UTF_8).length + "\r\n"
                    + "Cache-Control: no-store\r\nReferrer-Policy: no-referrer\r\nConnection: close\r\n\r\n" + body;
        }
    }
}
