"""Two web servers on this machine for the reach page's checks: one that the
page is allowed, whose /away sends a browser to the other, and that other.
Run by itself, it prints the first one's address and then the other's count
of requests each time a line comes in."""

import http.server
import sys
import threading

TEXT = "hello from the site it may reach"
_others = []


def _serve(answer):
    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            status, headers, body = answer(self.path)
            self.send_response(status)
            for name, value in {**headers, "Content-Length": str(len(body))}.items():
                self.send_header(name, value)
            self.end_headers()
            self.wfile.write(body.encode())

        def log_message(self, *_):
            pass

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return f"http://127.0.0.1:{server.server_port}"


def _other(path):
    _others.append(path)
    return 200, {}, "from a site it may not reach"


def start():
    """The allowed site's address."""
    other = _serve(_other)
    return _serve(lambda path: (302, {"Location": other}, "") if path == "/away" else (200, {}, TEXT))


def other_requests():
    return len(_others)


if __name__ == "__main__":
    print(start(), flush=True)
    for _ in sys.stdin:
        print(other_requests(), flush=True)
