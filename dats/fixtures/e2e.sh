#!/bin/bash
# Runs a daemon on a private go-ipc name and a TCP port, then drives it with
# the CLI over both. $1 is the beacon binary. The first command needs no wait
# loop: a go-ipc dial parks until the daemon listens.
set -euo pipefail
B=$(realpath "$1")
d=$(mktemp -d)
export BEACON_CONFIG_DIR=$d/cfg BEACON_STATE_DIR=$d/state BEACON_IPC=bcn-e2e-$$
port=$((20000 + RANDOM % 20000))
"$B" daemon --listen "127.0.0.1:$port" 2>"$d/daemon.log" &
pid=$!
trap 'kill $pid 2>/dev/null; wait $pid 2>/dev/null || true; cat "$d/daemon.log" >&2' EXIT
"$B" emit --key backup --severity page --url https://example.test "nightly backup failed"
tok=$("$B" token)
"$B" --server "http://127.0.0.1:$port" --token "$tok" ack backup
"$B" list
"$B" emit --key backup --resolve
"$B" list --all --json | grep -c '"state": "resolved"'
