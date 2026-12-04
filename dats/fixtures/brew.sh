#!/bin/bash
# Lays out a Homebrew prefix with beacon in its Cellar and a link in bin. Then
# prints the install plan through the link and through the Cellar path. $1 is
# the beacon binary.
set -euo pipefail
B=$(realpath "$1")
p=$(realpath "$(mktemp -d)")
mkdir -p "$p/Cellar/beacon/1.2.3/bin" "$p/bin" "$p/tools"
cp "$B" "$p/Cellar/beacon/1.2.3/bin/beacon"
ln -s ../Cellar/beacon/1.2.3/bin/beacon "$p/bin/beacon"
export PATH="$p/tools:/usr/bin:/bin"

plan=$("$p/bin/beacon" install --print | sed "s|$p|PREFIX|g")
echo "$plan"
echo "Cellar paths through the link: $(echo "$plan" | grep -c /Cellar/ || true)"

plan=$("$p/Cellar/beacon/1.2.3/bin/beacon" install --print | sed "s|$p|PREFIX|g")
echo "Cellar paths through the Cellar: $(echo "$plan" | grep -c /Cellar/ || true)"
echo "link paths through the Cellar: $(echo "$plan" | grep -c 'PREFIX/bin/beacon' | sed 's/^[1-9][0-9]*$/some/')"
