#!/bin/bash
# Runs a daemon on a private go-ipc name, then shows one item of work, moves
# it, and ends it. $1 is the beacon binary.
set -euo pipefail
B=$(realpath "$1")
d=$(mktemp -d)
export BEACON_CONFIG_DIR=$d/cfg BEACON_STATE_DIR=$d/state BEACON_IPC=bcn-prog-$$
"$B" daemon 2>"$d/daemon.log" &
pid=$!
trap 'kill $pid 2>/dev/null; wait $pid 2>/dev/null || true; cat "$d/daemon.log" >&2' EXIT

"$B" progress --key build --value 0/40 "Building the app"
"$B" progress --key build --value 12/40
"$B" list
"$B" progress --key build --value 80% --body linking
echo "linking shown: $("$B" list --json | grep -c '"body": "linking"')"
"$B" progress --key build --value ended "Building the app ABORTED"
"$B" list
echo "ended expires: $("$B" list --json | grep -c '"expires_at"')"
"$B" progress --key build --value succeeded
"$B" progress --key build --done
"$B" list

# A tick writes no history row. The rows are the start, its pop, the new body, the ended state, the result and the end.
echo "history rows: $("$B" history build | grep -c 'emit/event/build')"

st=0
"$B" progress --key nobody --value 1/2 2>"$d/err" || st=$?
echo "no title status: $st"
cat "$d/err"
