#!/usr/bin/env bash
# evidence-to-log.sh DIR: puts DIR, the pictures and logs a job made, into the
# job's own log, so that whoever checks them needs nothing but the log:
#   grep -o 'EVIDENCE .*' LOG | cut -d' ' -f2 | base64 -d | tar xz
set -euo pipefail
[ -d "$1" ] || { echo "no evidence in $1"; exit 0; }
tar -C "$1" -cz . | base64 -w 4000 | sed 's/^/EVIDENCE /'
