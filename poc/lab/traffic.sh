#!/usr/bin/env bash
# Run host-to-host traffic over the lab fabric, for the heat map.
#
# The host containers carry no traffic generator (doc/poc.md early
# risk), so this one is self-contained: a fast ping stream, the same
# pattern lab-test.sh uses for the counter tests. One 1400-byte ping
# every 10 ms (-i 0.01) is about 1 Mb/s, which is visible on the
# 100 Gb/s lab links only through the rate math; the point is a rate
# that clearly rises and clearly settles, not a load test.
#
# The fabric is ECMP: which uplinks a stream crosses is the switches'
# choice, not this script's. The script snapshots /api/v1/links before
# the stream starts and again a few seconds after, and prints the
# Links whose rate ROSE — so other people's traffic is not credited to
# this stream, and the command always says what it actually loaded.
# Pass a Link key to assert the stream was supposed to cross it: if it
# did not, the script says so. The key matches flap.sh's listing in
# either order, case, or with its "-linux" suffix.
#
# Usage:
#   traffic.sh <from-host> <to-host> [seconds] [link-key]
#
# with host names as in addressing.txt (host1, host2, ...) and no
# seconds: until interrupted, at most the pinger's deadline (3600 s,
# or ALLIUM_TRAFFIC_DEADLINE). A Link counts as loaded when its rate
# rose by at least ALLIUM_TRAFFIC_DELTA kb/s (default 500). Run it
# from the host, where docker is on the PATH and the lab is up (make
# topo-up). The destination IP is read from the lab's addressing.txt;
# nothing else about the lab is assumed, and nothing is written into
# it.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

if [ $# -lt 2 ]; then
	echo "usage: $(basename "$0") <from-host> <to-host> [seconds] [link-key]" >&2
	echo "hosts: $(awk '$1 ~ /^host/ {print $1}' "$lab_dir/addressing.txt" | tr '\n' ' ')" >&2
	exit 2
fi

from=$1
to=$2
duration=${3:-0}
link=${4:-}
api=${ALLIUM_API:-http://localhost:8080}

# report_loaded prints the Links the stream actually loaded, read
# from the controller as a DELTA against a before-snapshot: ECMP
# chose the path, other traffic may already be running, and the map
# colors what this reports. A Link counts only if its rate rose by at
# least ALLIUM_TRAFFIC_DELTA kb/s (default 500) since the stream
# started. With a named Link, it says plainly whether the stream
# crossed it; the name matches in either endpoint order, either case,
# and with or without webmesh's "-linux" suffix, so a key pasted from
# flap.sh's list works (review round 2, F4).
delta_kbps=${ALLIUM_TRAFFIC_DELTA:-500}

# links_snapshot prints one "key<TAB>max-sent-bps" line per Link, the
# key normalized (lowercase, endpoints sorted, "-linux" stripped) so
# the API's names and webmesh's names meet in the middle.
links_snapshot() {
	BODY="$(curl -s "$api/api/v1/links" 2>/dev/null || true)" python3 -I - <<'PY' || true
import json, os, sys
try:
    body = json.loads(os.environ["BODY"])
except Exception:
    sys.exit(0)
links = body.get("links") if isinstance(body, dict) else body
if isinstance(links, dict):
    links = links.get("links")

def norm(dev, name):
    dev = (dev or "").lower()
    if dev.endswith("-linux"):
        dev = dev[: -len("-linux")]
    return dev + ":" + (name or "").lower()

for l in links or []:
    a, b = l.get("a") or {}, l.get("b") or {}
    ka, kb = norm(a.get("device"), a.get("name")), norm(b.get("device"), b.get("name"))
    key = min(ka, kb) + "<->" + max(ka, kb)
    hot = 0
    for d in ("a_to_b", "b_to_a"):
        sent = (l.get(d) or {}).get("sent") or {}
        hot = max(hot, sent.get("bps") or 0)
    print(f"{key}\t{hot:.0f}")
PY
}

report_loaded() {
	# The controller computes rates over a 5 s window: at 4 s the ramp
	# is still filling (measured: 118 kb/s at 3 s, 542 at 6 s, ~850 at
	# 9 s), so the report waits for the window to fill before it judges
	# the delta (review round 2, F4).
	sleep 8
	local after verdict
	after=$(links_snapshot)
	if [ -z "$baseline" ]; then
		echo "could not read a before-snapshot from $api — cannot tell which Links rose;"
		echo "check $api/api/v1/links a few seconds after the stream started"
		return
	fi
	verdict=$(AFTER="$after" BEFORE="$baseline" NAMED="$link" DELTA="$delta_kbps" python3 -I - <<'PY'
import os, sys

def parse(text):
    rates = {}
    for line in text.splitlines():
        if "\t" not in line:
            continue
        k, v = line.rsplit("\t", 1)
        try:
            rates[k] = float(v)
        except ValueError:
            pass
    return rates

def norm(name):
    name = name.strip().lower()
    if "<->" not in name:
        return name
    ka, kb = (p.strip() for p in name.split("<->", 1))
    def strip(dev):
        return dev[: -len("-linux")] if dev.endswith("-linux") else dev
    a, _, an = ka.partition(":")
    b, _, bn = kb.partition(":")
    return min(strip(a) + ":" + an, strip(b) + ":" + bn) + "<->" + \
           max(strip(a) + ":" + an, strip(b) + ":" + bn)

before, after = parse(os.environ.get("BEFORE", "")), parse(os.environ.get("AFTER", ""))
threshold = float(os.environ.get("DELTA", "500")) * 1000
named = norm(os.environ.get("NAMED", ""))
rose = []
for key, now in sorted(after.items()):
    gain = now - before.get(key, 0)
    if gain >= threshold:
        rose.append((key, gain, now))
if not rose:
    print(f"NONE\tNo Link rose by at least {threshold/1000:.0f} kb/s — "
          "if you expected one, check the API a few seconds later")
else:
    for key, gain, now in rose:
        print(f"ROSE\t{key}  +{gain/1000:.0f} kb/s (now ~{now/1000:.0f} kb/s)")
if named:
    hit = any(key == named for key, _, _ in rose)
    print("NAMED-HIT" if hit else "NAMED-MISS")
PY
)
	echo "the stream loaded these Links (rose >= ${delta_kbps} kb/s since start; ECMP chose the path):"
	while IFS=$'\t' read -r tag rest; do
		case "$tag" in
		ROSE) echo "  $rest" ;;
		NONE) echo "  $rest" ;;
		NAMED-HIT) echo "  the named Link is among them" ;;
		NAMED-MISS) echo "warning: the named Link '$link' is not among them — ECMP took another path" >&2 ;;
		esac
	done <<<"$verdict"
	return 0
}

ip=$(awk -v h="$to" '$1 == h && $3 ~ /^[0-9.]+\// {print $3; exit}' "$lab_dir/addressing.txt")
if [ -z "$ip" ]; then
	echo "$0: no address for $to in $lab_dir/addressing.txt" >&2
	exit 2
fi
ip=${ip%/*}

if ! docker inspect "$from" >/dev/null 2>&1; then
	echo "$0: container $from is not running (make topo-up?)" >&2
	exit 2
fi

# -q quiet, -i 0.01 one packet every 10 ms, -s 1400 payload, -w a
# deadline so a killed script cannot leave a pinger behind. The pid
# file names the pair, so two streams from one host do not overwrite
# each other's handle.
deadline=${ALLIUM_TRAFFIC_DEADLINE:-3600}
if [ "$duration" != 0 ]; then deadline=$duration; fi
pidfile="/tmp/allium-traffic-${from}-${to}.pid"

echo "traffic: $from -> $to ($ip), ${deadline}s deadline"
# The before-snapshot: taken before any ping starts, so the report
# after is a delta and not a credit-for-everything listing.
baseline=$(links_snapshot)
if [ "$duration" != 0 ]; then
	docker exec "$from" sh -c "ping -q -i 0.01 -s 1400 -w $deadline $ip" &
	pid=$!
	report_loaded
	wait "$pid" || true
	echo "traffic: stopped after ${duration}s"
else
	docker exec -d "$from" sh -c \
		"echo \$\$ > $pidfile; exec ping -q -i 0.01 -s 1400 -w $deadline $ip"
	hold() {
		docker exec "$from" sh -c "kill \$(cat $pidfile) 2>/dev/null; rm -f $pidfile" || true
	}
	trap 'hold; echo "traffic: stopped"; exit 0' INT TERM
	trap hold EXIT
	echo "traffic: running in the background until interrupted (the pinger's own deadline is ${deadline}s)"
	report_loaded
	# Hold for the pinger's own deadline (a portable "forever" enough:
	# the ping stops at the same time, and Ctrl-C kills it earlier).
	sleep "$deadline" &
	wait "$!"
fi
