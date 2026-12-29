#!/usr/bin/env python3
"""Uses the test build as a person does, on the phone or emulator that adb
shows: adds a server and opens it, then opens a .gooey file and types in it.

    (cd grpc && go run ./cmd/webdemo) &        # the server, on this machine
    clients/android/e2e/run.py app-debug.apk pictures/

It installs the test build (and removes one that is there), so its lists
start empty. The app from Google Play is another app, and stays as it is.
"""

import pathlib
import re
import subprocess
import sys
import time
import xml.etree.ElementTree as ET

APP = "io.wonderforge.gooey.test"
# This machine, for the emulator that runs on it.
SERVER = "http://10.0.2.2:7790/board/"
HERE = pathlib.Path(__file__).parent


def adb(*args, check=True, **kw):
    return subprocess.run(["adb", *args], check=check, capture_output=True, timeout=120, **kw).stdout


def shell(command, check=True):
    return adb("shell", command, check=check).decode(errors="replace")


def nodes():
    """What is on the screen, as an accessibility service hears it."""
    shell("uiautomator dump /sdcard/ui.xml", check=False)
    text = shell("cat /sdcard/ui.xml", check=False)
    try:
        return list(ET.fromstring(text).iter("node"))
    except ET.ParseError:
        return []  # the screen moved while it was read


def said(node):
    return node.get("text") or node.get("content-desc") or ""


def wait(what, find, seconds=60):
    """What find finds, once it stands still: a tap goes to where it was seen."""
    end = time.monotonic() + seconds
    before = None
    while True:
        seen = nodes()
        found = find(seen)
        where = [n.get("bounds") for n in found or []]
        if found and where == before:
            return found
        before = where
        if time.monotonic() > end:
            picture("failed")
            sys.exit(f"never on the screen: {what}\nseen: {[said(n) for n in seen if said(n)]}")
        time.sleep(0.5)


def text(part, seconds=60):
    return wait(part, lambda ns: [n for n in ns if part in said(n)], seconds)


def button(label):
    # A web view says "Open" for a button, and a system app may shout it.
    return wait(f"button {label}", lambda ns: [n for n in ns if said(n).lower() == label.lower()])


def fields(count):
    def find(ns):
        found = [n for n in ns if n.get("class") == "android.widget.EditText"]
        return found if len(found) >= count else None

    return wait(f"{count} fields", find)


def tap(node):
    x1, y1, x2, y2 = map(int, re.findall(r"\d+", node.get("bounds")))
    shell(f"input tap {(x1 + x2) // 2} {(y1 + y2) // 2}")


def write(node, value):
    """Types value at the end of what the field holds."""
    tap(node)
    time.sleep(1)
    shell("input keyevent MOVE_END")
    shell(f"input text '{value}'")


def replace(node, value):
    """Types value in place of what the field holds."""
    tap(node)
    time.sleep(1)
    shell("input keyevent MOVE_END" + " DEL" * len(node.get("text")))
    shell(f"input text '{value}'")


def held(value):
    """Waits until a field holds value, whole. A keyboard may start it with a capital."""
    wait(f"a field with {value}", lambda ns: [
        n for n in ns if n.get("class") == "android.widget.EditText" and n.get("text").lower() == value.lower()])


def picture(name):
    pictures.mkdir(parents=True, exist_ok=True)
    (pictures / f"{name}.png").write_bytes(adb("exec-out", "screencap", "-p"))


def main():
    adb("uninstall", APP, check=False)
    adb("install", apk)
    # The keyboard of this machine, so that no other covers the page.
    shell("settings put secure show_ime_with_hard_keyboard 0")
    # A phone that has just started has no shared storage for a while.
    end = time.monotonic() + 60
    while "Download" not in shell("ls /sdcard/", check=False) and time.monotonic() < end:
        time.sleep(1)
    adb("push", str(HERE / "hello.gooey"), "/sdcard/Download/hello.gooey")

    shell(f"am start -W -n {APP}/io.wonderforge.gooey.HomeActivity")
    text("None yet. Add the address")
    picture("1-home")

    write(fields(2)[0], "http://gooey.example/")
    held("http://gooey.example/")
    tap(button("Add server")[0])
    text("needs https")
    replace(fields(2)[0], SERVER)
    held(SERVER)
    tap(button("Add server")[0])
    button("Open")
    picture("2-server-added")

    tap(button("Open")[0])
    text("Status board")
    picture("3-server-page")
    shell("input keyevent BACK")

    text("Servers")
    tap(button("Open a file")[0])
    tap(text("hello.gooey")[0])
    text("Hello world")
    picture("4-file")
    write(fields(1)[0], "ly")
    text("Hello worldly")
    picture("5-file-typed")
    shell("input keyevent BACK")  # the keyboard
    time.sleep(1)
    shell("input keyevent BACK")

    # A page that asks for too much memory ends the program that draws every
    # page. The app outlives it, and closes that page.
    text("Servers")
    tap(button("Open")[1])
    text("Hello world")
    app = shell(f"pidof {APP}").strip()
    if "cannot" in adb("root").decode():
        sys.exit("this needs a phone that lets adb be root: an emulator without Google Play")
    adb("wait-for-device")
    drawing = [line.split()[1] for line in shell("ps -A").splitlines() if "webview" in line and "sandboxed" in line]
    if not drawing:
        sys.exit("no program draws the page")
    shell("kill -9 " + " ".join(drawing))
    text("Servers")
    if shell(f"pidof {APP}").strip() != app:
        sys.exit("the app ended with the page")
    picture("5b-page-ended")

    # A new start has what was there.
    shell(f"am force-stop {APP}")
    shell(f"am start -W -n {APP}/io.wonderforge.gooey.HomeActivity")
    text("10.0.2.2:7790/board")
    text("hello.gooey")
    picture("6-started-again")
    shell("cmd uimode night yes")
    time.sleep(3)
    picture("7-dark")
    shell("cmd uimode night no")
    print("the app works")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    apk, pictures = sys.argv[1], pathlib.Path(sys.argv[2])
    main()
