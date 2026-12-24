#!/bin/sh
# Talks to a real server with real clients. Usage: test/clients.sh, with redis-cli, python and node on the path (or in REDIS_CLI, PYTHON, NODE).
# The node packages redis and ioredis must be installed in the directory NODE_DIR.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
port=${PORT:-16674}
go build -C "$root" -o "$work/noshow" .
"$work/noshow" serve -addr 127.0.0.1:$port -db "$work/noshow.db" >"$work/log" &
server=$!
trap 'kill $server 2>/dev/null; wait $server 2>/dev/null || true; rm -rf "$work"' EXIT
sleep 1

cli=${REDIS_CLI:-redis-cli}
is() {
	want=$1
	shift
	got=$("$cli" -p $port "$@")
	[ "$got" = "$want" ] || { echo "redis-cli $*: got '$got', want '$want'"; exit 1; }
}
is 2 SEEN cli:a cli:b
is learning GET cli:a
is "cli:a
cli:b" KEYS 'cli:*'
is "2 keys: 2 learning" WHY 'cli:*'
is PONG -3 PING
is 1 DEL cli:b
[ "$(printf 'SEEN cli:c\r\nSEEN cli:d\r\n' | "$cli" -p $port --pipe | tail -1)" = "errors: 0, replies: 2" ] || { echo "redis-cli --pipe failed"; exit 1; }
[ "$(printf 'get cli:c\n' | "$cli" -p $port)" = learning ] || { echo "redis-cli without arguments failed"; exit 1; }
"$cli" --version | sed 's/$/ ok/'

${PYTHON:-python3} "$root/test/clients.py" $port
(cd "${NODE_DIR:-.}" && ${NODE:-node} "$root/test/clients.mjs" $port)
