#!/usr/bin/env bash
# The reachability matrix (issue #59) against the live lab: what
# actually routes when Virtual Networks exist on host-facing
# interfaces. The controller must be running (make controller-up):
# this drives the API the way an operator does — create, apply —
# readdresses the member hosts with vn-readdress.sh, and measures
# every cell of the ping matrix, recording what each ping returned
# instead of assuming it. A cell that fails is data for the note
# (doc/poc-notes/m4-vlan-matrix.md), never a stopped run.
#
# Two scenes, because the lab's leaves have exactly two host-facing
# ports and the cells need more than one VLAN at a time in some
# places:
#
#   scene A — two VLANs at once, one per leaf:
#     matred  on leaf1, gateway 10.1.100.1/24, members host1 host2
#     matblue on leaf2, gateway 10.2.100.1/24, members host3 host4
#     host5 (leaf3) and host7 (leaf4) keep the lab addressing: not
#     members, the routed tests. Cells: inside each VLAN both ways,
#     each gateway, routed member and gateway from another leaf, and
#     VLAN-to-VLAN across the fabric.
#
#   scene B — a one-member VLAN, so a host stays outside it:
#     matwhite on leaf1, gateway 10.1.200.1/24, member host1 only.
#     host2 keeps the lab addressing on leaf1's other port. Cells:
#     member-to-lab and lab-to-member on the same switch (the switch
#     routes between its connected subnets), the gateway, and the
#     routed member from another leaf.
#
# The hosts move with vn-readdress.sh (the pattern until #58 gives
# the controller the hosts); each scene records its own state file,
# so a scene's teardown restores exactly its hosts. The lab goes
# back no matter what: hosts out, networks deleted and applied, and
# the teardown verified — no VLAN keys in CONFIG_DB and the baseline
# ping answering. Every run starts from a pre-cleaned scene, so a
# failed previous run cannot poison the next one (the lab-test.sh
# pattern).
#
# What the API cannot express, the note records instead of forcing:
# a VLAN carries one gateway prefix and the intent keeps gateways
# inside 10.0.0.0/8, so an IPv6 VLAN interface does not exist in
# this model — the v6 cells are named, not pinged.
#
# Environment: as for topo-up.sh, plus ALLIUM_API_PORT for the API.
#
#   ./vn-matrix.sh --control
#       Adds one control cell to an address no route reaches
#       (10.9.99.1): the FAIL it records is the proof that a failing
#       cell is measured, not stubbed, and that the run goes on and
#       still restores. The note's fail-path section shows the run.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

control=0
for arg in "$@"; do
	case "$arg" in
	--control) control=1 ;;
	*) echo "unknown argument: $arg" >&2; exit 1 ;;
	esac
done

api_port=${ALLIUM_API_PORT:-8080}
base="http://127.0.0.1:$api_port/api/v1"
tmp=${TMPDIR:-/tmp}

fail() { echo "FAIL: $*" >&2; exit 1; }
say() { echo "== $*"; }

curl_json() { curl -sf "$base/$1"; }

# --- the lab's own state ------------------------------------------------

# verify_baseline checks the lab is the lab again, independent of the
# script's own reporting: no VLAN keys in CONFIG_DB on either scene
# leaf, and the baseline ping answering.
verify_baseline() {
	local ok=0 vlans
	for sw in leaf1 leaf2; do
		vlans=$(docker exec "sonic-$sw" sonic-db-cli CONFIG_DB keys "VLAN*" 2>/dev/null || true)
		[ -z "$vlans" ] || { echo "  $sw CONFIG_DB still holds: $vlans" >&2; ok=1; }
	done
	if docker exec host1 ping -c 2 -W 2 10.1.2.2 >/dev/null 2>&1; then
		echo "  baseline verified: no VLAN keys, host1 -> host2 answers"
	else
		echo "  the baseline ping host1 -> 10.1.2.2 did not answer" >&2
		ok=1
	fi
	return $ok
}

# pre_clean resets the scene leaves before the run: a failed previous
# run must not poison this one. The image's vlanmgrd jams on deletes
# of never-landed state, so the VLAN keys go first and the daemon
# restarts after (the lab-test.sh pattern).
pre_clean() {
	for sw in leaf1 leaf2; do
		docker exec "sonic-$sw" sh -c 'sonic-db-cli CONFIG_DB keys "VLAN*" | xargs -r sonic-db-cli CONFIG_DB del' >/dev/null 2>&1 || true
		docker exec "sonic-$sw" sh -c 'sonic-db-cli APPL_DB keys "VLAN*" | xargs -r sonic-db-cli APPL_DB del' >/dev/null 2>&1 || true
		docker exec "sonic-$sw" supervisorctl restart vlanmgrd >/dev/null 2>&1 || true
	done
	sleep 5
}

# --- the scene -----------------------------------------------------------

# scene_up <vn> <switch> <gateway> <state file> [members JSON]:
# create the network through the API, apply it, and move the hosts
# in. The members default to the leaf's host-facing ports (the one
# source of truth for who is wired where); scene B passes one port
# so a host stays outside the VLAN. Sets member_addrs (read from the
# hosts themselves).
scene_up() {
	local vn=$1 sw=$2 gw=$3 state=$4 members=${5:-}
	if [ -z "$members" ]; then
		members=$(curl_json "attachments" | python3 -c '
import json, sys
sw = sys.argv[1]
ms = [a["via"] for a in json.load(sys.stdin)["attachments"] if a["via"]["device"] == sw]
print(json.dumps(ms))' "$sw")
	fi
	[ "$members" != "[]" ] || fail "no host-facing ports on $sw"
	# A leftover from a failed run: remove it so the create is a
	# create and not a 409.
	if curl -sf "$base/virtual-networks/$vn" >/dev/null 2>&1; then
		say "removing the leftover $vn"
		curl -sf -X DELETE "$base/virtual-networks/$vn" >/dev/null
		curl -sf -X POST "$base/virtual-networks/$vn/apply" >/dev/null
	fi
	say "create $vn on $sw (gateway $gw, VLAN allocated)"
	curl -sf -X POST "$base/virtual-networks" \
		-H "content-type: application/json" \
		-d "{\"name\":\"$vn\",\"device\":\"$sw\",\"members\":$members,\"gateway\":\"$gw\",\"vlan_id\":0}" >/dev/null ||
		fail "create $vn refused"
	say "apply $vn (paced, one second per step)"
	curl -sf -X POST "$base/virtual-networks/$vn/apply" |
		python3 -c '
import json, sys
d = json.load(sys.stdin)
bad = [r for r in d["results"] if not r["ok"]]
if bad:
    sys.exit("steps failed: " + str([(r["step"]["kind"], r.get("error")) for r in bad]))
print("  status:", d.get("status"), "-", len(d["results"]), "steps ok")' ||
		fail "apply $vn did not land whole"
	say "readdress the member hosts of $vn"
	# Only the members' ports move: scene B's VLAN has one member on
	# a two-host leaf, and the other host stays on the lab addressing.
	local ports
	ports=$(python3 -c 'import json,sys
for m in json.loads(sys.argv[1]):
    print(m["name"])' "$members")
	# shellcheck disable=SC2086  # the port list is words by design
	"$here/vn-readdress.sh" in "$gw" "$sw" "$state" $ports
	member_addrs=()
	local h a
	while read -r h; do
		[ -n "$h" ] || continue
		a=$(docker exec "$h" ip -4 -o addr show dev eth1 | awk "{print \$4}" | cut -d/ -f1)
		member_addrs+=("$a")
		say "  $h eth1 $a"
	done <"$state"
	[ "${#member_addrs[@]}" -ge 1 ] || fail "no member hosts for $vn"
}

# scene_down <vn> <state file>: hosts out, the network deleted and
# applied. Cleanup runs even when a cell fails.
scene_down() {
	local vn=$1 state=$2
	"$here/vn-readdress.sh" out "$state" || echo "WARN: restore hosts of $vn failed" >&2
	if curl -sf "$base/virtual-networks/$vn" >/dev/null 2>&1; then
		curl -sf -X DELETE "$base/virtual-networks/$vn" >/dev/null || true
		curl -sf -X POST "$base/virtual-networks/$vn/apply" >/dev/null || true
	fi
}

cleanup_all() {
	scene_down matred "$tmp/allium-vn-matrix.red.hosts"
	scene_down matblue "$tmp/allium-vn-matrix.blue.hosts"
	scene_down matwhite "$tmp/allium-vn-matrix.white.hosts"
	# The teardown's promise is the run's exit code: the lab is the
	# lab again, verified independent of the script's own reporting.
	verify_baseline || { echo "WARN: the baseline did not verify — see the recovery steps in the README" >&2; return 1; }
}
trap 'cleanup_all || true' EXIT

# --- the measurement -----------------------------------------------------

# ping_cell <from> <to>: five packets once, and if none answer, one
# retry after the ARP and the bridge settle. Prints the loss
# percentage the last attempt returned; the exit status says whether
# anything answered at all.
ping_cell() {
	local from=$1 to=$2 attempt out loss
	for attempt in 1 2; do
		if out=$(docker exec "$from" ping -c 5 -W 2 "$to" 2>&1); then
			loss=$(echo "$out" | sed -n 's/.*\([0-9]\+\)% packet loss.*/\1/p')
			echo "${loss:-0}"
			return 0
		fi
		if [ "$attempt" = 1 ]; then
			sleep 3
			continue
		fi
		loss=$(echo "$out" | sed -n 's/.*\([0-9]\+\)% packet loss.*/\1/p')
		echo "${loss:-100}"
		return 1
	done
}

measured=0
failures=0

# cell <label> <from> <to> — one row of the matrix, measured and
# printed. A failure is recorded and the run goes on: the note
# explains every row.
cell() {
	local label=$1 from=$2 to=$3 loss status
	if loss=$(ping_cell "$from" "$to"); then
		status=pass
	else
		status=fail
		failures=$((failures + 1))
	fi
	measured=$((measured + 1))
	printf '  %-20s %-8s %-16s %-6s %s%%\n' "$label" "$from" "$to" "$status" "$loss"
}

header() { printf '  %-20s %-8s %-16s %-6s %s\n' CELL FROM TO RESULT LOSS; }

# keeps_lab_addressing <host>: the host never joined a VLAN, so its
# interface still holds the lab's addressing for it.
keeps_lab_addressing() {
	local h=$1 lab live
	lab=$(awk -v h="$h" '$1 == h && $2 == "eth1" && $3 ~ /^[0-9.]+\// {print $3; exit}' "$lab_dir/addressing.txt" | cut -d/ -f1)
	live=$(docker exec "$h" ip -4 -o addr show dev eth1 | awk "{print \$4}" | cut -d/ -f1)
	[ "$lab" = "$live" ] || fail "$h is on $live, the lab addressing says $lab"
	say "$h keeps its lab addressing ($lab): not a member"
}

# --- the run -------------------------------------------------------------

say "controller on :$api_port"
curl_json "virtual-networks" >/dev/null || fail "controller not reachable (make controller-up)"

say "pre-cleaning leaf1 and leaf2's VLAN state"
pre_clean

say "scene A: two VLANs at once, one per leaf"
scene_up matred leaf1 10.1.100.1/24 "$tmp/allium-vn-matrix.red.hosts"
red1=${member_addrs[0]}
red2=${member_addrs[1]}
scene_up matblue leaf2 10.2.100.1/24 "$tmp/allium-vn-matrix.blue.hosts"
blue1=${member_addrs[0]}
blue2=${member_addrs[1]}

say "the matrix, scene A"
header
cell inside-red-fwd host1 "$red2"
cell inside-red-rev host2 "$red1"
cell inside-blue-fwd host3 "$blue2"
cell inside-blue-rev host4 "$blue1"
cell to-gw-red host1 10.1.100.1
cell to-gw-blue host3 10.2.100.1
cell routed-member-red host5 "$red2"
cell routed-member-blue host7 "$blue2"
cell routed-gw-red host5 10.1.100.1
cell routed-gw-blue host7 10.2.100.1
cell vlan-to-vlan host1 "$blue2"
keeps_lab_addressing host5
keeps_lab_addressing host7

say "scene A down before scene B (leaf1's ports serve one scene)"
scene_down matred "$tmp/allium-vn-matrix.red.hosts"
scene_down matblue "$tmp/allium-vn-matrix.blue.hosts"

# Scene B needs leaf1's second port back on the lab addressing
# before it creates its one-member VLAN: matred's teardown restored
# it, and the create takes only Ethernet8 this time so host2 stays
# outside the VLAN on leaf1's own switch.
say "scene B: a one-member VLAN, host2 stays outside it"
scene_up matwhite leaf1 10.1.200.1/24 "$tmp/allium-vn-matrix.white.hosts" \
	'[{"device":"leaf1","name":"Ethernet8"}]'
white1=${member_addrs[0]}
keeps_lab_addressing host2

say "the matrix, scene B"
header
cell same-sw-to-lab host1 10.1.2.2
cell same-sw-lab-to-member host2 "$white1"
cell to-gw-white host1 10.1.200.1
cell routed-member-white host5 "$white1"

if [ "$control" = 1 ]; then
	# The fail-path proof: 10.9.99.1 is no route's destination, so
	# this cell must record FAIL — and the run must go on, restore,
	# and verify the baseline exactly as a passing run does.
	say "the control cell: an address nothing routes to"
	cell control-no-route host5 10.9.99.1
fi

say "$measured cells measured, $failures failed — a failure is data for the note, not a stopped run"

status=0
cleanup_all || status=1

if [ "$status" != 0 ]; then
	say "FAIL: the run could not verify the lab back at baseline"
	exit 1
fi

if [ "$failures" = 0 ]; then
	say "PASS: the matrix ran, every cell answered, and the lab is verified at baseline"
else
	say "MEASURED: the matrix ran; $failures cell(s) did not answer — the note records why"
fi
