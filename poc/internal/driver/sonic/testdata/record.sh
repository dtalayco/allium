#!/usr/bin/env bash
# Record the Redis hashes the SONiC Driver reads from one lab switch,
# as JSON for unit tests: {"<db number>": {"<key>": {field: value}}}.
#
# Usage: record.sh <switch> > <switch>.json   (e.g. record.sh leaf1)
# Run with the lab up (make topo-up). Add a pattern below when the
# Driver starts reading a new table.
set -euo pipefail

sw=${1:?usage: record.sh <switch>}
c="sonic-$sw"

# db number and key pattern, one per line.
patterns='4 PORT|*
4 DEVICE_METADATA|localhost
0 PORT_TABLE:*
0 LLDP_ENTRY_TABLE:*
0 LLDP_LOC_CHASSIS
2 COUNTERS_PORT_NAME_MAP'

# Port counters: COUNTERS:<oid> for each port in the name map. Only
# the SAI_PORT_STAT_IF_* fields are kept; the rest (about 25 more per
# port) are not read by the Driver.
counters_db=2

{
	echo "$patterns" | while read -r db pat; do
		docker exec "$c" redis-cli -n "$db" --scan --pattern "$pat" | sort |
			while read -r key; do
				printf '%s\t%s\t' "$db" "$key"
				docker exec "$c" redis-cli --json -n "$db" hgetall "$key"
			done
	done
	docker exec "$c" redis-cli -n "$counters_db" hvals COUNTERS_PORT_NAME_MAP | sort |
		while read -r oid; do
			printf '%s\t%s\t' "$counters_db" "COUNTERS:$oid"
			docker exec "$c" redis-cli --json -n "$counters_db" hgetall "COUNTERS:$oid"
		done
} | python3 -I -c '
import json, sys
out = {}
for line in sys.stdin:
    db, key, h = line.rstrip("\n").split("\t", 2)
    h = json.loads(h)
    if key.startswith("COUNTERS:"):
        h = {k: v for k, v in h.items() if k.startswith("SAI_PORT_STAT_IF_")}
    out.setdefault(db, {})[key] = h
json.dump(out, sys.stdout, indent=1, sort_keys=True)
print()'
