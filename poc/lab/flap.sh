#!/usr/bin/env bash
# Flap a lab Link through the webmesh patch panel, for the heat map.
#
# The webmesh container owns the wiring and exposes a REST API
# (sonic-lab, webmesh/internal/api.go): GET /v1/lists the applied
# Links, and POST /v1/links/{key}/down and /up move one. The lab
# publishes it on the host at :8092 (docker-compose.yml maps 8092 to
# the container's 9090); ALLIUM_LAB_WEBMESH overrides.
#
# Usage:
#   flap.sh <name> [cycles] [hold-seconds]
#
# <name> is a case-insensitive fragment of the Link's key, e.g.
# "spine1:ethernet0<->leaf1:ethernet0" or just "leaf1". Cycles
# (default 3) is how many down/up pairs run; hold (default 3 s) is
# how long each end stays down. Run from the host with the lab up.
set -euo pipefail

webmesh=${ALLIUM_LAB_WEBMESH:-http://localhost:8092}

# links_json prints the applied Links as {"key": ..., "a": "dev:port",
# "b": "dev:port"}, one per line, the key built the way webmesh
# builds it (the id if it has one, else the two ends, lower first).
# With no argument it lists every applied Link.
links_json() {
	local body
	body=$(curl -fsS "$webmesh/v1/links") || return 1
	FRAG="${1:-}" BODY="$body" python3 -I - <<'PY'
import json, os, sys
frag = os.environ.get("FRAG", "").lower()
body = json.loads(os.environ["BODY"])
hits = []
for l in body.get("links", []):
    eps = l.get("endpoints") or []
    if len(eps) != 2:
        continue
    a, b = eps[0], eps[1]
    key = l.get("id") or f"{a['device']}:{a['port']}<->{b['device']}:{b['port']}"
    if frag in key.lower():
        hits.append((key, a, b))
if not frag:
    for key, _, _ in hits:
        print(f"  {key}")
    sys.exit(0)
if not hits:
    sys.exit(1)
if len(hits) > 1:
    for key, _, _ in hits:
        print(key, file=sys.stderr)
    sys.exit(2)
key, a, b = hits[0]
print(json.dumps({"key": key, "a": f"{a['device']}:{a['port']}", "b": f"{b['device']}:{b['port']}"}))
PY
}

if [ $# -lt 1 ]; then
	echo "usage: $(basename "$0") <name-fragment> [cycles] [hold-seconds]" >&2
	echo "links:" >&2
	links_json "" >&2
	exit 2
fi

frag=$1
cycles=${2:-3}
hold=${3:-3}

errfile=$(mktemp)
trap 'rm -f "$errfile"' EXIT
set +e
entry=$(links_json "$frag" 2>"$errfile")
rc=$?
set -e
if [ "$rc" -ne 0 ] || [ -z "$entry" ]; then
	if [ -s "$errfile" ]; then
		echo "$0: '$frag' matched several Links; name one exactly:" >&2
		cat "$errfile" >&2
	else
		echo "$0: no applied Link matches '$frag'" >&2
	fi
	exit 2
fi

key=$(echo "$entry" | python3 -I -c 'import json,sys; print(json.load(sys.stdin)["key"])')
pretty=$(echo "$entry" | python3 -I -c 'import json,sys; e=json.load(sys.stdin); print(e["a"]+" <-> "+e["b"])')

enc() { python3 -I -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$1"; }
ekey=$(enc "$key")

echo "flap: $pretty (key $key) — $cycles cycles, ${hold}s down each"
for i in $(seq 1 "$cycles"); do
	echo "  cycle $i: down"
	curl -fsS -X POST "$webmesh/v1/links/$ekey/down" >/dev/null
	sleep "$hold"
	echo "  cycle $i: up"
	curl -fsS -X POST "$webmesh/v1/links/$ekey/up" >/dev/null
	[ "$i" -lt "$cycles" ] && sleep 1
done
echo "flap: done"
