# The Gooey app for Android

One app for every gooey page. A person adds the servers they use, as many as
they like, and opens `.gooey` files that are on the phone. The app has no
server of its own, no account and no address in it.

| | Where it runs | What draws it |
|---|---|---|
| **A server's page** | on the server, or in its page | the server's own page: `grpc/web`, or any page with gooey in it |
| **A `.gooey` file** | on the phone | the app's page |
| **The home page** | on the phone | the app's page: it is a gooey page too, `program/phone/home.gooey` |

## The parts

- **`app/`** is the Android app: three activities, each a web view. It is
  Java on the framework alone, with no library.
- **`program/`** is gooey as WebAssembly, for the app's own pages
  ([`serve/browser`](../../docs/specs/2026-12-25-serve-in-the-page.md)).
  `program/phone` is all that it decides, in plain Go: the lists, which
  addresses are taken, and what a file may be.
- **The page** that loads the program is `clients/web/gooey-react`,
  `android/`. `build-web.sh` builds both into the app's assets.
- **`e2e/`** uses the app on an emulator, as a person does. `sign_in.py`
  does it with a real Pomerium in front of the server (`pomerium.sh`).

## What a file may use

The elements that a served page may: the
[role set](../../docs/architecture/serving.md). Its `<x:Property>`
declarations are its state, as they are for the runner. It may compute what
it shows with `str` and `sets`. Nothing else is granted, `net` and `fs`
included: a file is somebody else's. One that uses more, or a `Canvas`, shows
a page that says what.

## Who is trusted

- **The home page** has a bridge to the phone: the lists, the file picker,
  opening a page. Its web view answers every request from the app itself, so
  nothing from outside is ever shown there.
- **A file** is somebody else's. Its web view has no bridge and no network.
- **A server's page** is a web page in a web view of its own, with no bridge.
  It has its login and its cookies, as in a browser. It may lead to another
  site, for a login say, over https only.
- **http** works for a server on a private network and for no other
  (`phone.Address`), because anyone on the way could change the page. Such a
  page loads nothing over http from another host or port. A WebSocket is
  outside this: Android gives an app no say in one.
- `Rules.java` holds these decisions, and `RulesTest` holds it to them.
- A certificate that the person installed on the phone counts, as in a
  browser. One that is not trusted opens nothing.
- The lists are not backed up: a list of servers says where a person works
  and lives.

## Signing in through the browser

A login page may refuse a web view. Google's does, and passkeys work in none.
So where Pomerium stands in front of a server, the app offers the sign-in in a
tab of the phone's browser (`FrontDoor.java`):

1. The app asks the server for a sign-in address that ends at a port on this
   phone (Pomerium's programmatic login).
2. The browser signs the person in, and Pomerium sends it to that port with
   the session. The port listens on the phone alone, and only while a sign-in
   is open. Its path holds a random secret, so that no other app or page can
   hand the app a session.
3. The app keeps the session as the web view's cookie, for that server's host
   and no other, and shows the page.

**Sign in here** stays on the page, for a gateway that does not allow the way
back, or one whose `cookie_name` is not Pomerium's own. A server that signs in with Google alone, with no Pomerium in front of
it, does not open here yet.

## Building it

Needs Go, Node 22.22 or 24, JDK 17 and the Android SDK (`ANDROID_HOME`).

```sh
clients/android/build-web.sh                       # after each change to the pages or to gooey
cd clients/android
./gradlew testDebugUnitTest lintDebug assembleDebug
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

`go test ./clients/android/...` tests the program, and `npm test` in
`clients/web/gooey-react` tests it in its page. Neither needs the SDK.

`.github/workflows/android.yml` does it all for a pull request and for main,
and leaves `gooey-test.apk` at the bottom of its run's page. It is "Gooey
test", an app apart from the one for Google Play. Each run signs with a key of
its own, so uninstall the one you have before you install another.

[Gooey on Google Play](play/README.md) is how the other one gets there, and
what Play is told about it.
