#!/usr/bin/env python3
"""Times first calls after a restart, and says where each one's time goes.

  first-calls.py GOOEY PAGE NEW_FOLDER [RESTARTS]

It runs GOOEY serve PAGE on this machine only, keeps what it writes in
NEW_FOLDER, and installs and sends nothing. First without traces (the times to
quote), then with the traces sent to this program itself."""

import collections
import http.client
import http.server
import mmap
import os
import re
import statistics as st
import struct
import subprocess
import sys
import threading
import time

exe, page, home = map(os.path.abspath, sys.argv[1:4])
runs = int(sys.argv[4]) if len(sys.argv) > 4 else 20
os.makedirs(home)
LANGUAGES = ["rust", "typescript", "python", "csharp", "go"]
got = []


class Sink(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_POST(self):
        got.append(self.rfile.read(int(self.headers["content-length"])))
        self.send_response(200)
        self.send_header("content-length", "0")
        self.end_headers()

    def log_message(self, *a):
        pass


sink = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Sink)
threading.Thread(target=sink.serve_forever, daemon=True).start()


def fields(b):
    """The number and the value of each field of a protobuf message."""
    p = 0

    def num():
        nonlocal p
        r = s = 0
        while True:
            x = b[p]
            p += 1
            r |= (x & 127) << s
            s += 7
            if x < 128:
                return r

    while p < len(b):
        k = num()
        w = k & 7
        if w == 0:
            v = num()
        elif w == 1:
            v = struct.unpack_from("<Q", b, p)[0]
            p += 8
        elif w == 5:
            v = struct.unpack_from("<I", b, p)[0]
            p += 4
        else:
            n = num()
            v = b[p : p + n]
            p += n
        yield k >> 3, v


def spans():
    """The spans of every request to the sink (opentelemetry-proto's trace.proto)."""
    for q in got:
        for _, r in fields(q):
            for n, sc in fields(r):
                if n != 2:
                    continue
                for n, raw in fields(sc):
                    if n != 2:
                        continue
                    s = {"at": {}}
                    for n, v in fields(raw):
                        if n == 2:
                            s["id"] = v
                        elif n == 4:
                            s["up"] = v
                        elif n == 5:
                            s["name"] = v.decode()
                        elif n == 7:
                            s["from"] = v
                        elif n == 8:
                            s["to"] = v
                        elif n == 9:
                            a = dict(fields(v))
                            x = dict(fields(a[2]))
                            s["at"][a[1].decode()] = (
                                x[1].decode() if 1 in x else next(iter(x.values()), 0)
                            )
                    s.setdefault("up", b"")
                    s["ms"] = (s["to"] - s["from"]) / 1e6
                    yield s


def start(traced, more=()):
    env = {
        "PATH": os.environ["PATH"],
        "HOME": home,
        "XDG_CACHE_HOME": home + "/cache",
        "XDG_CONFIG_HOME": home + "/config",
        "NO_PROXY": "127.0.0.1",
    }
    if traced:
        env |= {
            "OTEL_EXPORTER_OTLP_ENDPOINT": f"http://127.0.0.1:{sink.server_port}",
            "OTEL_METRICS_EXPORTER": "none",
        }
    p = subprocess.Popen(
        [exe, "serve", "--listen", "127.0.0.1:0", *more, page],
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    )
    port = None
    said = []
    for line in p.stdout:
        said.append(line)
        m = re.search(r"http://127.0.0.1:(\d+)/", line)
        if m and not port:
            port = int(m[1])
        if "ctrl+c stops" in line:
            return p, port
    sys.exit("gooey did not start:\n" + "".join(said))


def round_(traced, more=()):
    first, warm = collections.defaultdict(list), collections.defaultdict(list)
    for i in range(runs):
        p, port = start(traced, more)
        c = http.client.HTTPConnection("127.0.0.1", port, timeout=60)
        c.request("GET", "/functions")
        c.getresponse().read()
        for lang in LANGUAGES[i % 5 :] + LANGUAGES[: i % 5]:
            for n in range(5):
                t = time.perf_counter()
                c.request(
                    "POST",
                    f"/functions/hello/{lang}/Greet",
                    '["gooey"]',
                    {"Content-Type": "application/json"},
                )
                r = c.getresponse()
                body = r.read()
                t = (time.perf_counter() - t) * 1e3
                if r.status != 200:
                    sys.exit(f"{lang}: {r.status} {body}")
                (first if n == 0 else warm)[lang].append(t)
        p.terminate()
        p.wait()
    return first, warm


def table(what, r):
    print(
        f"\n{what}, {runs} restarts, ms\n{'':12}{'first':>8}{'fastest':>9}{'slowest':>9}{'warm':>8}"
    )
    for lang in LANGUAGES:
        a = r[0][lang]
        print(
            f"{lang:12}{st.median(a):8.2f}{min(a):9.2f}{max(a):9.2f}{st.median(r[1][lang]):8.2f}"
        )


# What this machine takes for a page of memory touched for the first time, and
# for plain work, to compare machines by.
def fault():
    n = 20000
    m = mmap.mmap(-1, n * 4096)
    if hasattr(mmap, "MADV_NOHUGEPAGE"):
        m.madvise(mmap.MADV_NOHUGEPAGE)

    def go():
        t = time.perf_counter()
        for i in range(0, n * 4096, 4096):
            m[i] = 1
        return time.perf_counter() - t

    a = go()
    return (a - go()) / n * 1e6


def work():
    t = time.perf_counter()
    x = 0
    for i in range(1000000):
        x += i * i
    return (time.perf_counter() - t) * 1e3


cpu = re.search(r"model name\s*: (.*)", open("/proc/cpuinfo").read())
print(
    "processor:",
    cpu[1] if cpu else os.uname().machine,
    "| cores:",
    os.cpu_count(),
    "| load:",
    os.getloadavg()[0],
)
print(
    f"a new page of memory: {st.median(fault() for _ in range(7)):.2f} us | a million steps of Python: {st.median(work() for _ in range(7)):.0f} ms"
)
p, _ = start(False)
p.terminate()
p.wait()  # compiles the packs, once
table("No traces", round_(False))
table("No traces, --warm 1", round_(False, ("--warm", "1")))
table("Traced", round_(True))
time.sleep(1)
all_ = list(spans())
kids = collections.defaultdict(list)
for s in all_:
    kids[s["up"]].append(s)
rows = collections.defaultdict(lambda: collections.defaultdict(list))
for s in all_:
    if "faas.name" not in s["at"]:
        continue
    k = (
        s["at"]["faas.name"].split("/")[1],
        "first" if s["at"]["faas.coldstart"] else "warm",
    )
    rows[k]["whole"].append((s["ms"], 0, 0))
    rest = s["ms"]
    for c in kids[s["id"]]:
        rest -= c["ms"]
        rows[k][c["name"]].append(
            (
                c["ms"],
                c["at"].get("gooey.cpu_time_us", 0) / 1e3,
                c["at"].get("gooey.page_faults", 0),
            )
        )
    rows[k]["rest"].append((rest, 0, 0))
print(
    "\nWhere the time goes, medians: ms, of which processor ms, and new pages of memory"
)
for k in sorted(rows, key=lambda k: (k[1], LANGUAGES.index(k[0]))):
    print(
        f"{k[0]:11}{k[1]:6}",
        " | ".join(
            f"{n} {st.median(x[0] for x in v):.2f}"
            + (
                f" ({st.median(x[1] for x in v):.2f}, {st.median(x[2] for x in v):.0f})"
                if n not in ("whole", "rest", "hand over", "wait")
                else ""
            )
            for n, v in rows[k].items()
        ),
        f"[{len(rows[k]['whole'])}]",
    )
