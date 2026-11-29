#!/bin/sh
# A stand-in for terminal-notifier and osascript. It logs its name and its
# arguments. It fails when $FAKE_FAIL is "all" or its own name.
name=$(basename "$0")
printf '%s\n' "$name" "$@" >>"$FAKE_LOG"
if [ "$FAKE_FAIL" = "all" ] || [ "$FAKE_FAIL" = "$name" ]; then
	echo "nope" >&2
	exit 1
fi
