#!/usr/bin/env bash
# Run the controller against the running lab, with the lab's
# topology.yml as the Intended topology, and publish its API and UI
# on the host at http://localhost:$ALLIUM_PORT (default 48080). The
# controller runs in the background: its output goes to
# $ALLIUM_LOG_FILE (default /tmp/allium.log). Stop it with
# 'make lab-down'.
#
# The switches are reachable only from the lab's Docker network, so
# this builds the controller for Linux and runs it in a container on
# that network. Bring the lab up first (make topo-up; make lab-up
# runs both).
#
# Environment: as for topo-up.sh (SONIC_LAB, ALLIUM_LAB_NAME). The
# controller's ports and log file come from the conf (ALLIUM_PORT,
# ALLIUM_CONTAINER_PORT, ALLIUM_LOG_FILE); the environment wins.
# Extra arguments are passed to the controller, for example -poll 2s.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

api_port=$ALLIUM_PORT
container_port=$ALLIUM_CONTAINER_PORT
log_file=$ALLIUM_LOG_FILE
image=alpine:3.22

if docker ps -q -f name=allium-controller | grep -q .; then
	echo "A controller container is already running." >&2
	echo "Stop it first: make lab-down (or docker stop allium-controller)." >&2
	exit 1
fi

switches=$(lab_switch_spec)
echo "Switches: $switches"
arch=$(docker_arch)

# Under poc/ rather than $TMPDIR: Colima shares only the home
# directory with its VM.
bin="$here/../bin/controller"
mkdir -p "$bin"
cd "$here/.."
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build \
	-ldflags "-X main.version=$(git describe --tags --always --dirty 2>/dev/null || echo dev)" \
	-o "$bin/allium" ./cmd/allium

echo "API and UI: http://localhost:$api_port/"
nohup docker run --rm --init --name allium-controller \
	--network "$(lab_network)" -p "127.0.0.1:$api_port:$container_port" \
	-v "$lab_dir/topology.yml:/lab/topology.yml:ro" \
	-v "$bin:/allium:ro" \
	"$image" /allium/allium -listen ":$container_port" -topology /lab/topology.yml \
	-switches "$switches" "$@" >"$log_file" 2>&1 &

# A controller that dies at startup would otherwise be silent: its
# output lands in a log file nobody is watching. Check it is still up.
sleep 2
if ! docker ps -q -f name=allium-controller | grep -q .; then
	echo "The controller exited at startup. The log's last lines:" >&2
	tail -n 10 "$log_file" >&2
	exit 1
fi

echo "Controller running in the background."
echo "Log: $log_file (follow it with: tail -f $log_file)"
echo "Stop it with: make lab-down"
