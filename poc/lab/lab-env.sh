# shellcheck shell=bash
# Shared settings for the lab scripts. Sourced, not executed.

if [ -z "${SONIC_LAB:-}" ]; then
	echo "SONIC_LAB is not set: point it at a checkout of mestery/sonic-lab" >&2
	exit 1
fi
if [ ! -d "$SONIC_LAB/tgen" ]; then
	echo "SONIC_LAB=$SONIC_LAB does not look like a sonic-lab checkout (no tgen/)" >&2
	exit 1
fi
SONIC_LAB=$(cd "$SONIC_LAB" && pwd)
lab_name=${ALLIUM_LAB_NAME:-allium-lab}
lab_dir="$SONIC_LAB/$lab_name"

# lab_switches prints the switch names of the generated lab, one per line.
# Switch containers are named sonic-<switch>.
lab_switches() {
	(cd "$lab_dir" && docker compose config --format json) |
		python3 -I -c 'import json, sys
for s in json.load(sys.stdin)["services"].values():
    n = s.get("container_name", "")
    if n.startswith("sonic-"):
        print(n[len("sonic-"):])' | sort
}

# lab_network prints the Docker network the lab's management
# interfaces are on.
lab_network() {
	echo "${lab_name}_default"
}

# switch_mgmt_ip prints a switch's management IP. SONiC containers
# share the network namespace of their <switch>-linux container.
switch_mgmt_ip() {
	docker inspect -f "{{(index .NetworkSettings.Networks \"$(lab_network)\").IPAddress}}" "$1-linux"
}
