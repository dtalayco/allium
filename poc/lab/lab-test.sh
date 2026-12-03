#!/usr/bin/env bash
# Run the lab integration tests (TestLab*) against a running lab.
# They get the switch addresses, the lab's topology.yml and the
# webmesh API, which some tests use to flap Links. While they run,
# one host pings another, so that counters move.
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
pkgs="./internal/driver/sonic ./internal/discovery ./internal/intent ./internal/poller ./internal/telemetry"

cd "$here/.."
for pkg in $pkgs; do
	name=$(basename "$pkg")
	CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -o "$bin/$name.test" "$pkg"
done

# Traffic for the counter tests: pings from the first host to the
# last, both ways through the fabric, for as long as the tests run.
# The deadline stops them if this script is killed before it can.
hosts=$(awk '$1 ~ /^host/ && $2 ~ /^eth/ && $3 ~ /^[0-9.]+\// {print $1, $3}' "$lab_dir/addressing.txt")
traffic_from=$(echo "$hosts" | head -1 | cut -d' ' -f1)
traffic_to=$(echo "$hosts" | tail -1 | cut -d' ' -f1)
traffic_ip=$(echo "$hosts" | tail -1 | cut -d' ' -f2 | cut -d/ -f1)
traffic=
if [ -n "$traffic_from" ] && [ "$traffic_from" != "$traffic_to" ]; then
	stop_traffic() {
		docker exec "$traffic_from" sh -c 'kill $(cat /tmp/allium-traffic.pid) 2>/dev/null; rm -f /tmp/allium-traffic.pid' || true
	}
	trap stop_traffic EXIT
	docker exec -d "$traffic_from" sh -c \
		"echo \$\$ > /tmp/allium-traffic.pid; exec ping -q -i 0.01 -s 1400 -w 900 $traffic_ip"
	traffic="$traffic_from $traffic_to"
	echo "Traffic: $traffic_from -> $traffic_to ($traffic_ip)"
else
	echo "Traffic: none (the lab needs two hosts); counter tests will skip"
fi

status=0
for pkg in $pkgs; do
	name=$(basename "$pkg")
	echo "== $pkg"
	docker run --rm --network "$(lab_network)" \
		-e ALLIUM_LAB_SWITCHES="$switches" \
		-e ALLIUM_LAB_TOPOLOGY=/lab/topology.yml \
		-e ALLIUM_LAB_WEBMESH=http://webmesh:9090 \
		-e ALLIUM_LAB_TRAFFIC="$traffic" \
		-v "$lab_dir/topology.yml:/lab/topology.yml:ro" \
		-v "$bin:/tests:ro" -w "/src/$pkg" -v "$PWD:/src:ro" \
		"$image" "/tests/$name.test" -test.run '^TestLab' -test.v || status=1
done
exit $status
