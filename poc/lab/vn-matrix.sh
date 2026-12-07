#!/usr/bin/env bash
# The reachability matrix (issue #59) against the live lab: what
# actually routes when a Virtual Network exists on host-facing
# interfaces. The controller must be running (make controller-up):
# this drives the API the way an operator does — create, apply —
# readdresses the member hosts with vn-readdress.sh, and measures
# every cell of the ping matrix, recording what each ping returned
# instead of assuming it.
#
# The scene (the core slice; the full matrix grows from here):
#
#   matred on leaf1, gateway 10.1.100.1/24 — a controller-created
#   Virtual Network with both of leaf1's host-facing ports as
#   members. host1 and host2 move into the network (the readdress
#   pattern until #58 gives the controller the hosts). host5 stays
#   on leaf3 with the lab addressing: not a member, the routed test.
#
# The cells (core): inside the VLAN both ways, host to the VLAN's
# gateway, and the routed cells — host5 to a member and to the
# gateway — the ones m4-vlan-check.md question 2 predicts and this
# run measures. A cell that fails is recorded and explained by the
# note (doc/poc-notes/m4-vlan-matrix.md), never dropped.
#
# The lab goes back no matter what: hosts out (their own state file),
# the network deleted and its plan applied, and the teardown verified
# — no VLAN keys in CONFIG_DB and the baseline ping answering. A run
# starts from a pre-cleaned scene, so a failed previous run cannot
# poison the next one (the lab-test.sh pattern).
#
# Environment: as for topo-up.sh, plus ALLIUM_API_PORT for the API.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

api_port=${ALLIUM_API_PORT:-8080}
base="http://127.0.0.1:$api_port/api/v1"

vn=matred
sw=leaf1
gw=10.1.100.1/24
gwip=${gw%%/*}
hosts_state=${TMPDIR:-/tmp}/allium-vn-matrix.hosts

# The cells, as data: label, source host, target, and what the cell
# is for. The note (doc/poc-notes/m4-vlan-matrix.md) explains each.
CELLS=(
	"inside-vlan-fwd|host1|MEMBER2|host1 reaches host2 over the VLAN (L2, inside the network)"
	"inside-vlan-rev|host2|MEMBER1|host2 reaches host1 back (the VLAN is symmetric)"
	"to-gateway|host1|$gwip|host1 reaches the VLAN interface (the gateway answers)"
	"routed-member|host5|MEMBER2|host5 (leaf3, lab addressing) reaches a member as routed traffic — the advertisement's promise"
	"routed-gateway|host5|$gwip|host5 reaches the gateway across the fabric"
)

fail() { echo "FAIL: $*" >&2; cleanup || true; exit 1; }
say() { echo "== $*"; }

curl_json() { curl -sf "$base/$1"; }

# cleanup restores the lab: hosts out (their own state file), the
# network deleted and applied, and the baseline verified — whatever
# happened above.
cleanup() {
	"$here/vn-readdress.sh" out "$hosts_state" || echo "WARN: restore hosts failed" >&2
	if curl -sf "$base/virtual-networks/$vn" >/dev/null 2>&1; then
		curl -sf -X DELETE "$base/virtual-networks/$vn" >/dev/null || true
		curl -sf -X POST "$base/virtual-networks/$vn/apply" >/dev/null || true
	fi
	verify_baseline || echo "WARN: the baseline did not verify — see the recovery steps in the README" >&2
}
trap cleanup EXIT

# verify_baseline checks the lab is the lab again, independent of the
# script's own reporting: no VLAN keys in CONFIG_DB on the scene's
# switch, and the baseline ping answering.
verify_baseline() {
	local ok=0
	local vlans
	vlans=$(docker exec "sonic-$sw" sonic-db-cli CONFIG_DB keys "VLAN*" 2>/dev/null || true)
	[ -z "$vlans" ] || { echo "  CONFIG_DB still holds: $vlans" >&2; ok=1; }
	# The baseline: host1 (10.1.1.2) reaches host2 (10.1.2.2) on the
	# lab addressing.
	if docker exec host1 ping -c 2 -W 2 10.1.2.2 >/dev/null 2>&1; then
		echo "  baseline verified: no VLAN keys, host1 -> host2 answers"
	else
		echo "  the baseline ping host1 -> 10.1.2.2 did not answer" >&2
		ok=1
	fi
	return $ok
}

# pre_clean resets the scene's switch before the run: a failed
# previous run must not poison this one. The image's vlanmgrd jams on
# deletes of never-landed state, so the VLAN keys go first and the
# daemon restarts after (the lab-test.sh pattern).
pre_clean() {
	docker exec "sonic-$sw" sh -c 'sonic-db-cli CONFIG_DB keys "VLAN*" | xargs -r sonic-db-cli CONFIG_DB del' >/dev/null 2>&1 || true
	docker exec "sonic-$sw" sh -c 'sonic-db-cli APPL_DB keys "VLAN*" | xargs -r sonic-db-cli APPL_DB del' >/dev/null 2>&1 || true
	docker exec "sonic-$sw" supervisorctl restart vlanmgrd >/dev/null 2>&1 || true
	sleep 5
}

# ping_cell <from> <to>: five packets once, and if none answer, one
# retry after the ARP and the bridge settle. Prints the loss
# percentage the last attempt returned; the exit status says whether
# anything answered at all.
ping_cell() {
	local from=$1 to=$2 attempt loss
	for attempt in 1 2; do
		local out
		if out=$(docker exec "$from" ping -c 5 -W 2 "$to" 2>&1); then
			loss=$(echo "$out" | sed -n 's/.*=\{0,1\}\([0-9]\+\)% packet loss.*/\1/p')
			echo "${loss:-0}"
			return 0
		fi
		# No reply at all: settle once, then measure the retry.
		if [ "$attempt" = 1 ]; then
			sleep 3
			continue
		fi
		loss=$(echo "$out" | sed -n 's/.*=\{0,1\}\([0-9]\+\)% packet loss.*/\1/p')
		echo "${loss:-100}"
		return 1
	done
}

say "controller on :$api_port"
curl_json "virtual-networks" >/dev/null || fail "controller not reachable (make controller-up)"

# A failed previous run may have left the network; remove it first.
if curl -sf "$base/virtual-networks/$vn" >/dev/null 2>&1; then
	say "removing the leftover $vn"
	curl -sf -X DELETE "$base/virtual-networks/$vn" >/dev/null
	curl -sf -X POST "$base/virtual-networks/$vn/apply" >/dev/null
fi

say "pre-cleaning $sw's VLAN state"
pre_clean

# The members: the leaf's host-facing ports, from the API's own
# attachments (Intent, the one source of truth for who is wired where).
members=$(curl_json "attachments" | python3 -c '
import json, sys
sw = sys.argv[1]
ms = [a["via"] for a in json.load(sys.stdin)["attachments"] if a["via"]["device"] == sw]
print(json.dumps(ms))' "$sw")
[ "$members" != "[]" ] || fail "no host-facing ports on $sw"

say "create $vn on $sw (gateway $gw, VLAN allocated)"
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

say "readdress the member hosts into the network"
"$here/vn-readdress.sh" in "$gw" "$sw" "$hosts_state"

# The member addresses, read from the hosts themselves.
hosts=($(cut -d" " -f1 <"$hosts_state"))
member_addrs=()
for h in "${hosts[@]}"; do
	a=$(docker exec "$h" ip -4 -o addr show dev eth1 | awk "{print \$4}" | cut -d/ -f1)
	member_addrs+=("$a")
	say "  $h eth1 $a"
done
[ "${#member_addrs[@]}" -ge 2 ] || fail "expected two member hosts on $sw"

# The target resolution: MEMBER1/MEMBER2 stand for the first and
# second member host's address in the network.
resolve() {
	case $1 in
	MEMBER1) echo "${member_addrs[0]}" ;;
	MEMBER2) echo "${member_addrs[1]}" ;;
	*) echo "$1" ;;
	esac
}

say "the matrix (five packets per cell, one settle retry; the note explains each cell)"
printf '  %-18s %-8s %-16s %-8s %s\n' CELL FROM TO RESULT LOSS
measured=0
failures=0
for entry in "${CELLS[@]}"; do
	IFS='|' read -r label from to_ why <<<"$entry"
	to=$(resolve "$to_")
	# A failed cell is data for the note, not a stopped run: the
	# verdict and the loss come from the same measurement.
	if loss_out=$(ping_cell "$from" "$to"); then
		status=pass
	else
		status=fail
		failures=$((failures + 1))
	fi
	measured=$((measured + 1))
	printf '  %-18s %-8s %-16s %-8s %s%%\n' "$label" "$from" "$to" "$status" "$loss_out"
done

say "$measured cells measured, $failures failed — a failure is data for the note, not a stopped run"

# The non-member keeps its lab addressing: host5 never joined.
other=host5
lab_addr=$(awk -v h="$other" '$1 == h && $2 == "eth1" && $3 ~ /^[0-9.]+\// {print $3; exit}' "$lab_dir/addressing.txt" | cut -d/ -f1)
live_addr=$(docker exec "$other" ip -4 -o addr show dev eth1 | awk "{print \$4}" | cut -d/ -f1)
[ "$lab_addr" = "$live_addr" ] ||
	fail "$other is on the lab addressing it should not have left ($live_addr, want $lab_addr)"
say "$other keeps its lab addressing ($lab_addr): not a member of $vn"

if [ "$failures" = 0 ]; then
	say "PASS: the matrix ran and every cell answered"
else
	say "MEASURED: the matrix ran; $failures cell(s) did not answer — the note records why"
fi
