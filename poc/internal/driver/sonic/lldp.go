package sonic

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
)

const (
	lldpEntryPrefix = "LLDP_ENTRY_TABLE:"         // APPL_DB, one per local port
	lldpLocChassis  = "LLDP_LOC_CHASSIS"          // APPL_DB, the switch's own identity
	deviceMetadata  = "DEVICE_METADATA|localhost" // CONFIG_DB
)

// ChassisMap maps LLDP chassis IDs to DeviceIDs. It is safe for
// concurrent use, and the zero value is an empty map ready to use.
// Chassis IDs are compared without regard to case.
//
// The map is only as current as the last LearnChassis. A switch's
// chassis ID is its MAC, which changes when a lab switch is
// recreated. Until the map is updated, that switch's neighbors are
// reported as unidentified. So the controller must call LearnChassis
// whenever it connects or reconnects to a Device, not just once at
// startup.
type ChassisMap struct {
	mu sync.RWMutex
	m  map[string]model.DeviceID
}

// Set records that chassis ID id belongs to dev, replacing any
// earlier entry for id or for dev. Replacing dev's entry matters when
// a lab is recreated and a switch's MAC changes.
func (c *ChassisMap) Set(id string, dev model.DeviceID) {
	id = strings.ToLower(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]model.DeviceID{}
	}
	for k, v := range c.m {
		if v == dev {
			delete(c.m, k)
		}
	}
	c.m[id] = dev
}

// Lookup returns the Device with chassis ID id. A nil *ChassisMap is
// empty.
func (c *ChassisMap) Lookup(id string) (model.DeviceID, bool) {
	if c == nil {
		return "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	dev, ok := c.m[strings.ToLower(id)]
	return dev, ok
}

// LearnChassis reads each Driver's chassis ID and records it in m.
// It reads them in parallel, so an unreachable Device delays it by
// one timeout at most. It tries every Driver, and returns the errors
// of those that failed, joined in the order of drivers. Call it again
// when a Device reconnects; see ChassisMap.
func LearnChassis(ctx context.Context, m *ChassisMap, drivers ...*Driver) error {
	errs := make([]error, len(drivers))
	var wg sync.WaitGroup
	for i, d := range drivers {
		wg.Go(func() {
			id, err := d.ChassisID(ctx)
			if err != nil {
				errs[i] = err
				return
			}
			m.Set(id, d.Device())
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// ChassisID returns the switch's LLDP chassis ID: APPL_DB
// LLDP_LOC_CHASSIS lldp_loc_chassis_id, or before LLDP has started,
// the switch MAC from CONFIG_DB DEVICE_METADATA|localhost, which is
// the same value on SONiC.
func (d *Driver) ChassisID(ctx context.Context) (string, error) {
	const op = "chassis ID"
	callCtx, cancel, err := d.begin(ctx, op)
	if err != nil {
		return "", err
	}
	defer cancel()

	loc, err := d.client.HGetAll(callCtx, d.dbs.Appl, lldpLocChassis)
	if err != nil {
		return "", d.fail(ctx, callCtx, op, err)
	}
	if id := loc[0]["lldp_loc_chassis_id"]; id != "" {
		return id, nil
	}
	meta, err := d.client.HGetAll(callCtx, d.dbs.Config, deviceMetadata)
	if err != nil {
		return "", d.fail(ctx, callCtx, op, err)
	}
	if id := meta[0]["mac"]; id != "" {
		return id, nil
	}
	return "", fmt.Errorf("sonic device %s: %s: neither %s nor %s has one",
		d.id, op, lldpLocChassis, deviceMetadata)
}

// Neighbors returns the LLDP neighbors in APPL_DB LLDP_ENTRY_TABLE,
// sorted by local Interface name.
//
// The remote Device is found by chassis ID in the Driver's ChassisMap;
// if it is not there, RemoteDevice is empty. RemoteChassisID is
// always the chassis ID LLDP reported. The remote Interface is
// lldp_rem_port_desc, which SONiC sets to the port name unless the
// port has a description. An entry without it is skipped.
// lldp_rem_port_id is not used: on SONiC it is the port alias, which
// is not an Interface name. Mapping aliases to names, which would also
// handle ports with descriptions, is #22.
//
// Neighbors reports what LLDP reports. LLDP entries outlive a link
// going down by up to the LLDP TTL (about two minutes), so callers
// should combine them with Interface oper state.
func (d *Driver) Neighbors(ctx context.Context) ([]driver.Neighbor, error) {
	const op = "neighbors"
	callCtx, cancel, err := d.begin(ctx, op)
	if err != nil {
		return nil, err
	}
	defer cancel()

	keys, err := d.client.Scan(callCtx, d.dbs.Appl, lldpEntryPrefix+"*")
	if err != nil {
		return nil, d.fail(ctx, callCtx, op, err)
	}
	slices.Sort(keys)
	keys = slices.Compact(keys)
	entries, err := d.client.HGetAll(callCtx, d.dbs.Appl, keys...)
	if err != nil {
		return nil, d.fail(ctx, callCtx, op, err)
	}

	out := make([]driver.Neighbor, 0, len(keys))
	for i, e := range entries {
		remote := e["lldp_rem_port_desc"]
		if remote == "" {
			continue // removed between SCAN and HGETALL, or no port name
		}
		chassisID := e["lldp_rem_chassis_id"]
		dev, _ := d.chassis.Lookup(chassisID)
		out = append(out, driver.Neighbor{
			LocalInterface:  strings.TrimPrefix(keys[i], lldpEntryPrefix),
			RemoteDevice:    dev,
			RemoteInterface: remote,
			RemoteChassisID: chassisID,
		})
	}
	return out, nil
}
