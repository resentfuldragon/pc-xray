#!/bin/sh
# Starts PC X-Ray in its headless mode (-serve) and checks that the engine answers:
# the page loads, the start link trades for a key, and /api/start reports the version.
# Usage: smoke-test.sh <expected version> <program> [arguments...]
set -eu
want=$1
shift
port=${PORT:-47231}
host=127.0.0.1:$port
log=$(mktemp)
setsid "$@" -serve "$host" >"$log" 2>&1 &
pid=$!
trap 'kill -- -$pid 2>/dev/null || true; pkill -f -- "-serve $host" || true; rm -f "$log"' EXIT
url=
for _ in $(seq 1 60); do
  url=$(grep -m1 '^http://' "$log" || true)
  [ -n "$url" ] && break
  sleep 0.5
done
[ -n "$url" ] || { echo "no start link; output:"; cat "$log"; exit 1; }
curl -fsS "$url" | grep -q "<title>PC X-Ray</title>" || { echo "page did not load"; exit 1; }
key=$(curl -fsS -X POST -H "X-Ticket: ${url##*t=}" "http://$host/api/open" | sed -n 's/.*"key":"\([0-9a-f]*\)".*/\1/p')
[ -n "$key" ] || { echo "no key"; exit 1; }
start=$(curl -fsS -H "X-Key: $key" "http://$host/api/start")
echo "$start" | grep -q "\"version\":\"$want\"" || { echo "unexpected answer: $start"; exit 1; }
echo "ok: $* answered as version $want"
