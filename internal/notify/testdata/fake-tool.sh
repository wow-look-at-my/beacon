#!/bin/sh
# A stand-in for terminal-notifier and osascript.
printf '%s\n' "$(basename "$0")" "$@" >>"$FAKE_LOG"
if [ -n "$FAKE_FAIL" ]; then
	echo "nope" >&2
	exit 1
fi
