# Gooey for Android: privacy policy

Effective 28 December 2026. This policy is for the Gooey app for Android
(`io.wonderforge.gooey`).

The app has no account and no server of its own. Its developer gets no data
from it.

## What stays on the phone

- The address and the name of each server that you add.
- A copy of each `.gooey` file that you open.
- The cookies and the storage of the servers' pages, as in a browser.

The app is left out of Android's backup. You can remove a server or a file
from the app's lists, and uninstalling the app removes all of it. Removing a
server from the list leaves its cookies; "Clear storage" in Android's settings
for the app removes those too.

## What a server gets

The app opens a server that you added as a web page. The server gets what any
site gets from a browser: the phone's address on the network, its Android
version and model, and what you type, press or upload on the page. The person
who runs the server decides what it keeps. Its page can lead you to another
site over https, to sign in for example, and that site has rules of its own.

A server can ask you to sign in through your phone's browser. The browser then
hands the app the session for that server. The app keeps it on the phone, as a
cookie, and sends it to that server only.

## What a file gets

A `.gooey` file runs on the phone. It has no network and cannot read your
other files.

## Google

The pages are drawn by Android System WebView, a part of Android that Google
makes. Its Safe Browsing can ask Google whether an address is known to be
harmful ([Google's policy](https://policies.google.com/privacy)). The app turns
off the statistics that the WebView would send to Google.

## Permissions

| Permission | Why |
|---|---|
| `INTERNET` | to open the servers that you add |

The app asks for no location, camera, contacts, microphone or notifications.

## What the app does not do

It shows no ads, holds no analytics, and sells and shares no data.

## Children

The app is a tool for people who write and run software. It is not made for
children.

## Changes and contact

A change to this policy is a change to this file, and the file's history shows
it. Questions: [gooey's issues](https://github.com/WonderForgeLabs/gooey/issues).
An issue is public, so leave personal details out of it.
