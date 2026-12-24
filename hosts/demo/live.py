#!/usr/bin/env python3
"""live.py GOOEY_DEMO [reach]: opens the demo's page on a pseudo-terminal,
types into it as a person would, and checks that the results change. With
reach, the page whose packs read a folder, fetch an address and run a
command, against web servers of its own. For Linux and macOS; live.ps1 does
it on Windows."""

import codecs
import fcntl
import os
import pty
import pwd
import re
import select
import struct
import sys
import termios
import time

import site_for_demo

ME = pwd.getpwuid(os.getuid()).pw_name
if len(sys.argv) < 2 or sys.argv[2:] not in ([], ["reach"]):
    sys.exit("usage: live.py GOOEY_DEMO [reach]")
REACH = sys.argv[2:] == ["reach"]
argv = sys.argv[1:2]
if REACH:
    site = site_for_demo.start()
    argv += ["reach", site + "/"]
    os.environ.setdefault("USER", "someone")
pid, tty = pty.fork()
if pid == 0:
    fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 80, 0, 0))
    os.environ["TERM"] = "xterm-256color"
    os.execv(argv[0], argv)

ROWS, COLS = 24, 80
cells = [[" "] * COLS for _ in range(ROWS)]
row = col = 0
decode = codecs.getincrementaldecoder("utf-8")("replace").decode
pending = ""

# What a terminal reads as one thing: a control sequence (its parameters
# and final byte), a string such as a title, any other escape, a character
# to draw, a control character. Only an escape that has not all arrived
# matches none of them.
TOKEN = re.compile(
    r"\x1b\[([0-?]*)[ -/]*([@-~])"
    r"|\x1b[\]P_^X][^\x07\x1b]*(?:\x07|\x1b\\)"
    r"|\x1b[ -/]*[0-OQ-WYZ\\`-~]"
    r"|([^\x00-\x1f\x7f])"
    r"|([\x00-\x1a\x1c-\x1f\x7f])"
)


def draw(data):
    """Puts what the demo wrote on cells: cursor moves and text, which is
    all the page needs. A sequence split between two reads waits for the
    rest of it."""
    global row, col, pending
    pending += decode(data)
    done = 0
    while m := TOKEN.match(pending, done):
        done = m.end()
        if m[2] == "H":
            at = [int(n or 1) for n in ((m[1] or "1") + ";1").split(";")]
            row, col = at[0] - 1, at[1] - 1
        elif m[3]:
            if row < ROWS and col < COLS:
                cells[row][col] = m[3]
            col += 1
        elif m[4] == "\r":
            col = 0
        elif m[4] == "\n":
            row += 1
    pending = pending[done:]


def shows(label):
    lines = ("".join(r).strip("│ ") for r in cells)
    return next((l[len(label):].strip(" │") for l in lines if l.startswith(label)), "")


def until(label, want, seconds):
    """Waits for the page to show want after label."""
    end = time.monotonic() + seconds
    while shows(label) != want and time.monotonic() < end:
        if select.select([tty], [], [], 0.2)[0]:
            try:
                data = os.read(tty, 65536)
            except OSError:  # Linux: the demo closed the terminal
                break
            draw(data)
    return shows(label) == want


def check(what, ok):
    global failed
    failed = failed or not ok
    print("PASS" if ok else "FAIL", "", what)


failed = False


def page():
    check("the page opened: Upper shows WONDERFORGE", until("Upper", "WONDERFORGE", 180))
    os.write(tty, b"\x1b[F yo")  # End, then text
    check("typing ' yo' made Upper WONDERFORGE YO", until("Upper", "WONDERFORGE YO", 20))
    check("and Replace w0nderf0rge y0", until("Replace", "w0nderf0rge y0", 20))


def screen():
    return "\n".join("".join(r).rstrip() for r in cells).rstrip()


def keys(text):
    os.write(tty, text.encode())


def until_seen(want, seconds=20):
    """Waits for want anywhere on the page."""
    until("(no such label)", want, 0)
    end = time.monotonic() + seconds
    while want not in screen() and time.monotonic() < end:
        until("(no such label)", want, 0.2)
    return want in screen()


def reach():
    who = "type here while a command runs"
    check("the page opened", until("Upper", who.upper(), 180))
    user = os.environ["USER"]
    check(f"env.wasm read USER, {user}", f"USER   {user}, USERNAME" in screen())
    keys("\t ")  # to the button "list", and press it
    check("fs.wasm listed the folder: env.wasm is in it", until_seen("env.wasm  "))
    keys("\t\x1b[F.")  # the folder is now ..
    keys("\x1b[Z ")
    check("and not the one above it", until_seen('ERROR: fs:List: "..": not a valid path'))
    check("the list keeps its rows", "env.wasm  " in screen())
    keys("\t\t\t ")  # past the folder and the list, to "get"
    check("net.wasm got the page", until("Answer", site_for_demo.TEXT, 20))
    keys("\t\x1b[Faway")  # the address now sends it to another site
    keys("\x1b[Z ")
    check("and is not let through to another site", until_seen("this package is not allowed"))
    check("which got no request", site_for_demo.other_requests() == 0)
    keys("\t\t ")  # "who"
    check(f"exec.wasm ran whoami: {ME}", until("Ran", ME, 20))
    keys("\t ")  # "slow", which takes 4 seconds
    keys("\t\x1b[F!")
    check("while a command runs, typing still works",
          until("Upper", who.upper() + "!", 3) and shows("Ran") == ME)
    check("and then its result comes", until("Ran", "done, 4 seconds later", 20))


reach() if REACH else page()
print(screen())
os.write(tty, b"\x03")
end = time.monotonic() + 20
ended, status = 0, 0
while not ended and time.monotonic() < end:
    if select.select([tty], [], [], 0.1)[0]:
        try:
            os.read(tty, 65536)
        except OSError:
            time.sleep(0.1)
    ended, status = os.waitpid(pid, os.WNOHANG)
check("ctrl+c quits with 0", ended and os.waitstatus_to_exitcode(status) == 0)
sys.exit(failed)
