package io.wonderforge.gooey;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotEquals;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;

import java.io.IOException;
import java.net.InetAddress;
import java.net.ConnectException;
import java.net.Socket;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;
import org.junit.Test;

public final class FrontDoorTest {
    private static final String SERVER = "https://gooey.example/board/";
    private static final String DOOR = "https://login.example/.pomerium/sign_in";
    private static final String SESSION = "eyJhbGciOiJIUzI1NiJ9.eyJqdGkiOiIxIn0.c2ln_-";

    private final BlockingQueue<String> brought = new LinkedBlockingQueue<>();

    @Test
    public void onlyPomeriumsSignInToThisServerIsOne() {
        assertTrue(FrontDoor.asks(SERVER, DOOR + "?pomerium_redirect_uri=https%3A%2F%2Fgooey.example%2Fboard%2F"));
        assertTrue(FrontDoor.asks(SERVER, DOOR + "?k=v&sealed=x"));
        assertTrue(FrontDoor.asks(SERVER, "https://gooey.example/.pomerium/sign_in"));
        for (String to : new String[] {
            DOOR + "?pomerium_redirect_uri=https%3A%2F%2Fcamera.example%2F",
            DOOR + "?pomerium_redirect_uri=%zz",
            "http://login.example/.pomerium/sign_in",
            "https://login.example/login",
            "https://gooey.example/board/?next=/.pomerium/sign_in",
            "https://me@login.example/.pomerium/sign_in",
            "not an address",
        }) {
            assertFalse(to, FrontDoor.asks(SERVER, to));
        }
        assertFalse(FrontDoor.asks("http://192.168.1.20/", DOOR));
    }

    @Test
    public void itComesBackToAPageOfThisServerOnly() {
        String page = "https://gooey.example/x?a=b";
        assertEquals(page, FrontDoor.page(SERVER, DOOR + "?pomerium_redirect_uri=https%3A%2F%2Fgooey.example%2Fx%3Fa%3Db"));
        for (String other : new String[] {
            "https%3A%2F%2Fevil.example%2F",
            "https%3A%2F%2Fgooey.example.evil.example%2F",
            "https%3A%2F%2Fgooey.example%3A8443%2F",
            "https%3A%2F%2Fme%40gooey.example%2F",
            "http%3A%2F%2Fgooey.example%2F",
            "javascript%3Aalert(1)",
            "",
        }) {
            assertNull(other, FrontDoor.page(SERVER, DOOR + "?pomerium_redirect_uri=" + other));
        }
        assertNull(FrontDoor.page(SERVER, DOOR));
    }

    @Test
    public void theServerIsAskedForAWayBackToThisPhone() {
        assertEquals("https://gooey.example:8443/.pomerium/api/v1/login?pomerium_redirect_uri=http%3A%2F%2Flocalhost%3A4000%2Fabc",
                FrontDoor.login("https://gooey.example:8443/board/", "http://localhost:4000/abc"));
    }

    @Test
    public void onlyASignInAddressGoesToTheBrowser() {
        assertEquals(DOOR + "?a=b", FrontDoor.address(DOOR + "?a=b\n"));
        for (String answer : new String[] {
            "<!doctype html><title>Gooey</title>",
            "http://login.example/.pomerium/sign_in",
            "https://login.example/elsewhere",
            "intent://login.example/.pomerium/sign_in",
            "",
        }) {
            assertNull(answer, FrontDoor.address(answer));
        }
    }

    @Test
    public void theCookieIsForOneHostAndForNoScript() {
        String cookie = FrontDoor.cookie(SESSION);
        assertTrue(cookie, cookie.startsWith("_pomerium=" + SESSION + "; "));
        assertTrue(cookie, cookie.endsWith("; Secure; HttpOnly; SameSite=Lax"));
        assertFalse(cookie, cookie.contains("Domain"));
    }

    @Test
    public void aSessionNeedsTheSecretAndTheFormOfOne() {
        assertEquals(SESSION, FrontDoor.session("/secret?pomerium_jwt=" + SESSION, "secret"));
        for (String target : new String[] {
            "/other?pomerium_jwt=" + SESSION,
            "/secret",
            "/secret?pomerium_jwt=",
            "/secret?pomerium_jwt=a.b.c%3B%20Domain%3Devil",
            "/secret?pomerium_jwt=a.b.c%0A",
            "/secret?pomerium_jwt=a.b." + "c".repeat(4000),
        }) {
            assertNull(target, FrontDoor.session(target, "secret"));
        }
    }

    @Test
    public void theBrowserBringsTheSessionAndKeepsNoneInItsAddress() throws Exception {
        try (FrontDoor.Return back = new FrontDoor.Return(brought::add)) {
            String answer = get(back, path(back) + "?pomerium_jwt=" + SESSION);
            assertTrue(answer, answer.startsWith("HTTP/1.1 303 "));
            assertTrue(answer, answer.contains("\r\nLocation: /signed-in\r\n"));
            assertTrue(answer, answer.contains("\r\nCache-Control: no-store\r\n"));
            assertEquals(SESSION, brought.poll(10, TimeUnit.SECONDS));
            assertTrue(get(back, "/signed-in").contains("You are signed in"));
        }
    }

    @Test
    public void aSessionCountsWhenTheBrowserDidNotWait() throws Exception {
        try (FrontDoor.Return back = new FrontDoor.Return(brought::add)) {
            try (Socket socket = connect(back)) {
                send(socket, path(back) + "?pomerium_jwt=" + SESSION);
            }
            assertEquals(SESSION, brought.poll(10, TimeUnit.SECONDS));
        }
    }

    @Test
    public void anotherAppsSessionIsNotTaken() throws Exception {
        try (FrontDoor.Return back = new FrontDoor.Return(brought::add)) {
            assertTrue(get(back, "/guess?pomerium_jwt=" + SESSION).startsWith("HTTP/1.1 404 "));
            assertNull(brought.poll(200, TimeUnit.MILLISECONDS));
        }
    }

    @Test
    public void aConnectionThatSaysNothingHoldsUpNoSignIn() throws Exception {
        try (FrontDoor.Return back = new FrontDoor.Return(brought::add); Socket silent = connect(back)) {
            assertTrue(silent.isConnected());
            get(back, path(back) + "?pomerium_jwt=" + SESSION);
            assertEquals(SESSION, brought.poll(10, TimeUnit.SECONDS));
        }
    }

    @Test
    public void aSignInThatEndedListensNoMore() throws Exception {
        FrontDoor.Return back = new FrontDoor.Return(brought::add);
        back.close();
        // The system lets go of the port a moment after the socket closes.
        long end = System.nanoTime() + TimeUnit.SECONDS.toNanos(10);
        while (true) {
            try (Socket socket = connect(back)) {
                assertTrue("it still listens", System.nanoTime() < end);
            } catch (ConnectException refused) {
                return;
            }
            Thread.sleep(20);
        }
    }

    @Test
    public void eachSignInHasASecretOfItsOwn() throws Exception {
        try (FrontDoor.Return one = new FrontDoor.Return(brought::add);
                FrontDoor.Return two = new FrontDoor.Return(brought::add)) {
            assertTrue(path(one), path(one).matches("/[0-9a-f]{32}"));
            assertNotEquals(path(one), path(two));
        }
    }

    private static String path(FrontDoor.Return back) {
        return URI.create(back.address()).getPath();
    }

    private static Socket connect(FrontDoor.Return back) throws IOException {
        Socket socket = new Socket(InetAddress.getByAddress(new byte[] {127, 0, 0, 1}), URI.create(back.address()).getPort());
        socket.setSoTimeout(10_000);
        return socket;
    }

    private static void send(Socket socket, String target) throws IOException {
        socket.getOutputStream().write(("GET " + target + " HTTP/1.1\r\nHost: localhost\r\n\r\n").getBytes(StandardCharsets.UTF_8));
    }

    private static String get(FrontDoor.Return back, String target) throws IOException {
        try (Socket socket = connect(back)) {
            send(socket, target);
            return new String(socket.getInputStream().readAllBytes(), StandardCharsets.UTF_8);
        }
    }
}
