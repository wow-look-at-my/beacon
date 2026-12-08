#!/bin/bash
# Runs a daemon from a Homebrew-shaped prefix, then upgrades it as brew does.
# A new version in the Cellar, the link moved to it, the version deleted. A
# broken version comes first. $1 is the beacon binary.
set -euo pipefail
B=$(realpath "$1")
d=$(realpath "$(mktemp -d)")
p=$d/prefix
export BEACON_CONFIG_DIR=$d/cfg BEACON_STATE_DIR=$d/state BEACON_IPC=bcn-upgrade-$$
port=$((20000 + RANDOM % 20000))

# link points the prefix's bin/beacon at a version, as brew link does.
link() {
	mkdir -p "$p/bin"
	ln -sfn "../Cellar/beacon/$1/bin/beacon" "$p/bin/beacon"
}

# wait_for runs a command until it succeeds, for at most $1 seconds.
wait_for() {
	local end=$((SECONDS + $1))
	shift
	until "$@" >/dev/null 2>&1; do
		if ((SECONDS >= end)); then
			echo "timed out: $*" >&2
			return 1
		fi
		sleep 0.1
	done
}

mkdir -p "$p/Cellar/beacon/1.0/bin"
cp "$B" "$p/Cellar/beacon/1.0/bin/beacon"
link 1.0
/bin/sh "$p/bin/beacon" daemon --listen "127.0.0.1:$port" --upgrade-poll 100ms 2>"$d/daemon.log" &
pid=$!
trap 'kill $pid ${wpid:-} ${lpid:-} 2>/dev/null; wait $pid 2>/dev/null || true; cat "$d/daemon.log" >&2; for w in watch local; do echo "== $w watch" >&2; cat "$d/$w.out" >&2 2>/dev/null || true; done' EXIT

"$B" emit --key kept --severity badge "kept across the upgrade"
tok=$("$B" token)
remote=(--server "http://127.0.0.1:$port" --token "$tok")
"$B" "${remote[@]}" watch >"$d/watch.out" 2>&1 &
wpid=$!
"$B" watch >"$d/local.out" 2>&1 &
lpid=$!
wait_for 20 grep -q snapshot "$d/watch.out"
wait_for 20 grep -q snapshot "$d/local.out"

mkdir -p "$p/Cellar/beacon/1.5/bin"
printf '#!/bin/sh\necho "this build is broken" >&2\nexit 3\n' >"$p/Cellar/beacon/1.5/bin/beacon"
chmod +x "$p/Cellar/beacon/1.5/bin/beacon"
link 1.5
# snapshots_ge succeeds when file $1 holds at least $2 snapshots. wait_for
# runs it again on each try, so the count is fresh.
snapshots_ge() {
	test "$(grep -c snapshot "$1")" -ge "$2"
}

# alerts prints each alert as its ID and state.
alerts() {
	"$B" list --all | awk 'NR > 1 { print $1, $2 }'
}
wait_for 20 grep -q "the new binary does not start" "$d/daemon.log"
wait_for 20 sh -c "'$B' list | grep -q beacon/upgrade/binary"
echo "broken build: $(alerts | grep beacon/upgrade)"
kill -0 $pid && echo "after the broken build the daemon still runs"

mkdir -p "$p/Cellar/beacon/2.0/bin"
cp "$B" "$p/Cellar/beacon/2.0/bin/beacon"
link 2.0
rm -rf "$p/Cellar/beacon/1.0" "$p/Cellar/beacon/1.5"
wait_for 20 grep -q "restarts on it in place" "$d/daemon.log"
wait_for 20 snapshots_ge "$d/watch.out" 2
wait_for 20 snapshots_ge "$d/local.out" 2

kill -0 $pid && echo "the same process runs: pid $pid"
kill -0 $wpid && echo "watch over TCP did not drop"
kill -0 $lpid && echo "watch over go-ipc did not drop"
echo "daemon starts in the log: $(grep -c 'config loaded' "$d/daemon.log")"
alerts
"$B" "${remote[@]}" emit --key after --severity badge "after the upgrade"
wait_for 20 grep -q "emit/event/after" "$d/watch.out"
wait_for 20 grep -q "emit/event/after" "$d/local.out"
echo "both watches saw the new alert"
