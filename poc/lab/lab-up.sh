#!/usr/bin/env bash
# Bring up a sonic-lab topology for the Allium POC.
#
# Uses a local checkout of mestery/sonic-lab (SONIC_LAB) and its tgen
# generator. tgen requires its output directory to be a direct child
# of the sonic-lab checkout, so the lab is generated into
# $SONIC_LAB/$ALLIUM_LAB_NAME (default: allium-lab).
#
# After the lab is up, this script applies two runtime workarounds
# (see doc/poc-notes/m0-sonic-access.md):
#   * enables port counter polling on every switch, and
#   * starts a socat forwarder on each switch so Redis is reachable at
#     <switch mgmt IP>:$REDIS_FWD_PORT from the lab network.
#
# Environment:
#   SONIC_LAB         path to the sonic-lab checkout (required)
#   ALLIUM_LAB_NAME   lab directory name under SONIC_LAB (allium-lab)
#   LAB_SPINES        number of spines (2)
#   LAB_LEAVES        number of leaves (4)
#   LAB_HOSTS         hosts per leaf (1)
#   REDIS_FWD_PORT    TCP port for the Redis forwarder (6380)
#   COUNTER_POLL_MS   port counter poll interval in ms (1000)
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

spines=${LAB_SPINES:-2}
leaves=${LAB_LEAVES:-4}
hosts=${LAB_HOSTS:-1}
fwd_port=${REDIS_FWD_PORT:-6380}
poll_ms=${COUNTER_POLL_MS:-1000}

echo "Generating ${spines}x${leaves} lab (${hosts} host(s) per leaf) in $lab_dir"
(cd "$SONIC_LAB/tgen" && go run . -s "$spines" -l "$leaves" -h "$hosts" -o "../$lab_name/")

# tgen uses fixed container names (sonic-leaf1, webmesh, ...), so a
# container left over from any other sonic-lab lab blocks this one.
conflicts=$(cd "$lab_dir" && docker compose config --format json |
	python3 -I -c 'import json,sys; print("\n".join(s["container_name"] for s in json.load(sys.stdin)["services"].values() if "container_name" in s))' |
	while read -r name; do
		project=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$name" 2>/dev/null) || continue
		[ "$project" = "$lab_name" ] || echo "  $name (compose project: ${project:-none})"
	done)
if [ -n "$conflicts" ]; then
	echo "These containers belong to another lab and use names this lab needs:" >&2
	echo "$conflicts" >&2
	echo "Remove them (e.g. 'docker compose down' in that lab's directory) and retry." >&2
	exit 1
fi

echo "Starting lab (this also applies host addressing and waits for switches)"
(cd "$lab_dir" && ./start.sh)

for sw in $(lab_switches); do
	c="sonic-$sw"
	echo "Waiting for $c to finish booting"
	for _ in $(seq 1 150); do
		docker exec "$c" test -f /tmp/sonic-lab-ready 2>/dev/null && break
		sleep 2
	done
	docker exec "$c" test -f /tmp/sonic-lab-ready || {
		echo "$c did not become ready" >&2
		exit 1
	}

	docker exec "$c" counterpoll port enable >/dev/null
	docker exec "$c" counterpoll port interval "$poll_ms" >/dev/null

	if ! docker exec "$c" sh -c "ss -ltn | grep -q ':$fwd_port '"; then
		docker exec -d "$c" socat "TCP-LISTEN:$fwd_port,fork,reuseaddr" UNIX-CONNECT:/var/run/redis/redis.sock
	fi
done

echo
echo "Lab is up. Controller access (from a container on network $(lab_network)):"
for sw in $(lab_switches); do
	printf '  %-8s redis %s:%s\n' "$sw" "$(switch_mgmt_ip "$sw")" "$fwd_port"
done
echo "Webmesh API: http://localhost:8092"
