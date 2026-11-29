#!/bin/sh
# A stand-in for the menu bar helper. It speaks the macbar.js protocol. It
# acks every message, clicks the last item of every menu it gets, and exits
# with an error when a tooltip says "die".
echo '{"ready":true}'
while IFS= read -r line; do
	seq=$(printf '%s' "$line" | sed -n 's/.*"seq":\([0-9]*\).*/\1/p')
	echo "{\"applied\":$seq}"
	case "$line" in
	*'"menu"'*)
		id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
		[ -n "$id" ] && echo "{\"click\":$id}"
		;;
	*'"tooltip":"die"'*)
		echo "helper crashed" >&2
		exit 3
		;;
	*'"tooltip":"bad"'*)
		echo '{"error":"cannot apply"}'
		echo 'not json'
		;;
	esac
done
