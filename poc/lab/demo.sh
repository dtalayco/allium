#!/usr/bin/env bash
# M3 demo: one command (doc/poc.md M3, ask 8).
#
# Brings up the lab if it is not up, starts the controller if it is
# not answering, waits for the first pass, then runs traffic and a
# Link flap together and shows the API's before/during/after. The
# full bodies are saved to a captures directory, and the last line
# says where to look and how to stop the controller.
#
# Usage:
#   lab/demo.sh
#
# Needs SONIC_LAB (lab/lab-env.sh) and docker on the PATH.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
cd "$here/.."
# shellcheck source=lab/lab-env.sh
. "$here/lab-env.sh"

api="http://localhost:$ALLIUM_PORT/api/v1"
ts=$(date +%Y%m%d-%H%M%S)
out="${TMPDIR:-/tmp}/allium-demo-$ts"
mkdir -p "$out"

say() { printf '\n== %s\n' "$*"; }

# 1. The lab, if it is not already up.
if docker ps --format '{{.Names}}' | grep -qx sonic-spine1; then
	say "lab is already up"
else
	say "bringing up the lab (about a minute)"
	make topo-up
fi

# 2. The controller, if it is not already answering.
if curl -sf "$api/links" >/dev/null 2>&1; then
	say "controller already answers at $api"
else
	say "starting the controller (log: $out/controller.log)"
	( nohup ./lab/controller-up.sh >"$out/controller.log" 2>&1 & )
	for i in $(seq 1 60); do
		curl -sf "$api/links" >/dev/null 2>&1 && break
		sleep 2
	done
	if ! curl -sf "$api/links" >/dev/null 2>&1; then
		echo "the controller did not answer; see $out/controller.log and $ALLIUM_LOG_FILE" >&2
		exit 1
	fi
fi

# 3. Wait for a pass with Links.
say "waiting for the first pass with Links"
links_n=0
for i in $(seq 1 90); do
	links_n=$(curl -s "$api/links" 2>/dev/null |
		python3 -I -c 'import json,sys
try: print(len(json.load(sys.stdin).get("links") or []))
except Exception: print(0)' 2>/dev/null || echo 0)
	[ "${links_n:-0}" -gt 0 ] && break
	sleep 2
done
if [ "${links_n:-0}" -le 0 ]; then
	echo "no Links in the first pass" >&2
	exit 1
fi
echo "first pass: $links_n links"

# capture saves the /links and /diff bodies under the label and prints
# what is moving (over 5 kb/s in either direction — the map's moving
# floor, MOVING_FLOOR_BPS in web/util.js) and what is wrong.
capture() {
	local label=$1
	curl -s "$api/links" >"$out/links-$label.json"
	curl -s "$api/diff" >"$out/diff-$label.json"
	python3 -I - "$out/links-$label.json" "$out/diff-$label.json" <<'PY'
import json, sys
links = json.load(open(sys.argv[1])).get("links") or []
diff = json.load(open(sys.argv[2]))
moving = []
for l in links:
    best = 0
    for d in (l.get("a_to_b"), l.get("b_to_a")):
        s = (d or {}).get("sent") or {}
        best = max(best, s.get("bps") or 0)
    if best >= 5000:
        a, b = l["a"], l["b"]
        moving.append(f"{a['device']}:{a['name']}<->{b['device']}:{b['name']} {best/1000:.0f} kb/s")
print("  moving: " + (", ".join(moving) if moving else "quiet (under 5 kb/s everywhere)"))
errors = list((diff.get("errors") or {}).keys()) if isinstance(diff.get("errors"), dict) else []
for k in errors:
    print(f"  errors:   {k} unreachable")
inc = [x.get("kind", "?") for x in diff.get("inconsistencies") or []]
if inc:
    print("  diff:   " + ", ".join("inconsistency " + k for k in inc))
disc = []
for x in diff.get("discrepancies") or []:
    d2 = x.get("discovered") or x.get("intended") or {}
    a, b = d2.get("a") or {}, d2.get("b") or {}
    disc.append(f"{x.get('kind','?')} {a.get('device','?')}:{a.get('name','?')}<->{b.get('device','?')}:{b.get('name','?')}")
if disc:
    print("  diff:   " + ", ".join(disc))
if not errors and not inc and not disc:
    print("  diff:   clean")
PY
}

# 4. Before: the quiet fabric.
say "before: quiet fabric"
capture before

# 5. Traffic and a flap, together. The flap's second down window
# (about 13 s to 25 s) is where "during" looks, so the diff is caught
# with the Link still down while the traffic is at full rate.
#
# Pick a Link to flap: the quiet leaf2 uplink, off the ping path.
# The webmesh panel names devices with a "-linux" suffix, so the
# candidates try both spellings, and the fragment must match exactly
# one applied Link.
panel=$(./lab/flap.sh 2>&1 || true)
flap_frag=""
for cand in "leaf2-linux:Ethernet4" "leaf2:Ethernet4"; do
	n=$(printf '%s\n' "$panel" | grep -ci "$cand" || true)
	if [ "${n:-0}" -eq 1 ]; then flap_frag=$cand; break; fi
done
if [ -z "$flap_frag" ]; then
	echo "no Link to flap in the webmesh panel (want one leaf2 uplink)" >&2
	exit 1
fi
say "starting traffic host1 -> host3 (75 s) and flapping $flap_frag"
./lab/traffic.sh host1 host3 75 >/dev/null 2>&1 &
traffic=$!
./lab/flap.sh "$flap_frag" 2 12 >/dev/null 2>&1 &
flap=$!

# 6. During.
sleep 20
say "during: traffic at full rate, flapped Link down"
capture during

# 7. Let both end, let the fabric settle, then after.
wait "$traffic" "$flap" 2>/dev/null || true
sleep 15
say "after: traffic stopped, Link back up"
capture after

# 8. Where to look.
say "look"
echo "  heat map    http://localhost:$ALLIUM_PORT/"
echo "  API         $api/links    $api/diff    $api/events"
echo "  captures    $out"
echo "  controller  left running — stop it with: docker stop allium-controller"
