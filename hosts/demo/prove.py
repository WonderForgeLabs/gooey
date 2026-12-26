#!/usr/bin/env python3
"""Checks that the WASM demo's results come from its WASM modules.

    ./build.sh && ./prove.py [EVIDENCE_DIR]

Each check runs the built gooey in a real terminal (tmux) or reads the
built files, and writes what it saw to EVIDENCE_DIR (default
target/evidence). README.md says what each one shows and what none of them
do.

Needs tmux. Two programs that are not ours read and run the modules:
`cargo install wasm-tools` and `cargo install wasmtime-cli`. A check whose
program is missing is a SKIP. Exits 0 when every check passed, 1 when one
failed and 2 when one was skipped.
"""

import hashlib
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import time

HERE = pathlib.Path(__file__).resolve().parent
OUT = pathlib.Path(os.environ.get("OUT", HERE / "target")).resolve()
EVIDENCE = pathlib.Path(sys.argv[1] if len(sys.argv) > 1 else OUT / "evidence").resolve()
GOOEY = OUT / "gooey"
PAGE = (OUT / "page.gooey").read_text(encoding="utf-8")
WIDTH, HEIGHT = 72, 20

results = []


def note(verdict, name, saw):
    results.append((verdict, name, saw))
    print(f"{verdict}  {name}\n      {saw}", flush=True)


def check(name, ok, saw):
    note("PASS" if ok else "FAIL", name, saw)


def have(program, *names):
    """Whether program is on PATH; if not, each named check is a SKIP."""
    if shutil.which(program):
        return True
    for name in names:
        note("SKIP", name, f"{program} is not on PATH")
    return False


def save(name, text):
    EVIDENCE.mkdir(parents=True, exist_ok=True)
    (EVIDENCE / name).write_text(text, encoding="utf-8")


def run(*argv, **kw):
    return subprocess.run([str(a) for a in argv], capture_output=True, text=True, **kw)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


class Terminal:
    """gooey on a page, in a tmux server of its own. tmux is the terminal:
    what screen() returns is what tmux drew, not what gooey says it drew."""

    def __init__(self, folder, page="page.gooey", gooey=GOOEY):
        self.dir = tempfile.TemporaryDirectory(prefix="gooey-prove-")
        self.sock = f"{self.dir.name}/tmux"
        self.trace = pathlib.Path(self.dir.name) / "trace"
        self.tmux(
            "-f", "/dev/null", "new-session", "-d", "-x", WIDTH, "-y", HEIGHT,
            "-e", f"GOOEY_TRACE_PACKS={self.trace}",
            f"'{gooey}' '{folder}/{page}'; echo \"exit $?\"; sleep 600",
        )

    def tmux(self, *argv):
        return run("tmux", "-S", self.sock, *argv)

    def screen(self):
        return self.tmux("capture-pane", "-p").stdout

    def keys(self, *keys):
        self.tmux("send-keys", *keys)

    def type(self, text):
        self.tmux("send-keys", "-l", text)

    def until(self, pattern, seconds=60):
        """The first screen that matches, or the last one seen."""
        end = time.monotonic() + seconds
        while not re.search(pattern, screen := self.screen(), re.M):
            if time.monotonic() > end:
                break
            time.sleep(0.05)
        return screen

    def pid(self):
        shell = self.tmux("display-message", "-p", "#{pane_pid}").stdout.strip()
        return run("pgrep", "-P", shell).stdout.split()[0]

    def __enter__(self):
        return self

    def __exit__(self, *_):
        self.tmux("kill-server")
        self.dir.cleanup()


def row(screen, label):
    """The value the page shows after a label."""
    m = re.search(rf"^ *│?{re.escape(label)}\s+(.*?)\s*│?$", screen, re.M)
    return m.group(1) if m else None


def folder(page=PAGE, **packs):
    """A new directory holding a page and its packs. A pack given as bytes
    replaces the built one; given as None it is left out."""
    d = pathlib.Path(tempfile.mkdtemp(prefix="gooey-prove-page-"))
    for name in ("str", "sets", "fixture"):
        data = packs.get(name, (OUT / f"{name}.wasm").read_bytes())
        if data is not None:
            (d / f"{name}.wasm").write_bytes(data)
    (d / "page.gooey").write_text(page, encoding="utf-8")
    return d


def refused(slug, name, want, d):
    """gooey must not open the page, and must say why."""
    r = run(GOOEY, "--check", d / "page.gooey")
    said = r.stderr.strip()
    save(f"control-{slug}.txt", f"exit {r.returncode}\n{said}\n")
    check(name, r.returncode == 1 and want in said, f"exit {r.returncode}: {said}")
    shutil.rmtree(d)


# 1. What the files are.

built = {n: (OUT / n).read_bytes() for n in ("gooey", "player.wasm", "str.wasm", "sets.wasm", "fixture.wasm")}
commit = run("git", "-C", HERE, "rev-parse", "HEAD").stdout.strip()
dirty = run("git", "-C", HERE, "status", "--porcelain", "--untracked-files=no").stdout.strip()
save("files.txt", "".join(
    [f"commit {commit}{' with local changes' if dirty else ''}\n"]
    + [f"sha256:{sha256(b)}  {len(b):>9}  {n}\n" for n, b in built.items()]))

at = built["gooey"].find(built["player.wasm"])
check("the player inside gooey is player.wasm, byte for byte", at > 0,
      f"found whole at offset {at} of {len(built['gooey'])}")

native = built["gooey"][:at] + built["gooey"][at + len(built["player.wasm"]):]
ui = b"github.com/WonderForgeLabs/gooey/components"
check("Gooey's UI code is in the player and not in gooey's native half",
      ui in built["player.wasm"] and ui not in native,
      f"{ui.decode()} is named {built['player.wasm'].count(ui)} times in player.wasm "
      f"and {native.count(ui)} times in the rest of the binary")

# 2. The modules, read by wasm-tools.

if have("wasm-tools", "the modules are valid components with the declared imports and exports"):
    for name in ("player", "str", "sets"):
        f = OUT / f"{name}.wasm"
        valid = run("wasm-tools", "validate", "--features", "component-model", f)
        wit = run("wasm-tools", "component", "wit", f).stdout
        save(f"{name}.wit", wit)
        world = wit.split("package ")[1] if "package " in wit else wit
        exports = re.findall(r"^\s+export (\S+);", world, re.M)
        imports = re.findall(r"^\s+import (\S+);", world, re.M)
        ours = [i for i in imports if i.startswith("gooey:")]
        want = ["wasi:cli/run"] if name == "player" else ["gooey:pack/functions"]
        check(f"{name}.wasm is a valid component exporting {want[0]}",
              valid.returncode == 0 and [e.split("@")[0] for e in exports] == want,
              f"{len(imports)} imports, Gooey's own: {', '.join(ours)}")
        if name != "player":
            check(f"{name}.wasm asks for no network and no process",
                  not [i for i in imports if "sockets" in i or "http" in i or "process" in i],
                  "none of its imports is wasi:sockets, wasi:http or gooey:host/process")

# The packs run by a stock wasmtime, with no part of Gooey's host.

if have("wasmtime", "a stock wasmtime gives the packs' results"):
    asked = [
        ("str", 'call("Upper", [text("wonderforge")])', 'ok(text("WONDERFORGE"))'),
        ("str", 'call("Truncate", [text("wonderforge"), text("6")])', 'ok(text("wonde…"))'),
        ("sets", 'call("Has", [text("Hover Nav"), text("Nav")])', 'ok(text("true"))'),
    ]
    got = [run("wasmtime", "run", "--invoke", ask, OUT / f"{pack}.wasm").stdout.strip() for pack, ask, _ in asked]
    version = run("wasmtime", "--version").stdout.strip()
    save("stock-wasmtime.txt", "".join(
        f"$ wasmtime run --invoke '{ask}' {pack}.wasm\n{g}\n" for (pack, ask, _), g in zip(asked, got)))
    check("a stock wasmtime gives the packs' results", got == [want for *_, want in asked],
          f"{version}: {asked[0][1]} is {got[0]}")

# 3. A live run: type into the page and watch the calls.

d = folder()
with Terminal(d) as t:
    first = t.until(r"^ *│Upper\s+WONDERFORGE")
    save("screen-1-opened.txt", first)
    maps = pathlib.Path(f"/proc/{t.pid()}/maps")
    made = "the process runs machine code made at run time, from no file on disk"
    if maps.exists():
        jit = [l for l in maps.read_text().splitlines() if re.search(r" r-xp 0+ 00:00 0\s*$", l)]
        size = sum(int(b, 16) - int(a, 16) for a, b in (l.split()[0].split("-") for l in jit))
        save("maps.txt", maps.read_text())
        check(made, size > 1 << 20, f"{size / (1 << 20):.1f} MiB executable and backed by no file")
    else:
        note("SKIP", made, "this system has no /proc to read it from")
    before = len(t.trace.read_text().splitlines())
    t.keys("End")
    t.type(" yo")
    typed = t.until(r"^ *│Upper\s+WONDERFORGE YO")
    save("screen-2-typed.txt", typed)
    time.sleep(0.3)
    lines = t.trace.read_text().splitlines()
    save("trace.txt", "\n".join(lines) + "\n")
    check("typing changes the results", row(typed, "Upper") == "WONDERFORGE YO" and row(typed, "Replace") == "w0nderf0rge y0",
          f"Upper {row(first, 'Upper')!r} became {row(typed, 'Upper')!r}")
    new = lines[before:]
    uppers = [l for l in new if '"Upper"' in l]
    check("each key makes new calls into str.wasm, and none into sets.wasm",
          len(uppers) >= 1 and "WONDERFORGE YO" in uppers[-1] and not any("packs/sets" in l for l in new),
          uppers[-1] if uppers else "no call")
    fuel = [int(m) for l in lines if l.startswith("call") for m in re.findall(r"fuel=(\d+)$", l)]
    check("wasmtime counted instructions in every call", fuel and min(fuel) > 0,
          f"{len(fuel)} calls, {min(fuel, default=0)} to {max(fuel, default=0)} units of fuel each")

    # Sixty more letters for Upper to walk: more work for the module.
    t.type("x" * 60)
    t.until(r"X{20}")
    time.sleep(1)
    more = t.trace.read_text().splitlines()
    save("trace.txt", "\n".join(more) + "\n")
    cost = {}
    for l in more:
        if l.startswith("call") and '"Upper"' in l:
            arg = re.search(r'Value::Text\("(.*?)"\)', l).group(1)
            cost[len(arg)] = int(l.rsplit("fuel=", 1)[1])
    few, many = min(cost, default=0), max(cost, default=0)
    check("a longer text costs the module more instructions", cost.get(many, 0) > cost.get(few, 0),
          f"Upper on {few} letters: {cost.get(few, 0)}; on {many}: {cost.get(many, 0)}")
shutil.rmtree(d)

# 4. Controls: change the modules and nothing else.

refused("missing-pack", "no str.wasm: the page does not open", "no such file", folder(str=None))

tampered = bytearray(built["str.wasm"])
tampered[len(tampered) // 2] ^= 1
refused("flipped-bit", "one bit of str.wasm flipped: refused by its digest", f"sha256:{sha256(tampered)}", folder(str=bytes(tampered)))

refused("undeclared-pack", "str.wasm present but not declared: nothing else answers for it", 'namespace "gooey.dev/packs/str"',
        folder(re.sub(r"\s*<Package Id=\"gooey.dev/packs/str\".*?/>", "", PAGE)))

# Truncate's ellipsis is three bytes of the compiled module. Writing three
# others over it, with no source and no rebuild, must change that row only.
patched = built["str.wasm"].replace("…".encode(), b"###")
n = built["str.wasm"].count("…".encode())
d = folder(PAGE.replace(sha256(built["str.wasm"]), sha256(patched)), str=patched)
with Terminal(d) as t:
    screen = t.until(r"^ *│Truncate\s+\S+")
save("control-patched-pack.txt", screen)
diff = [(a, b) for a, b in zip(first.splitlines(), screen.splitlines()) if a != b]
check("the ellipsis overwritten inside str.wasm: only Truncate changes",
      row(first, "Truncate") == "wonde…" and row(screen, "Truncate") == "wonde###" and len(diff) == 1,
      f"{n} place(s) patched; Truncate {row(first, 'Truncate')!r} became {row(screen, 'Truncate')!r}; {len(diff)} row differs")
shutil.rmtree(d)

# The same for the player: the checkbox is drawn by Go code that exists
# only in player.wasm, so patch the copy inside the gooey binary.
glyph = built["player.wasm"].count(b"[x] ")
other = built["gooey"][:at] + built["player.wasm"].replace(b"[x] ", b"[W] ") + built["gooey"][at + len(built["player.wasm"]):]
d = folder()
(d / "gooey").write_bytes(other)
(d / "gooey").chmod(0o755)
with Terminal(d, gooey=d / "gooey") as t:
    screen = t.until(r"^ *\[.\] condition")
save("control-patched-player.txt", screen)
check("the checkbox mark overwritten inside the player: the page draws the new one",
      "[x] condition" in first and "[W] condition" in screen,
      f"{glyph} place(s) patched; the row is now {next((l for l in screen.splitlines() if 'condition' in l), None)!r}")
shutil.rmtree(d)

# 5. The sandbox page: three packs loop, panic and eat memory.

sandbox = (OUT / "sandbox.gooey").read_text(encoding="utf-8")
d = folder(sandbox)
with Terminal(d) as t:
    t.until(r"^ *eats memory\s+\S+")
    t.keys("End")
    t.type("!")
    screen = t.until(r"STILL HERE!")
save("screen-3-sandbox.txt", screen)
check("packs that loop, panic and eat memory are stopped, and the page still takes keys",
      row(screen, "good pack") == "STILL HERE!" and all((row(screen, r) or "").startswith("ERROR:") for r in ("loops", "panics", "eats memory")),
      "; ".join(row(screen, r) or "nothing" for r in ("loops", "panics", "eats memory")))
shutil.rmtree(d)

save("summary.txt", "".join(f"{v}  {n}\n      {saw}\n" for v, n, saw in results))
count = {v: sum(r[0] == v for r in results) for v in ("PASS", "FAIL", "SKIP")}
print(f"\n{count['PASS']} passed, {count['FAIL']} failed, {count['SKIP']} skipped; what each saw is in {EVIDENCE}")
sys.exit(1 if count["FAIL"] else 2 if count["SKIP"] else 0)
