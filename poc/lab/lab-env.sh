# shellcheck shell=bash
# Shared settings for the lab scripts. Sourced, not executed.

# Ports resolve from the config files (allium-defaults.conf, overlaid
# by ~/.config/allium.conf); the environment wins. See allium-conf.sh.
# shellcheck source=allium-conf.sh
. "$(dirname "${BASH_SOURCE[0]}")/allium-conf.sh"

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

# lab_switch_spec prints "leaf1=<ip>:<port> leaf2=..." for every
# switch, with each switch's Redis forwarder port, or fails if a
# switch is not running.
lab_switch_spec() {
	local fwd_port=$REDIS_FWD_PORT spec= sw ip
	for sw in $(lab_switches); do
		ip=$(switch_mgmt_ip "$sw" 2>/dev/null) || true
		if [ -z "$ip" ]; then
			echo "Switch $sw is not running; run 'make topo-up' first" >&2
			return 1
		fi
		spec="$spec $sw=$ip:$fwd_port"
	done
	echo "${spec# }"
}

# docker_arch prints Docker's architecture as GOARCH.
docker_arch() {
	case $(docker info -f '{{.Architecture}}') in
	aarch64 | arm64) echo arm64 ;;
	x86_64 | amd64) echo amd64 ;;
	*)
		echo "Unsupported Docker architecture" >&2
		return 1
		;;
	esac
}
