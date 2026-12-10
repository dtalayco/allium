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
# The script is tied to this lab's shape: four leaves, two hosts
# per leaf, the addressing in the lab's addressing.txt. It counts
# the host-facing ports each scene leaf needs before it touches the
# lab, and says so when a leaf does not have them (review round 1
# F10, round 2 F12).
#
# Three scenes, because the lab's leaves have exactly two
# host-facing ports and the cells need more than one VLAN at a time
# in some places:
#
#   scene A — two VLANs at once, one per leaf:
#     matred  on leaf1, gateway 10.1.100.1/24, members host1 host2
#     matblue on leaf2, gateway 10.2.100.1/24, members host3 host4
#     host5 (leaf3) and host7 (leaf4) keep the lab addressing: not
#     members, the routed tests. Cells: inside each VLAN both ways,
#     each gateway, routed member and gateway from another leaf,
#     VLAN-to-VLAN across the fabric, one routed v6 cell between the
#     two lab-addressed hosts (the v6 pool the fabric also
#     advertises; a VLAN's own v6 does not exist in this model — the
#     note says why), and one member-over-v6 cell that records what
#     the flush costs a member: it leaves the move with no v6 at all
#     (review round 2, F3).
#
#   scene B — a one-member VLAN, so a host stays outside it:
#     matwhite on leaf1, gateway 10.1.200.1/24, member host1 only.
#     host2 keeps the lab addressing on leaf1's other port. Cells:
#     member-to-lab and lab-to-member on the same switch (the switch
#     routes between its connected subnets), the gateway, and the
#     routed member from another leaf.
#
#   scene C — two one-member VLANs on one switch, the same-switch
#     VLAN-to-VLAN cell (review round 1, F1):
#     matpink on leaf1 Ethernet8 (gateway 10.1.100.1/24, host1) and
#     matgreen on leaf1 Ethernet12 (gateway 10.1.150.1/24, host2).
#     The cell measures what keeps two VLANs apart on one switch:
#     the leaf routes between them, so the VLANs are L2 domains,
#     not isolation walls — the note characterizes it.
#
# Every scene also captures the evidence the note's claims rest on
# (review round 1, F2): the route tables for the scene's subnets —
# v4 and, when named, the v6 pool — on every leaf, the routing
# protocol's view of each, and the ARP behind the answered cells,
# including the members' own neighbor tables (review round 2, F6).
# The dumps go to $MATRIX_EVIDENCE, or with --record to
# doc/poc-notes/matrix-evidence/ beside a tee'd run log; an ordinary
# run writes a scratch directory, so it never rewrites a committed
# file (review round 2, F5). The note ties each paragraph to them.
#
# The hosts move with vn-readdress.sh — the pattern until #58 gives
# the controller the hosts — and each scene records its own state
# file. The teardown is the run's promise and its exit code: hosts
# out (a failed restore counts), networks deleted and applied, and
# the lab verified back at baseline — no VLAN keys, every scene
# host's eth1 back on the lab addressing's global v4 and v6 with
# its pool route, the baseline ping answering. A failing cell does
# not change the exit code; an unverified baseline does (review
# round 1, F3).
#
#   ./vn-matrix.sh --control
#       Adds one control cell to an address no route reaches
#       (10.9.99.1): the FAIL it records is the proof that a failing
#       cell is measured, not stubbed, and that the run goes on and
#       still restores.
#
# Environment: as for topo-up.sh. The controller's port comes from the
# conf (ALLIUM_PORT); the environment wins. Plus MATRIX_EVIDENCE for
# the dumps' directory.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

control=0
record=0
for arg in "$@"; do
	case "$arg" in
	--control) control=1 ;;
	--record) record=1 ;;
	*) echo "unknown argument: $arg" >&2; exit 1 ;;
	esac
done

api_port=$ALLIUM_PORT
base="http://127.0.0.1:$api_port/api/v1"
tmp=${TMPDIR:-/tmp}
# The evidence lands in a scratch directory by default, so an
# ordinary run never rewrites a committed file (review round 2, F5).
# --record points it at the tree, and the run log is tee'd beside the
# dumps with the same timestamp:
#   ./lab/vn-matrix.sh --record 2>&1 | tee doc/poc-notes/matrix-evidence/run.txt
if [ -n "${MATRIX_EVIDENCE:-}" ]; then
	evidence=$MATRIX_EVIDENCE
elif [ "$record" = 1 ]; then
	evidence=$here/../../doc/poc-notes/matrix-evidence
else
	evidence=$tmp/allium-vn-matrix.evidence
fi

# The hosts whose addressing the baseline check compares with the
# lab's file: every host any scene moves.
scene_hosts="host1 host2 host3 host4"

fail() { echo "FAIL: $*" >&2; exit 1; }
say() { echo "== $*"; }

curl_json() { curl -sf "$base/$1"; }

# controller-up returns as soon as the container is up, so the API
# may still be starting: wait for it to answer, then say so plainly.
for _ in $(seq 1 30); do
	curl -sf "$base/links" >/dev/null 2>&1 && break
	sleep 1
done
if ! curl -sf "$base/links" >/dev/null 2>&1; then
	fail "the controller's API at $base does not answer; run 'make lab-up' first"
fi

# --- the lab's own state ------------------------------------------------

# verify_baseline checks the lab is the lab again, independent of the
# script's own reporting: no VLAN keys in CONFIG_DB on either scene
# leaf, every scene host's eth1 back on the lab addressing's global
# v4 and v6 with its pool route, and the baseline ping answering.
# The "verified" line prints only when all of it holds (review round
# 1, F3, F7).
verify_baseline() {
	local ok=0 sw vlans h line want got route
	for sw in leaf1 leaf2; do
		vlans=$(docker exec "sonic-$sw" sonic-db-cli CONFIG_DB keys "VLAN*" 2>/dev/null || true)
		if [ -n "$vlans" ]; then
			echo "  $sw CONFIG_DB still holds: $vlans" >&2
			ok=1
		fi
	done
	for h in $scene_hosts; do
		while read -r _ _ waddr gw; do
			[ -n "$waddr" ] || continue
			want=${waddr%%/*}
			case "$waddr" in
			*:*)
				got=$(docker exec "$h" ip -6 -o addr show dev eth1 2>/dev/null | awk "{print \$4}" | cut -d/ -f1)
				;;
			*)
				got=$(docker exec "$h" ip -4 -o addr show dev eth1 2>/dev/null | awk "{print \$4}" | cut -d/ -f1)
				# The v4 pool route belongs to the baseline too: the
				# address without its route is not usable.
				route=$(docker exec "$h" ip -4 route show 10.0.0.0/8 2>/dev/null || true)
				case "$route" in
				*"via $gw"*) ;;
				*)
					echo "  $h eth1 lost the pool route via $gw (has: ${route:-none})" >&2
					ok=1
					;;
				esac
				;;
			esac
			if [ "$got" != "$want" ]; then
				echo "  $h eth1 holds ${got:-nothing}, the lab addressing says $want" >&2
				ok=1
			fi
		done < <(awk -v h="$h" '$1 == h && $2 == "eth1"' "$lab_dir/addressing.txt")
	done
	if docker exec host1 ping -c 2 -W 2 10.1.2.2 >/dev/null 2>&1; then
		if [ "$ok" = 0 ]; then
			echo "  baseline verified: no VLAN keys, hosts on the lab addressing, ping answers"
		else
			echo "  the ping answers, but the checks above failed" >&2
		fi
	else
		echo "  the baseline ping host1 -> 10.1.2.2 did not answer" >&2
		ok=1
	fi
	return $ok
}

# remove_leftovers removes the scene's networks through the
# controller first, checking each result (review round 1, F8): a raw
# key wipe behind the controller's back plans removals for state that
# is already gone, and it would wipe any network an operator made.
remove_leftovers() {
	local vn
	for vn in matred matblue matwhite matpink matgreen; do
		if curl -sf "$base/virtual-networks/$vn" >/dev/null 2>&1; then
			say "removing the leftover $vn through the controller"
			curl -sf -X DELETE "$base/virtual-networks/$vn" >/dev/null || { echo "WARN: deleting $vn failed" >&2; continue; }
			curl -sf -X POST "$base/virtual-networks/$vn/apply" >/dev/null || { echo "WARN: applying $vn's delete failed" >&2; continue; }
		fi
	done
}

# refuse_foreign stops the raw wipe when the controller holds a
# network on a scene leaf that the scene does not own (review round
# 2, F2): wiping those keys behind the controller's back would
# destroy state the controller owns and leave it showing a network
# that is not there. The run refuses instead.
refuse_foreign() {
	local foreign
	foreign=$(curl_json "virtual-networks" | python3 -c '
import json, sys
scene = {"matred", "matblue", "matwhite", "matpink", "matgreen"}
names = [e["virtual_network"]["name"]
         for e in json.load(sys.stdin)["virtual_networks"]
         if e["virtual_network"]["device"] in ("leaf1", "leaf2")
         and e["virtual_network"]["name"] not in scene]
print(",".join(names))')
	[ -z "$foreign" ] || fail "the controller holds $foreign on a scene leaf and the scene does not own it; the raw wipe would destroy state the controller owns — remove them first, or run on a leaf the controller does not manage"
}

# pre_clean is the fallback, and it says what it did (F8): after the
# controller has removed what it knows, any VLAN keys still standing
# are state no record knows — a crashed run's — and they go, with
# the keys printed. A network the controller owns on a scene leaf
# refuses the run outright (round 2, F2). The image's vlanmgrd jams
# on deletes of never-landed state, so the daemon restarts after (the
# lab-test.sh pattern).
pre_clean() {
	remove_leftovers
	refuse_foreign
	local sw keys
	for sw in leaf1 leaf2; do
		keys=$(docker exec "sonic-$sw" sonic-db-cli CONFIG_DB keys "VLAN*" 2>/dev/null || true)
		if [ -n "$keys" ]; then
			echo "  orphan VLAN state on $sw no record knows: $keys"
			docker exec "sonic-$sw" sh -c 'sonic-db-cli CONFIG_DB keys "VLAN*" | xargs -r sonic-db-cli CONFIG_DB del' >/dev/null 2>&1 || true
			docker exec "sonic-$sw" sh -c 'sonic-db-cli APPL_DB keys "VLAN*" | xargs -r sonic-db-cli APPL_DB del' >/dev/null 2>&1 || true
			docker exec "sonic-$sw" supervisorctl restart vlanmgrd >/dev/null 2>&1 || true
		fi
	done
	sleep 5
}

# --- the scene -----------------------------------------------------------

# scene_up <vn> <switch> <gateway> <state file> [members JSON] [want]:
# create the network through the API, apply it, and move the hosts
# in. The members default to the leaf's host-facing ports; scenes B
# and C pass one port each. Sets member_addrs. Fails clearly when
# the leaf does not have the ports the scene wants (F10).
scene_up() {
	local vn=$1 sw=$2 gw=$3 state=$4 members=${5:-} want=${6:-1}
	if [ -z "$members" ]; then
		members=$(curl_json "attachments" | python3 -c '
import json, sys
sw = sys.argv[1]
ms = [a["via"] for a in json.load(sys.stdin)["attachments"] if a["via"]["device"] == sw]
print(json.dumps(ms))' "$sw")
	fi
	[ "$members" != "[]" ] || fail "no host-facing ports on $sw"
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
	[ "${#member_addrs[@]}" -ge "$want" ] ||
		fail "$vn moved ${#member_addrs[@]} hosts, the scene wants $want — this lab's shape?"
}

# scene_down <vn> <state file>: hosts out, the network deleted and
# applied. A failed restore is reported and counted: the baseline
# check would catch it, and the exit code carries it (F3).
scene_down() {
	local vn=$1 state=$2 rc=0
	if ! "$here/vn-readdress.sh" out "$state"; then
		echo "WARN: restore hosts of $vn failed" >&2
		rc=1
	fi
	if curl -sf "$base/virtual-networks/$vn" >/dev/null 2>&1; then
		curl -sf -X DELETE "$base/virtual-networks/$vn" >/dev/null || rc=1
		curl -sf -X POST "$base/virtual-networks/$vn/apply" >/dev/null || rc=1
	fi
	return $rc
}

down_failures=0

cleanup_all() {
	local rc=0
	scene_down matred "$tmp/allium-vn-matrix.red.hosts" || rc=1
	scene_down matblue "$tmp/allium-vn-matrix.blue.hosts" || rc=1
	scene_down matwhite "$tmp/allium-vn-matrix.white.hosts" || rc=1
	scene_down matpink "$tmp/allium-vn-matrix.pink.hosts" || rc=1
	scene_down matgreen "$tmp/allium-vn-matrix.green.hosts" || rc=1
	down_failures=$rc
	verify_baseline || rc=1
	return $rc
}
# The trap is the safety net for an abort mid-run; the happy path
# runs the cleanup itself and takes its verdict (F9: teardown runs
# once, and the trap does not re-run it or disagree with the exit).
trap 'cleanup_all || true' EXIT

# --- the evidence --------------------------------------------------------

# dump <label> <cmd...>: one command and its output, in the evidence
# file, so every claim in the note has a line to point at (F2).
dump() {
	local label=$1
	shift
	{
		echo "== $label"
		echo "\$ $*"
		"$@" 2>&1 || echo "(the command failed: $?)"
		echo
	} >>"$evidence_file"
}

# capture_evidence <subnets>: the route tables for the scene's
# subnets — v4 and, when a subnet holds a colon, the v6 commands —
# on every leaf (the owner's and the remote ones: the advertisement
# is the remote leaf's view), the routing protocol's view of each,
# and the ARP behind the answered cells. The members' own neighbor
# tables are the on-link evidence inside a VLAN: a member that
# resolved a member address to a member MAC bridged, with no router
# (review round 2, F6 — the leaf's NEIGH_TABLE is the switch's L3
# view of the members, and is labeled so). Called per scene after
# its cells; the run truncates the file once, so the scenes
# accumulate in one evidence dump (review round 1, F2).
capture_evidence() {
	local subnets="$1" sw subnet
	for sw in leaf1 leaf2 leaf3 leaf4; do
		for subnet in $subnets; do
			dump "$sw APPL_DB route keys for $subnet" docker exec "sonic-$sw" sh -c "sonic-db-cli APPL_DB keys 'ROUTE_TABLE:$subnet*' | head -5"
			if [[ $subnet == *:* ]]; then
				dump "$sw route for $subnet (vtysh ipv6)" docker exec "sonic-$sw" vtysh -c "show ipv6 route $subnet"
				dump "$sw BGP for $subnet" docker exec "sonic-$sw" vtysh -c "show bgp ipv6 $subnet"
			else
				dump "$sw route for $subnet (vtysh)" docker exec "sonic-$sw" vtysh -c "show ip route $subnet"
				dump "$sw BGP for $subnet" docker exec "sonic-$sw" vtysh -c "show ip bgp $subnet"
			fi
		done
	done
	dump "host5 neighbors (the ARP behind the routed cells)" docker exec host5 ip neigh
	dump "host1 neighbors (on-link: a member resolved to a member MAC)" docker exec host1 ip neigh
	dump "host2 neighbors (on-link, the other direction)" docker exec host2 ip neigh
	dump "leaf1 VLAN neighbors (NEIGH_TABLE: the switch's L3 view of the members)" docker exec sonic-leaf1 sh -c 'sonic-db-cli APPL_DB keys "NEIGH_TABLE:Vlan*"'
	say "evidence appended to $evidence_file"
}

# --- the measurement -----------------------------------------------------

# ping_cell <from> <to>: five packets, and when the first attempt's
# output cannot be parsed, one retry three seconds later. A measured
# loss is never retried into a different verdict: 100% stays 100%
# (review round 2, F13). Sets PING_LOSS (the measured percentage,
# empty when the output could not be parsed) and PING_RETRY (the
# attempt that produced it). No default stands in for a measurement
# (review round 1, F5): an unparsed output is unparsed, and the cell
# says so.
PING_LOSS=""
PING_RETRY=1
ping_cell() {
	local from=$1 to=$2 attempt out
	for attempt in 1 2; do
		out=$(docker exec "$from" ping -c 5 -W 2 "$to" 2>&1) || true
		PING_LOSS=$(printf '%s\n' "$out" | grep -Eo '[0-9.]+% packet loss' | head -1 | grep -Eo '^[0-9.]+') || PING_LOSS=""
		PING_RETRY=$attempt
		[ -n "$PING_LOSS" ] && return 0
		[ "$attempt" = 1 ] && sleep 3
	done
	return 1
}

measured=0
unanswered=0

# cell <label> <from> <to> — one row of the matrix, measured and
# printed. The verdict comes from the measured loss, never from the
# ping's exit status (which says only that something answered): 0%
# passes, 100% fails, anything between is partial, and an output
# that cannot be parsed is unparsed. The "(retry)" mark says the
# first attempt's output could not be read and a second was tried
# (review round 2, F13) — not that the cell recovered; a measured
# loss is never retried.
cell() {
	local label=$1 from=$2 to=$3 loss status note=""
	if ping_cell "$from" "$to"; then
		loss=$PING_LOSS
		[ "$PING_RETRY" = 2 ] && note=" (retry)"
		case "$loss" in
		0) status=pass ;;
		100) status=fail ;;
		*) status=partial ;;
		esac
	else
		status=unparsed
		loss="?"
	fi
	measured=$((measured + 1))
	[ "$status" = pass ] || unanswered=$((unanswered + 1))
	printf '  %-22s %-8s %-16s %-8s %s%%%s\n' "$label" "$from" "$to" "$status" "$loss" "$note"
}

header() { printf '  %-22s %-8s %-16s %-8s %s\n' CELL FROM TO RESULT LOSS; }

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

say "the lab's shape: the host-facing ports each scene leaf needs"
for sw in leaf1 leaf2; do
	n=$(curl_json "attachments" | python3 -c '
import json, sys
sw = sys.argv[1]
print(sum(1 for a in json.load(sys.stdin)["attachments"] if a["via"]["device"] == sw))' "$sw")
	[ "$n" -ge 2 ] || fail "$sw has $n host-facing ports, the scenes want 2 — this script is tied to the allium-lab shape"
	say "  $sw: $n host-facing ports"
done

say "pre-cleaning: leftovers through the controller, orphans printed"
pre_clean

mkdir -p "$evidence"
evidence_file=$evidence/dumps.txt
{
	echo "# evidence captured $(date -u +%Y-%m-%dT%H:%M:%SZ) by vn-matrix.sh"
	if [ "$record" = 1 ]; then
		echo "# record run: the run log was tee'd to $evidence/run.txt — same run, same timestamp"
	fi
	echo
} >"$evidence_file"

say "scene A: two VLANs at once, one per leaf"
scene_up matred leaf1 10.1.100.1/24 "$tmp/allium-vn-matrix.red.hosts" "" 2
red1=${member_addrs[0]}
red2=${member_addrs[1]}
scene_up matblue leaf2 10.2.100.1/24 "$tmp/allium-vn-matrix.blue.hosts" "" 2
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
# The v6 cell that exists: both hosts keep the lab addressing, and
# the fabric advertises the v6 pool the same way it advertises v4.
cell routed-v6-lab host5 fd00:0:4:1::2
# The v6 a member does not have: the flush that moves a host in takes
# its v6 with it (review round 2, F3), so this cell records what the
# POC mechanism costs a member — data for #58, never a stopped run.
cell member-no-v6 host1 fd00:0:4:1::2
keeps_lab_addressing host5
keeps_lab_addressing host7
capture_evidence "10.1.100.0/24 10.2.100.0/24 fd00:0:4:1::/64"

say "scene A down before scene B (leaf1's ports serve one scene)"
scene_down matred "$tmp/allium-vn-matrix.red.hosts" || down_failures=1
scene_down matblue "$tmp/allium-vn-matrix.blue.hosts" || down_failures=1

say "scene B: a one-member VLAN, host2 stays outside it"
scene_up matwhite leaf1 10.1.200.1/24 "$tmp/allium-vn-matrix.white.hosts" \
	'[{"device":"leaf1","name":"Ethernet8"}]' 1
white1=${member_addrs[0]}
keeps_lab_addressing host2

say "the matrix, scene B"
header
cell same-sw-to-lab host1 10.1.2.2
cell same-sw-lab-to-member host2 "$white1"
cell to-gw-white host1 10.1.200.1
cell routed-member-white host5 "$white1"
capture_evidence "10.1.200.0/24 10.1.2.0/24"

say "scene B down before scene C"
scene_down matwhite "$tmp/allium-vn-matrix.white.hosts" || down_failures=1

say "scene C: two one-member VLANs on one switch"
scene_up matpink leaf1 10.1.100.1/24 "$tmp/allium-vn-matrix.pink.hosts" \
	'[{"device":"leaf1","name":"Ethernet8"}]' 1
pink1=${member_addrs[0]}
scene_up matgreen leaf1 10.1.150.1/24 "$tmp/allium-vn-matrix.green.hosts" \
	'[{"device":"leaf1","name":"Ethernet12"}]' 1
green1=${member_addrs[0]}

say "the matrix, scene C"
header
cell vlan2vlan-same-sw host1 "$green1"
cell to-gw-pink host1 10.1.100.1
cell to-gw-green host2 10.1.150.1
capture_evidence "10.1.100.0/24 10.1.150.0/24"

if [ "$control" = 1 ]; then
	# The fail-path proof: 10.9.99.1 is no route's destination, so
	# this cell must record fail — and the run must go on, restore,
	# and verify the baseline exactly as a passing run does.
	say "the control cell: an address nothing routes to"
	cell control-no-route host5 10.9.99.1
fi

say "$measured cells measured, $unanswered not fully answered — a failure is data for the note, not a stopped run"

status=0
cleanup_all || status=1
trap - EXIT

if [ "$status" != 0 ]; then
	say "FAIL: the run could not verify the lab back at baseline"
	echo '  recover a stranded lab per poc/README.md, "Recover a stranded switch":' >&2
	echo '  clear the VLAN keys, restart vlanmgrd, re-apply the addressing (doc/poc-notes/m4-vlan-check.md)' >&2
	exit 1
fi

if [ "$unanswered" = 0 ]; then
	say "PASS: the matrix ran, every cell answered at 0% loss, and the lab is verified at baseline"
else
	say "MEASURED: the matrix ran; $unanswered cell(s) did not answer at 0% — the note records why"
fi
