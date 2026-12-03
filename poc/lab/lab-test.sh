#!/usr/bin/env bash
# Run the lab integration tests (TestLab*) against a running lab.
# They get the switch addresses, the lab's topology.yml and the
# webmesh API, which some tests use to flap Links.
#
# The switches are reachable only from the lab's Docker network, so
# this builds the test binaries for Linux and runs them in a
# container on that network. Bring the lab up first (make topo-up).
#
# Environment: as for topo-up.sh (SONIC_LAB, ALLIUM_LAB_NAME,
# REDIS_FWD_PORT).
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

image=alpine:3.22

switches=$(lab_switch_spec)
echo "Switches: $switches"
arch=$(docker_arch)

# Under poc/ rather than $TMPDIR: Colima shares only the home
# directory with its VM.
bin="$here/../bin/lab-test"
rm -rf "$bin"
mkdir -p "$bin"

# Packages with lab tests. Add a package here when it gains one.
pkgs="./internal/driver/sonic ./internal/discovery ./internal/intent ./internal/poller"

cd "$here/.."
for pkg in $pkgs; do
	name=$(basename "$pkg")
	CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -o "$bin/$name.test" "$pkg"
done

status=0
for pkg in $pkgs; do
	name=$(basename "$pkg")
	echo "== $pkg"
	docker run --rm --network "$(lab_network)" \
		-e ALLIUM_LAB_SWITCHES="$switches" \
		-e ALLIUM_LAB_TOPOLOGY=/lab/topology.yml \
		-e ALLIUM_LAB_WEBMESH=http://webmesh:9090 \
		-v "$lab_dir/topology.yml:/lab/topology.yml:ro" \
		-v "$bin:/tests:ro" -w "/src/$pkg" -v "$PWD:/src:ro" \
		"$image" "/tests/$name.test" -test.run '^TestLab' -test.v || status=1
done
exit $status
