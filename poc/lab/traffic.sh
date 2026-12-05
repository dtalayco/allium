#!/usr/bin/env bash
# Run host-to-host traffic over the lab fabric, for the heat map.
#
# The host containers carry no traffic generator (doc/poc.md early
# risk), so this one is self-contained: a fast ping stream, the same
# pattern lab-test.sh uses for the counter tests. A 1400-byte ping at
# 100/s is about 1.1 Mb/s, which is visible on the 100 Gb/s lab links
# only through the rate math, so the stream is as fast as the host's
# scheduler allows it to be; the point is a rate that clearly rises
# and clearly settles, not a load test.
#
# Usage:
#   traffic.sh <from-host> <to-host> [seconds]
#
# with host names as in addressing.txt (host1, host2, ...) and no
# seconds: until interrupted. Run it from the host, where docker is
# on the PATH and the lab is up (make topo-up). The destination IP is
# read from the lab's addressing.txt; nothing else about the lab is
# assumed, and nothing is written into it.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

if [ $# -lt 2 ]; then
	echo "usage: $(basename "$0") <from-host> <to-host> [seconds]" >&2
	echo "hosts: $(awk '$1 ~ /^host/ {print $1}' "$lab_dir/addressing.txt" | tr '\n' ' ')" >&2
	exit 2
fi

from=$1
to=$2
duration=${3:-0}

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
# deadline so a killed script cannot leave a pinger behind.
deadline=3600
if [ "$duration" != 0 ]; then deadline=$duration; fi

echo "traffic: $from -> $to ($ip) for ${duration:+$duration s}${duration:-forever}"
if [ "$duration" != 0 ]; then
	docker exec "$from" sh -c "ping -q -i 0.01 -s 1400 -w $deadline $ip" &
	pid=$!
	wait "$pid" || true
	echo "traffic: stopped after ${duration}s"
else
	docker exec -d "$from" sh -c \
		"echo \$\$ > /tmp/allium-traffic.pid; exec ping -q -i 0.01 -s 1400 -w $deadline $ip"
	hold() {
		docker exec "$from" sh -c 'kill $(cat /tmp/allium-traffic.pid) 2>/dev/null; rm -f /tmp/allium-traffic.pid' || true
	}
	trap 'hold; echo "traffic: stopped"; exit 0' INT TERM
	trap hold EXIT
	echo "traffic: running in the background for ${deadline}s; Ctrl-C stops it"
	# Hold for the pinger's own deadline (a portable "forever" enough:
	# the ping stops at the same time, and Ctrl-C kills it earlier).
	sleep "$deadline" &
	wait "$!"
fi
