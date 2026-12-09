#!/usr/bin/env bash
# Move the lab's hosts into and back out of a Virtual Network's
# subnet (issue #50). The controller's write path moves the switch
# side — the plan takes the member ports' addresses and gives the
# VLAN its gateway — but the hosts' side is a couple of ip commands
# per host, and this script is those commands, so the M4 integration
# test (vn-traffic.sh) and any hand run share one implementation.
#
#   ./vn-readdress.sh in <gateway CIDR> <switch> [state file] [port ...]
#       Every host wired to <switch> moves its eth1 into the
#       gateway's subnet: the gateway holds the first address in the
#       network, so the hosts take the ones above it, in topology
#       order, and the lab's v4 pool route points at the gateway.
#       (The lab routes pools, not defaults — apply-addressing.sh's
#       convention — and the connected subnet needs no route.) With
#       ports named, only the hosts behind those switch ports move —
#       a one-member Virtual Network (the matrix, issue #59) moves
#       its member and leaves the leaf's other host on the lab
#       addressing.
#   ./vn-readdress.sh out [state file]
#       The hosts the last `in` moved go back to the lab's own
#       addressing for their eth1, v4 and v6, from the lab's
#       addressing.txt.
#
# Both directions are idempotent: `in` flushes eth1 before adding, so
# a second run lands in the same state; `out` restores by replace
# after the flush, and with no recorded `in` it does nothing. The
# hosts an `in` moved are recorded in a state file, so `out` restores
# exactly those hosts and leaves the rest of the lab alone. The state
# file defaults to ${TMPDIR:-/tmp}/allium-vn-readdress.hosts; a
# caller running two scenes at once (the matrix, issue #59) passes
# one file per scene, and each `out` restores only its own.
#
# Environment: as for topo-up.sh (SONIC_LAB, ALLIUM_LAB_NAME).
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

state=${TMPDIR:-/tmp}/allium-vn-readdress.hosts

usage() { sed -n '2,/^# Environment/p' "$0" | sed 's/^# \{0,1\}//'; exit 1; }

# host_ports <switch>: "host host-port switch-port" lines in
# topology order, for every host wired to the switch. The links
# section of topology.yml is the one source of truth for who is wired
# where (the hosts run no LLDP, so this is Intent, like the API's
# /attachments). The third column is the switch's port, which the
# member-port filter matches on.
host_ports() {
	python3 - "$lab_dir/topology.yml" "$1" <<'EOF'
import re, sys

path, sw = sys.argv[1], sys.argv[2] + "-linux"
txt = open(path).read()
i = txt.index("\n    links:")
pairs, out = [], []


def flush():
    if len(pairs) == 2:
        for x, y in ((pairs[0], pairs[1]), (pairs[1], pairs[0])):
            if re.match(r"^host\d+$", x[0]) and y[0] == sw and x[1]:
                out.append((x[0], x[1], y[1]))


for line in txt[i:].splitlines():
    if re.match(r"\s*- endpoints:", line):
        flush()
        pairs = []
        continue
    m = re.match(r"\s*- device: (\S+)", line)
    if m:
        pairs.append([m.group(1), None])
        continue
    m = re.match(r"\s*port: (\S+)", line)
    if m and pairs:
        pairs[-1][1] = m.group(1)
flush()
for host, hport, sport in out:
    print(host, hport, sport)
EOF
}

# host_ip <network-cidr> <n>: the nth address in the network (the
# gateway holds the 0th), as dotted quad or compressed v6.
host_ip() {
	python3 - "$1" "$2" <<'EOF'
import ipaddress, sys

net = ipaddress.ip_network(sys.argv[1], strict=False)
print(ipaddress.ip_address(int(net.network_address) + int(sys.argv[2])))
EOF
}

# v4_route prints the lab's v4 pool route, the same convention the
# lab's own apply-addressing.sh uses (pool routes, not a default).
in_one() {
	local gw=$1 sw=$2; shift 2
	local gwip base plen n=0 h ip hosts want
	gwip=${gw%%/*}
	read -r base plen <<<"$(python3 - "$gw" <<'EOF'
import ipaddress, sys
net = ipaddress.ip_network(sys.argv[1], strict=False)
print(net.network_address, net.prefixlen)
EOF
)"
	if [ $# -gt 0 ]; then
		# Only the hosts behind the named switch ports move; a
		# one-member Virtual Network leaves the leaf's other host
		# alone. The third column is the switch's port.
		want=" $* "
		hosts=$(host_ports "$sw" | while read -r h hp sp; do
			if [ "${want#*" $sp "}" != "$want" ]; then echo "$h"; fi
		done)
	else
		hosts=$(host_ports "$sw" | cut -d" " -f1)
	fi
	[ -n "$hosts" ] || { echo "ERROR: no hosts wired to $sw" >&2; exit 1; }
	: >"$state"
	for h in $hosts; do
		# The gateway holds the first address in the network; the
		# hosts take the ones above it, in topology order.
		ip=$(host_ip "$gw" $((n + 2)))
		echo "  $h eth1 $ip/$plen via $gwip"
		docker exec "$h" sh -c "ip addr flush dev eth1; ip addr add $ip/$plen dev eth1; ip route replace 10.0.0.0/8 via $gwip dev eth1" ||
			{ echo "ERROR: readdressing $h" >&2; exit 1; }
		echo "$h" >>"$state"
		n=$((n + 1))
	done
}

# out_one <host>: back to the lab's addressing for this host's eth1,
# from the lab's addressing.txt — the same addresses, prefixes and
# pool routes the lab started with (nodad for v6, as the lab's own
# apply-addressing.sh uses). The file's columns are host iface addr
# gateway; the gateway column carries no "via" word.
out_one() {
	local h=$1 addr gw fam route dad
	docker exec "$h" ip addr flush dev eth1 || { echo "ERROR: flushing $h eth1" >&2; exit 1; }
	while read -r _ _ addr gw; do
		case "$addr" in
		*:*) fam="-6"; route="fd00::/32"; dad="nodad" ;;
		*) fam=""; route="10.0.0.0/8"; dad="" ;;
		esac
		docker exec "$h" sh -c "ip $fam addr replace $addr dev eth1 $dad; ip $fam route replace $route via $gw dev eth1" ||
			{ echo "ERROR: restoring $h" >&2; exit 1; }
	done < <(awk -v h="$h" '$1 == h && $2 == "eth1"' "$lab_dir/addressing.txt")
}

case ${1:-} in
in)
	[ $# -ge 3 ] || usage
	[ $# -le 6 ] || usage
	# A caller running two scenes at once passes one state file per
	# scene; the default keeps the single-scene behavior. Ports after
	# the state file name the member ports whose hosts move.
	state=${4:-$state}
	if [ $# -ge 5 ]; then
		in_one "$2" "$3" "${@:5}"
	else
		in_one "$2" "$3"
	fi
	;;
out)
	state=${2:-$state}
	if [ ! -f "$state" ]; then
		echo "no recorded 'in': nothing to restore"
		exit 0
	fi
	while read -r h; do
		[ -n "$h" ] && out_one "$h"
	done <"$state"
	rm -f "$state"
	echo "restored"
	;;
*)
	usage
	;;
esac