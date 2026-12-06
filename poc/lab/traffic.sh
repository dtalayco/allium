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
# choice, not this script's. After the stream starts, the script
# reads /api/v1/links and prints the Links that moved, so the command
# always says what it actually loaded. Pass a Link key to assert the
# stream was supposed to cross it: if it did not, the script says so.
#
# Usage:
#   traffic.sh <from-host> <to-host> [seconds] [link-key]
#
# with host names as in addressing.txt (host1, host2, ...) and no
# seconds: until interrupted, at most the pinger's deadline (3600 s,
# or ALLIUM_TRAFFIC_DEADLINE). Run it from the host, where docker is
# on the PATH and the lab is up (make topo-up). The destination IP is
# read from the lab's addressing.txt; nothing else about the lab is
# assumed, and nothing is written into it.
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

# report_loaded prints the Links the stream actually crossed, read
# from the controller: ECMP chose the path, and the map colors what
# this reports. With a named Link, it says plainly whether the stream
# crossed it.
report_loaded() {
	sleep 4
	local body moved
	body=$(curl -s "$api/api/v1/links" || true)
	moved=$(BODY="$body" python3 -I - <<'PY' || true
import json, os, sys
try:
    body = json.loads(os.environ["BODY"])
except Exception:
    sys.exit(0)
links = body.get("links") if isinstance(body, dict) else body
if isinstance(links, dict):
    links = links.get("links")
rows = []
for l in links or []:
    a, b = l.get("a") or {}, l.get("b") or {}
    ka = f"{a.get('device','')}:{a.get('name','')}"
    kb = f"{b.get('device','')}:{b.get('name','')}"
    key = ka + "<->" + kb if ka < kb else kb + "<->" + ka
    hot = 0
    for d in ("a_to_b", "b_to_a"):
        sent = (l.get(d) or {}).get("sent") or {}
        hot = max(hot, sent.get("bps") or 0)
    if hot >= 1000:
        rows.append(f"{key}  ~{hot/1000:.0f} kb/s")
print("\n".join(rows))
PY
)
	echo "the stream crossed (ECMP chose the path):"
	if [ -z "$moved" ]; then
		echo "  nothing over 1 kb/s yet — wait a few seconds and check $api/api/v1/links"
	else
		echo "$moved" | sed 's/^/  /'
	fi
	if [ -n "$link" ] && ! echo "$moved" | grep -qi "^$link "; then
		echo "warning: the named Link '$link' is not among them — ECMP took another path" >&2
	fi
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
