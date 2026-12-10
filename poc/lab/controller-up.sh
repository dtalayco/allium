#!/usr/bin/env bash
# Run the controller against the running lab, with the lab's
# topology.yml as the Intended topology, and publish its API and UI
# on the host at http://localhost:$ALLIUM_PORT (default 48080). Stop
# it with Ctrl-C.
#
# The switches are reachable only from the lab's Docker network, so
# this builds the controller for Linux and runs it in a container on
# that network. Bring the lab up first (make topo-up).
#
# Environment: as for topo-up.sh (SONIC_LAB, ALLIUM_LAB_NAME). The
# controller's ports come from the conf (ALLIUM_PORT,
# ALLIUM_CONTAINER_PORT); the environment wins. Extra arguments are
# passed to the controller, for example -poll 2s.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

api_port=$ALLIUM_PORT
container_port=$ALLIUM_CONTAINER_PORT
image=alpine:3.22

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

echo "API: http://localhost:$api_port/api/v1/"
exec docker run --rm --init --name allium-controller \
	--network "$(lab_network)" -p "127.0.0.1:$api_port:$container_port" \
	-v "$lab_dir/topology.yml:/lab/topology.yml:ro" \
	-v "$bin:/allium:ro" \
	"$image" /allium/allium -listen ":$container_port" -topology /lab/topology.yml \
	-switches "$switches" "$@"
