#!/bin/bash
# Runs a daemon on a private go-ipc name, then asks questions and ends each a
# different way. $1 is the beacon binary.
set -euo pipefail
B=$(realpath "$1")
d=$(mktemp -d)
export BEACON_CONFIG_DIR=$d/cfg BEACON_STATE_DIR=$d/state BEACON_IPC=bcn-ask-$$
"$B" daemon 2>"$d/daemon.log" &
pid=$!
trap 'kill $pid 2>/dev/null; wait $pid 2>/dev/null || true; cat "$d/daemon.log" >&2' EXIT

# An ask runs in the background. This waits until the daemon holds its alert.
listed() {
	for _ in $(seq 100); do
		if "$B" list | grep -q "emit/event/$1 "; then
			return 0
		fi
		sleep 0.1
	done
	echo "the alert $1 never appeared" >&2
	return 1
}

# A pick ends the ask with the answer on stdout.
"$B" ask --key q1 --choice Allow --choice Deny "allow it?" >"$d/q1.out" &
ask=$!
listed q1
"$B" list
"$B" answer q1 Deny
st=0
wait $ask || st=$?
echo "q1 said: $(cat "$d/q1.out") status: $st"

# A resolve by another hand ends the ask with no answer.
"$B" ask --key q2 --choice Allow --choice Deny "allow it?" >"$d/q2.out" 2>"$d/q2.err" &
ask=$!
listed q2
"$B" emit --key q2 --resolve
st=0
wait $ask || st=$?
echo "q2 said: [$(cat "$d/q2.out")] status: $st"
cat "$d/q2.err"

# A choice that was not offered is refused. A signal withdraws the question.
"$B" ask --key q3 --choice Allow --choice Deny "allow it?" >"$d/q3.out" &
ask=$!
listed q3
st=0
"$B" answer q3 Maybe 2>"$d/q3.err" || st=$?
echo "bad answer status: $st"
cat "$d/q3.err"
kill -TERM $ask
st=0
wait $ask || st=$?
echo "q3 status: $st"
"$B" list
