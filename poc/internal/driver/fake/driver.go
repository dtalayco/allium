package fake

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// fakeDriver implements driver.Driver for one Device of a Network.
type fakeDriver struct {
	net    *Network
	id     model.DeviceID
	closed atomic.Bool
}

var _ driver.Driver = (*fakeDriver)(nil)

func (d *fakeDriver) Device() model.DeviceID { return d.id }

func (d *fakeDriver) Close() error {
	d.closed.Store(true)
	return nil
}

// begin checks the context and Driver state, locks the Network and
// returns the Device's Interfaces. The caller must unlock d.net.mu if
// err is nil.
func (d *fakeDriver) begin(ctx context.Context) (map[string]*iface, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("fake device %s: %w", d.id, err)
	}
	if d.closed.Load() {
		return nil, fmt.Errorf("fake device %s: %w", d.id, driver.ErrClosed)
	}
	d.net.mu.Lock()
	if err := d.net.check(d.id); err != nil {
		d.net.mu.Unlock()
		return nil, err
	}
	return d.net.devices[d.id], nil
}

func (d *fakeDriver) Interfaces(ctx context.Context) ([]driver.Interface, error) {
	ifs, err := d.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer d.net.mu.Unlock()
	out := make([]driver.Interface, 0, len(ifs))
	for _, name := range slices.Sorted(maps.Keys(ifs)) {
		f := ifs[name]
		out = append(out, driver.Interface{
			Name:     name,
			Admin:    f.cfg.Admin,
			Oper:     d.net.oper(model.InterfaceID{Device: d.id, Name: name}),
			SpeedBps: f.cfg.SpeedBps,
			MTU:      f.cfg.MTU,
		})
	}
	return out, nil
}

func (d *fakeDriver) Neighbors(ctx context.Context) ([]driver.Neighbor, error) {
	ifs, err := d.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer d.net.mu.Unlock()
	var out []driver.Neighbor
	for name := range ifs {
		i := model.InterfaceID{Device: d.id, Name: name}
		if o, ok := d.net.overrides[i]; ok {
			if o.report != nil {
				out = append(out, *o.report)
			}
			continue
		}
		if d.net.oper(i) != model.OperUp {
			continue
		}
		peer, _ := d.net.cabling.Peer(i) // oper up implies a peer
		out = append(out, driver.Neighbor{
			LocalInterface:  name,
			RemoteDevice:    peer.Device,
			RemoteInterface: peer.Name,
		})
	}
	slices.SortFunc(out, func(a, b driver.Neighbor) int {
		return strings.Compare(a.LocalInterface, b.LocalInterface)
	})
	return out, nil
}

func (d *fakeDriver) Counters(ctx context.Context) (map[string]model.Counters, error) {
	ifs, err := d.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer d.net.mu.Unlock()
	now := d.net.clock()
	out := make(map[string]model.Counters, len(ifs))
	for name, f := range ifs {
		c := f.counters
		c.Time = now
		out[name] = c
	}
	return out, nil
}

// Apply writes the plan's steps in order and stops at the first
// failure: the steps after it carry no result. The results say what
// landed; M4 does not roll back (issue #46).
func (d *fakeDriver) Apply(ctx context.Context, steps []vnet.Step) ([]vnet.StepResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("fake device %s: %w", d.id, err)
	}
	if d.closed.Load() {
		return nil, fmt.Errorf("fake device %s: %w", d.id, driver.ErrClosed)
	}
	d.net.mu.Lock()
	defer d.net.mu.Unlock()
	if err := d.net.check(d.id); err != nil {
		return nil, err
	}
	var out []vnet.StepResult
	for _, s := range steps {
		if s.Device != d.id {
			out = append(out, vnet.StepResult{Step: s, Err: fmt.Errorf("fake device %s: the step is for %s", d.id, s.Device)})
			break
		}
		if d.net.ApplyHook != nil {
			if err := d.net.ApplyHook(s); err != nil {
				out = append(out, vnet.StepResult{Step: s, Err: err})
				break
			}
		}
		if err := d.net.applyStep(s); err != nil {
			out = append(out, vnet.StepResult{Step: s, Err: err})
			break
		}
		out = append(out, vnet.StepResult{Step: s, OK: true})
	}
	return out, nil
}

// VirtualNetworkState reads the CONFIG_DB emulation the way the
// SONiC driver reads the switch: the VLAN, its untagged members, its
// gateway. The fake always propagates: every write it lands, the
// running config takes up.
func (d *fakeDriver) VirtualNetworkState(ctx context.Context, vid int) (vnet.Observed, error) {
	if err := ctx.Err(); err != nil {
		return vnet.Observed{}, fmt.Errorf("fake device %s: %w", d.id, err)
	}
	if d.closed.Load() {
		return vnet.Observed{}, fmt.Errorf("fake device %s: %w", d.id, driver.ErrClosed)
	}
	d.net.mu.Lock()
	defer d.net.mu.Unlock()
	if err := d.net.check(d.id); err != nil {
		return vnet.Observed{}, err
	}
	return d.net.observed(d.id, vid), nil
}

// Addresses returns the routed addresses the fake Device holds, in
// the CONFIG_DB emulation, keyed by Interface name.
func (d *fakeDriver) Addresses(ctx context.Context) (map[string][]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("fake device %s: %w", d.id, err)
	}
	if d.closed.Load() {
		return nil, fmt.Errorf("fake device %s: %w", d.id, driver.ErrClosed)
	}
	d.net.mu.Lock()
	defer d.net.mu.Unlock()
	if err := d.net.check(d.id); err != nil {
		return nil, err
	}
	return d.net.addresses(d.id), nil
}
