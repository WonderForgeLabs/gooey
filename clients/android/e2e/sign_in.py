#!/usr/bin/env python3
"""Signs in to a server behind Pomerium as a person does, on an emulator:

    (cd grpc && go run ./cmd/webdemo) &        # the server, on this machine
    clients/android/e2e/pomerium.sh work/      # a real Pomerium in front of it
    clients/android/e2e/sign_in.py app-debug.apk pictures/ work/

It needs an emulator that lets adb be root (one without Google Play), to teach
it the test's names and certificate. A phone that somebody uses is not one.
"""

import pathlib
import subprocess
import sys
import time

import run
from run import APP, adb, button, fields, held, nodes, picture, said, shell, tap, text, write

CHROME = "com.android.chrome"
SERVER = "https://gooey.sso.test:8443/board/"
QUESTION = "Sign in to gooey.sso.test"


def prepare(work):
    if "cannot" in adb("root").decode():
        sys.exit("this needs an emulator that lets adb be root")
    adb("wait-for-device")
    # The test's names are this machine.
    shell(
        "cp /system/etc/hosts /data/local/tmp/hosts && "
        "echo '10.0.2.2 gooey.sso.test authenticate.sso.test provider.sso.test' >> /data/local/tmp/hosts && "
        "chcon u:object_r:system_file:s0 /data/local/tmp/hosts && chmod 644 /data/local/tmp/hosts && "
        "mount --bind /data/local/tmp/hosts /system/etc/hosts"
    )
    # Its certificate is one that the person installed: the app and Chrome take those.
    name = subprocess.run(
        ["openssl", "x509", "-subject_hash_old", "-noout", "-in", str(work / "ca.pem")],
        check=True, capture_output=True, text=True,
    ).stdout.strip()
    added = "/data/misc/user/0/cacerts-added"
    adb("push", str(work / "ca.pem"), "/data/local/tmp/ca.pem")
    shell(
        f"mkdir -p {added} && cp /data/local/tmp/ca.pem {added}/{name}.0 && "
        f"chown -R system:system {added} && chmod 755 {added} && chmod 644 {added}/{name}.0 && restorecon -R {added}"
    )
    # Chrome with nobody signed in, and without the screens of its first start.
    shell("echo 'chrome --disable-fre --no-first-run --no-default-browser-check' > /data/local/tmp/chrome-command-line")
    shell(f"am set-debug-app --persistent {CHROME}")
    shell(f"pm clear {CHROME}")


def start():
    shell(f"am force-stop {APP}")
    shell(f"am start -W -n {APP}/io.wonderforge.gooey.HomeActivity")
    text("Servers")


def absent(part):
    seen = []
    while not seen:
        seen = nodes()
    if any(part in said(n) for n in seen):
        picture("failed")
        sys.exit(f"on the screen, and should not be: {part}")


def end_every_session():
    """Pomerium keeps its sessions in memory, so a new start of it has none."""
    subprocess.run(["docker", "restart", "gooey-pomerium"], check=True, capture_output=True, timeout=60)
    time.sleep(8)


def main(apk, work):
    prepare(work)
    adb("uninstall", APP, check=False)
    adb("install", apk)
    shell("settings put secure show_ime_with_hard_keyboard 0")
    shell("logcat -c", check=False)

    start()
    write(fields(2)[0], SERVER)
    held(SERVER)
    tap(button("Add server")[0])
    tap(button("Open")[0])
    text(QUESTION)
    picture("8-sign-in")

    # A browser closed without a sign-in brings the question back.
    tap(button("Sign in")[0])
    text("Approve the test sign-in", 90)
    picture("9-browser")
    shell("input keyevent BACK")
    text(QUESTION)

    tap(button("Sign in")[0])
    tap(text("Approve the test sign-in", 90)[0])
    text("Status board")
    absent(QUESTION)
    picture("10-signed-in")
    shell("input keyevent BACK")
    text("Servers")  # and not the browser, or the sign-in

    # A new start is still signed in.
    start()
    tap(button("Open")[0])
    text("Status board")
    absent(QUESTION)

    # A session that ended asks again. The provider knows this browser by now.
    end_every_session()
    start()
    tap(button("Open")[0])
    text(QUESTION)
    tap(button("Sign in")[0])
    text("Status board", 90)
    absent(QUESTION)

    # The page itself can sign a person in too, as at any other login.
    end_every_session()
    start()
    tap(button("Open")[0])
    text(QUESTION)
    tap(button("Sign in here")[0])
    tap(text("Approve the test sign-in")[0])
    text("Status board")
    picture("11-signed-in-here")

    log = shell("logcat -d", check=False)
    if "pomerium_jwt=ey" in log or "_pomerium=ey" in log:
        sys.exit("the phone's log holds a session")
    print("the sign-in works")


if __name__ == "__main__":
    if len(sys.argv) != 4:
        sys.exit(__doc__)
    run.pictures = pathlib.Path(sys.argv[2])
    main(sys.argv[1], pathlib.Path(sys.argv[3]))
