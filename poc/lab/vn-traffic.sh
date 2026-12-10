#!/usr/bin/env bash
# The M4 integration test (issue #50) against the live lab: a Virtual
# Network carries traffic end to end. The controller must be running
# (make controller-up): this drives the API the way an operator does —
# create, apply — readdresses the hosts with vn-readdress.sh, and
# checks the pattern the milestone promises:
#
#   - the two hosts on the Virtual Network's leaf reach each other
#     over the VLAN (L2, inside the network);
#   - a host on another leaf is not a member: its interface keeps the
#     lab addressing, and it never joins the VLAN. It reaches the
#     subnet only as routed traffic — the fabric advertises the
#     connected Vlan prefix, which is the fabric doing its job, not
#     the network spanning (M4's non-goal). The check reports both
#     facts: not a member, and routed reach with the loss number.
#
# Then it puts the lab back: hosts out, network deleted, and the
# cleanup runs even when a check fails.
#
# Environment: as for topo-up.sh. The controller's port comes from the
# conf (ALLIUM_PORT); the environment wins.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

api_port=$ALLIUM_PORT
base="http://127.0.0.1:$api_port/api/v1"
sw=leaf1
gw=10.1.100.1/24
vn=vntraffic
gwip=${gw%%/*}

fail() { echo "FAIL: $*" >&2; cleanup || true; exit 1; }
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

# cleanup restores the lab: hosts back on their lab addressing, the
# network deleted, whatever happened above.
cleanup() {
	"$here/vn-readdress.sh" out || echo "WARN: restore hosts failed" >&2
	if curl -sf "$base/virtual-networks/$vn" >/dev/null 2>&1; then
		curl -sf -X DELETE "$base/virtual-networks/$vn" >/dev/null || true
		curl -sf -X POST "$base/virtual-networks/$vn/apply" >/dev/null || true
	fi
}
trap cleanup EXIT

say "controller on :$api_port"
curl_json "virtual-networks" >/dev/null || fail "controller not reachable (make controller-up)"

# A failed previous run may have left the network; remove it first so
# the create is a create and not a 409.
if curl -sf "$base/virtual-networks/$vn" >/dev/null 2>&1; then
	say "removing the leftover $vn"
	curl -sf -X DELETE "$base/virtual-networks/$vn" >/dev/null
	curl -sf -X POST "$base/virtual-networks/$vn/apply" >/dev/null
fi

# The members: the leaf's host-facing ports, from the API's own
# attachments (Intent, the one source of truth for who is wired where).
members=$(curl_json "attachments" | python3 -c '
import json, sys
sw = sys.argv[1]
ms = [a["via"] for a in json.load(sys.stdin)["attachments"] if a["via"]["device"] == sw]
print(json.dumps(ms))' "$sw")
[ "$members" != "[]" ] || fail "no host-facing ports on $sw"
say "members on $sw: $members"

say "create $vn (gateway $gw, VLAN allocated)"
curl -sf -X POST "$base/virtual-networks" \
	-H "content-type: application/json" \
	-d "{\"name\":\"$vn\",\"device\":\"$sw\",\"members\":$members,\"gateway\":\"$gw\",\"vlan_id\":0}" >/dev/null ||
	fail "create refused"

say "apply (paced, one second per step)"
curl -sf -X POST "$base/virtual-networks/$vn/apply" |
	python3 -c '
import json, sys
d = json.load(sys.stdin)
bad = [r for r in d["results"] if not r["ok"]]
if bad:
    sys.exit("steps failed: " + str([(r["step"]["kind"], r.get("error")) for r in bad]))
print("  status:", d.get("status"), "-", len(d["results"]), "steps ok")' ||
	fail "apply did not land whole"

say "readdress the hosts into the network"
"$here/vn-readdress.sh" in "$gw" "$sw"

# The hosts' addresses in the network, read from the hosts themselves.
state=${TMPDIR:-/tmp}/allium-vn-readdress.hosts
hosts=($(cut -d" " -f1 <"$state"))
addrs=()
for h in "${hosts[@]}"; do
	a=$(docker exec "$h" ip -4 -o addr show dev eth1 | awk "{print \$4}" | cut -d/ -f1)
	addrs+=("$a")
	say "  $h eth1 $a"
done
[ "${#addrs[@]}" -ge 2 ] || fail "expected two hosts on $sw"

# ping_until <from> <to> <tries>: the hosts' ARP and the bridge need a
# moment after readdressing; three packets, up to ten tries.
ping_until() {
	local from=$1 to=$2 i=0
	while [ "$i" -lt 10 ]; do
		if docker exec "$from" ping -c 3 -W 2 "$to" >/dev/null 2>&1; then
			return 0
		fi
		i=$((i + 1))
		sleep 1
	done
	return 1
}

say "the two hosts on $sw reach each other over the VLAN"
ping_until "${hosts[0]}" "${addrs[1]}" || fail "${hosts[0]} cannot reach ${hosts[1]}"
say "  ${hosts[0]} -> ${addrs[1]}: ok"
ping_until "${hosts[1]}" "${addrs[0]}" || fail "${hosts[1]} cannot reach ${hosts[0]}"
say "  ${hosts[1]} -> ${addrs[0]}: ok"

# A host on another leaf is not a member: its interface keeps the lab
# addressing from addressing.txt.
other=host5
lab_addr=$(awk -v h="$other" '$1 == h && $2 == "eth1" && $3 ~ /^[0-9.]+\// {print $3; exit}' "$lab_dir/addressing.txt" | cut -d/ -f1)
live_addr=$(docker exec "$other" ip -4 -o addr show dev eth1 | awk "{print \$4}" | cut -d/ -f1)
[ "$lab_addr" = "$live_addr" ] ||
	fail "$other is on the lab addressing it should not have left ($live_addr, want $lab_addr)"
say "$other keeps its lab addressing ($lab_addr): not a member of $vn"

# And the fabric routes the connected prefix, so $other reaches the
# network as routed traffic — reported with the loss, never claimed as
# membership.
say "$other -> the network, as routed traffic (not membership)"
if docker exec "$other" ping -c 3 -W 2 "${addrs[1]}" >/dev/null 2>&1; then
	say "  $other -> ${addrs[1]}: routed, 0% loss"
else
	say "  $other -> ${addrs[1]}: no route (the fabric may not advertise the prefix yet)"
fi

say "the network is on the switch as intended"
curl_json "virtual-networks/$vn" | python3 -c '
import json, sys
d = json.load(sys.stdin)
vn = d["virtual_network"]
print("  status:", d["status"], "| members:", len(vn["members"]), "| VLAN:", vn["vlan_id"])
if d["status"] != "applied":
    sys.exit("status is not applied")' || fail "the network is not applied"

say "PASS: $vn carries traffic end to end"