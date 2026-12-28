#!/usr/bin/env bash
# Tests for play-upload.sh, against a small server in the place of Google Play.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
server=""
trap '[ -z "$server" ] || kill "$server" 2>/dev/null || true; rm -rf "$tmp"' EXIT

cat >"$tmp/play.py" <<'PY'
import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

mode, log, port_file = sys.argv[1:]
state = {"status": None, "edits": 0}
BASE = "/androidpublisher/v3/applications/com.example/edits"


class Play(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def answer(self, code, body):
        data = json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def handle_any(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        with open(log, "a") as f:
            f.write(f"{self.command} {self.path}\n")
        if self.headers.get("Authorization") != "Bearer t0ken":
            return self.answer(401, {"error": {"message": "bad token"}})
        if self.path == BASE:
            state["edits"] += 1
            return self.answer(200, {"id": f"e{state['edits']}"})
        # A refused commit closes its edit here, so only the newest one is open.
        edit = f"e{state['edits']}"
        if self.path == f"/upload{BASE}/{edit}/bundles?uploadType=media":
            if mode == "used":
                return self.answer(403, {"error": {"message": "Version code 7 has already been used."}})
            return self.answer(200, {"versionCode": 7} if body == b"bundle" else {})
        if self.path == f"{BASE}/{edit}/tracks/internal":
            release = json.loads(body)["releases"][0]
            assert release["versionCodes"] == ["7"] and release["name"] == "1.0.7", release
            state["status"] = release["status"]
            return self.answer(200, {})
        if self.path == f"{BASE}/{edit}:commit":
            if mode == "draft" and state["status"] != "draft":
                return self.answer(400, {"error": {"message": "Only releases with status draft may be created on draft app."}})
            if mode == "refused":
                return self.answer(400, {"error": {"message": "Policy."}})
            return self.answer(200, {"id": edit})
        return self.answer(404, {"error": {"message": self.path}})

    do_POST = do_PUT = handle_any


http = HTTPServer(("127.0.0.1", 0), Play)
with open(port_file, "w") as f:
    f.write(str(http.server_port))
http.serve_forever()
PY
printf bundle >"$tmp/app.aab"

fail=0
check() {
  if [ "$2" = "$3" ]; then
    printf 'ok   %s\n' "$1"
  else
    printf 'FAIL %s\n       expected: %s\n       actual:   %s\n' "$1" "$2" "$3"
    fail=1
  fi
}

# run <mode> [token]: sets $out, $err and $code.
run() {
  rm -f "$tmp/port" "$tmp/log"
  python3 "$tmp/play.py" "$1" "$tmp/log" "$tmp/port" &
  server=$!
  for _ in $(seq 50); do [ -s "$tmp/port" ] && break; sleep 0.1; done
  code=0
  out="$(NO_PROXY=127.0.0.1 no_proxy=127.0.0.1 PLAY_API="http://127.0.0.1:$(cat "$tmp/port")" PLAY_TOKEN="${2:-t0ken}" \
    "$here/play-upload.sh" com.example "$tmp/app.aab" internal 1.0.7 2>"$tmp/err")" || code=$?
  err="$(cat "$tmp/err")"
  kill "$server" && wait "$server" 2>/dev/null || true
  server=""
}

run live
check "a live app gets a finished release" "0 completed" "$code $out"
run draft
check "a draft app gets a draft release" "0 draft" "$code $out"
check "in an edit of its own" 2 "$(grep ':commit' "$tmp/log" | sort -u | wc -l)"
run refused
check "another refusal fails" "1 " "$code $out"
check "and names Google's reason" "::error::Google Play: the release was refused: Policy." "$err"
run used
check "a used version code fails before the track" "1 0" "$code $(grep -c /tracks/ "$tmp/log" || true)"
run live wrong
check "a wrong token fails" 1 "$code"
code=0
PLAY_TOKEN='' "$here/play-upload.sh" a b c d >/dev/null 2>&1 || code=$?
check "no token is a usage error" 2 "$code"

exit "$fail"
