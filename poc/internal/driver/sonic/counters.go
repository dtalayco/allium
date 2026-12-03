package sonic

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
)

const (
	portNameMap    = "COUNTERS_PORT_NAME_MAP" // COUNTERS_DB: port name -> OID
	countersPrefix = "COUNTERS:"              // COUNTERS_DB COUNTERS:<oid>
)

// SAI port statistics, in COUNTERS:<oid>.
const (
	statInOctets        = "SAI_PORT_STAT_IF_IN_OCTETS"
	statOutOctets       = "SAI_PORT_STAT_IF_OUT_OCTETS"
	statInUcastPkts     = "SAI_PORT_STAT_IF_IN_UCAST_PKTS"
	statOutUcastPkts    = "SAI_PORT_STAT_IF_OUT_UCAST_PKTS"
	statInNonUcastPkts  = "SAI_PORT_STAT_IF_IN_NON_UCAST_PKTS"
	statOutNonUcastPkts = "SAI_PORT_STAT_IF_OUT_NON_UCAST_PKTS"
	statInErrors        = "SAI_PORT_STAT_IF_IN_ERRORS"
	statOutErrors       = "SAI_PORT_STAT_IF_OUT_ERRORS"
	statInDiscards      = "SAI_PORT_STAT_IF_IN_DISCARDS"
	statOutDiscards     = "SAI_PORT_STAT_IF_OUT_DISCARDS"
)

// Counters returns a counter sample for each port, keyed by port
// name. COUNTERS_PORT_NAME_MAP maps each port to its SAI object ID,
// and COUNTERS:<oid> holds that port's statistics.
//
//   - Packets are unicast plus non-unicast (multicast and broadcast),
//     so that they count the same frames as octets.
//   - A field that is missing or does not parse is reported as zero.
//   - A port with no statistics yet is absent from the result. SONiC
//     creates them only once port counter polling is on (A1).
//
// The values are SAI's raw counters. They are not affected by
// sonic-clear counters, which only saves a snapshot for show to
// subtract, so they go back to zero only when a port is recreated or
// the switch restarts.
//
// Every sample's Time is when the Driver read it. SONiC refreshes the
// statistics once per polling interval (1 s in the lab) and records
// no time of its own, so a sample may be up to one interval old.
//
// A SONiC switch always has ports, so if the name map is empty,
// Counters returns an error rather than an empty map. That happens
// when Config.DBs is wrong.
func (d *Driver) Counters(ctx context.Context) (map[string]model.Counters, error) {
	const op = "counters"
	callCtx, cancel, err := d.begin(ctx, op)
	if err != nil {
		return nil, err
	}
	defer cancel()

	maps, err := d.client.HGetAll(callCtx, d.dbs.Counters, portNameMap)
	if err != nil {
		return nil, d.fail(ctx, callCtx, op, err)
	}
	names := maps[0]
	if len(names) == 0 {
		return nil, fmt.Errorf("sonic device %s: %s: %s is empty or missing in COUNTERS_DB (database %d)",
			d.id, op, portNameMap, d.dbs.Counters)
	}
	ports := make([]string, 0, len(names))
	keys := make([]string, 0, len(names))
	for name, oid := range names {
		ports = append(ports, name)
		keys = append(keys, countersPrefix+oid)
	}
	stats, err := d.client.HGetAll(callCtx, d.dbs.Counters, keys...)
	if err != nil {
		return nil, d.fail(ctx, callCtx, op, err)
	}
	// UTC, so that sample times serialize with "Z" and can be
	// passed back as an API since parameter without escaping.
	now := time.Now().UTC()

	out := make(map[string]model.Counters, len(ports))
	for i, name := range ports {
		if len(stats[i]) == 0 {
			continue
		}
		c := toCounters(stats[i])
		c.Time = now
		out[name] = c
	}
	return out, nil
}

// toCounters converts a COUNTERS:<oid> hash.
func toCounters(h map[string]string) model.Counters {
	get := func(field string) uint64 {
		v, err := strconv.ParseUint(h[field], 10, 64)
		if err != nil {
			return 0
		}
		return v
	}
	return model.Counters{
		InOctets:    get(statInOctets),
		OutOctets:   get(statOutOctets),
		InPackets:   get(statInUcastPkts) + get(statInNonUcastPkts),
		OutPackets:  get(statOutUcastPkts) + get(statOutNonUcastPkts),
		InErrors:    get(statInErrors),
		OutErrors:   get(statOutErrors),
		InDiscards:  get(statInDiscards),
		OutDiscards: get(statOutDiscards),
	}
}
