#!/usr/bin/env bash
# Bring up a sonic-lab topology for the Allium POC.
#
# Uses a local checkout of mestery/sonic-lab (SONIC_LAB) and its tgen
# generator. tgen requires its output directory to be a direct child
# of the sonic-lab checkout, so the lab is generated into
# $SONIC_LAB/$ALLIUM_LAB_NAME (default: allium-lab).
#
# Every change the POC makes on a switch is in switch-init.sh, which
# runs inside each SONiC container on every boot. This script adds it
# with a compose override file (docker-compose.override.yml in the lab
# directory), so sonic-lab's own files are not modified. See
# "Assumptions about managed switches" in
# doc/poc-notes/m0-sonic-access.md.
#
# Environment:
#   SONIC_LAB         path to the sonic-lab checkout (required)
#   ALLIUM_LAB_NAME   lab directory name under SONIC_LAB (allium-lab)
#   LAB_SPINES        number of spines (2)
#   LAB_LEAVES        number of leaves (4)
#   LAB_HOSTS         hosts per leaf (1)
#   REDIS_FWD_PORT    TCP port for the Redis forwarder (conf: 6380)
#   COUNTER_POLL_MS   port counter poll interval in ms (1000)
#
# Ports resolve from allium-defaults.conf, overlaid by
# ~/.config/allium.conf; an environment value wins over both. See
# lab/allium-conf.sh.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

spines=${LAB_SPINES:-2}
leaves=${LAB_LEAVES:-4}
hosts=${LAB_HOSTS:-1}
fwd_port=$REDIS_FWD_PORT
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

# Run switch-init.sh in every switch container, ahead of the switch's
# own entrypoint. Docker Compose reads the override file automatically.
echo "Writing $lab_dir/docker-compose.override.yml"
(cd "$lab_dir" && docker compose -f docker-compose.yml config --format json) |
	INIT="$here/switch-init.sh" POLL="$poll_ms" PORT="$fwd_port" python3 -I -c '
import json, os, sys
services = {}
for name, svc in json.load(sys.stdin)["services"].items():
    if not svc.get("container_name", "").startswith("sonic-"):
        continue
    entry = svc["entrypoint"]
    # Clear a stale ready marker, start switch-init.sh in the
    # background, then exec the original entrypoint ("$@"). "$$" is
    # Compose escaping for a literal "$".
    wrapper = "rm -f /tmp/sonic-lab-ready; /allium/switch-init.sh & exec \"$$@\""
    services[name] = {
        "entrypoint": ["/bin/bash", "-c", wrapper, "allium-entry"] + entry,
        "volumes": [os.environ["INIT"] + ":/allium/switch-init.sh:ro"],
        "environment": {
            "COUNTER_POLL_MS": os.environ["POLL"],
            "REDIS_FWD_PORT": os.environ["PORT"],
        },
    }
json.dump({"services": services}, sys.stdout, indent=2)
print()
' >"$lab_dir/docker-compose.override.yml"

echo "Starting lab (this also applies host addressing and waits for switches)"
(cd "$lab_dir" && ./start.sh)

# switch-init.sh does the work; check that it has.
for sw in $(lab_switches); do
	c="sonic-$sw"
	echo "Waiting for $c: boot, counter polling and Redis forwarder"
	ok=
	for _ in $(seq 1 150); do
		if docker exec "$c" sh -c "test -f /tmp/sonic-lab-ready &&
			redis-cli -n 4 hget 'FLEX_COUNTER_TABLE|PORT' FLEX_COUNTER_STATUS | grep -qx enable &&
			ss -ltn | grep -q ':$fwd_port '" 2>/dev/null; then
			ok=1
			break
		fi
		sleep 2
	done
	if [ -z "$ok" ]; then
		echo "$c is not ready; see 'docker logs $c | grep allium-init'" >&2
		exit 1
	fi
done

echo
echo "Lab is up. Controller access (from a container on network $(lab_network)):"
for sw in $(lab_switches); do
	printf '  %-8s redis %s:%s\n' "$sw" "$(switch_mgmt_ip "$sw")" "$fwd_port"
done
echo "Webmesh API: http://localhost:$WEBMESH_HOST_PORT"
