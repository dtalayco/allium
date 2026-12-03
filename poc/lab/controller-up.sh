#!/usr/bin/env bash
# Run the controller against the running lab, with the lab's
# topology.yml as the Intended topology, and publish its API on the
# host at http://localhost:$ALLIUM_API_PORT (default 8080). Stop it
# with Ctrl-C.
#
# The switches are reachable only from the lab's Docker network, so
# this builds the controller for Linux and runs it in a container on
# that network. Bring the lab up first (make topo-up).
#
# Environment: as for topo-up.sh (SONIC_LAB, ALLIUM_LAB_NAME,
# REDIS_FWD_PORT), and ALLIUM_API_PORT. Extra arguments are passed to
# the controller, for example -poll 2s.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

api_port=${ALLIUM_API_PORT:-8080}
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
	--network "$(lab_network)" -p "127.0.0.1:$api_port:8080" \
	-v "$lab_dir/topology.yml:/lab/topology.yml:ro" \
	-v "$bin:/allium:ro" \
	"$image" /allium/allium -listen :8080 -topology /lab/topology.yml \
	-switches "$switches" "$@"
