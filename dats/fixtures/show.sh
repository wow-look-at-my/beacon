#!/bin/bash
# This covers runs a daemon on a private go-ipc name. Then pushes an alert
# with a show time and one with a negative show time. $1 is the beacon binary.
set -euo pipefail
B=$(realpath "$1")
d=$(mktemp -d)
export BEACON_CONFIG_DIR=$d/cfg BEACON_STATE_DIR=$d/state BEACON_IPC=bcn-show-$$
"$B" daemon 2>"$d/daemon.log" &
pid=$!
trap 'kill $pid 2>/dev/null; wait $pid 2>/dev/null || true; cat "$d/daemon.log" >&2' EXIT

"$B" emit --key saved --show 5s --ttl 5s "Todo added: buy milk"
echo "show stored: $("$B" list --json | grep -c '"show": 5000000000')"

st=0
"$B" emit --key bad --show -1s "nope" 2>"$d/err" || st=$?
echo "negative show status: $st"
cat "$d/err"
