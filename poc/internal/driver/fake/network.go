// Package fake provides an in-memory Driver for tests.
//
// A Network holds a set of Devices, their Interfaces and the cabling
// between them. Network.Driver returns a driver.Driver for one Device.
// Tests change the Network (flap a Link, add traffic, alter LLDP
// reports, make a Device unreachable) and observe the change through
// the Driver interface, as the core would.
//
// Oper state is derived, not set: an Interface is oper up when it and
// its peer are admin up, and the Link between them is up. LLDP
// neighbors are derived too: an oper-up Interface reports its peer.
// SetNeighbor and HideNeighbor override what one Interface reports,
// to simulate one-sided or mismatched LLDP data.
package fake

import (
	"context"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// InterfaceConfig is the configured state of a fake Interface. A
// zero Admin means admin up, as in a fixture; use SetAdmin to set
// another admin state, including model.AdminUnknown.
type InterfaceConfig struct {
	Admin    model.AdminState
	SpeedBps uint64
	MTU      uint32
}

type iface struct {
	cfg      InterfaceConfig
	counters model.Counters
}

// neighborOverride replaces what an Interface reports over LLDP. A
// nil report means the Interface reports no neighbor.
type neighborOverride struct {
	report *driver.Neighbor
}

// Network is an in-memory network of fake Devices. It is safe for
// concurrent use. The zero value is not usable; use New or Load.
type Network struct {
	mu          sync.Mutex
	clock       func() time.Time
	devices     map[model.DeviceID]map[string]*iface
	cabling     model.Topology
	linkDown    map[model.Link]bool
	overrides   map[model.InterfaceID]neighborOverride
	unreachable map[model.DeviceID]bool
	traffic     map[model.InterfaceID]trafficRate
	// config is the CONFIG_DB emulation the write path lands in: the
	// SONiC driver's keys and shapes — per Device, since one Redis is
	// one switch — so a test that inspects it sees what the switch
	// would hold (issue #46).
	config map[model.DeviceID]map[string]map[string]string
	// ApplyHook, when set, fails the steps it is given — the test's
	// handle on a failure partway through a plan.
	ApplyHook func(vnet.Step) error
}

// New returns an empty Network whose clock is time.Now.
func New() *Network {
	return &Network{
		clock:       time.Now,
		devices:     make(map[model.DeviceID]map[string]*iface),
		linkDown:    make(map[model.Link]bool),
		overrides:   make(map[model.InterfaceID]neighborOverride),
		unreachable: make(map[model.DeviceID]bool),
		traffic:     make(map[model.InterfaceID]trafficRate),
		config:      make(map[model.DeviceID]map[string]map[string]string),
	}
}

// SetClock sets the function used to timestamp counter samples.
func (n *Network) SetClock(clock func() time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.clock = clock
}

// AddDevice adds a Device with no Interfaces. It is an error if the
// Device already exists.
func (n *Network) AddDevice(id model.DeviceID) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if id == "" {
		return fmt.Errorf("adding device: empty ID")
	}
	if _, ok := n.devices[id]; ok {
		return fmt.Errorf("adding device %s: already exists", id)
	}
	n.devices[id] = make(map[string]*iface)
	return n.cabling.AddDevice(id)
}

// AddInterface adds an Interface to an existing Device. It is an
// error if the Interface already exists.
func (n *Network) AddInterface(i model.InterfaceID, cfg InterfaceConfig) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := i.Validate(); err != nil {
		return fmt.Errorf("adding interface: %w", err)
	}
	ifs, ok := n.devices[i.Device]
	if !ok {
		return fmt.Errorf("adding interface %s: no such device", i)
	}
	if _, ok := ifs[i.Name]; ok {
		return fmt.Errorf("adding interface %s: already exists", i)
	}
	if cfg.Admin == model.AdminUnknown {
		cfg.Admin = model.AdminUp
	}
	ifs[i.Name] = &iface{cfg: cfg}
	return n.cabling.AddInterface(i)
}

// AddLink cables two existing Interfaces together. The Link starts
// up. It is an error if either end is already cabled.
func (n *Network) AddLink(l model.Link) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, end := range l.Ends() {
		if _, err := n.lookup(end); err != nil {
			return fmt.Errorf("adding link %s: %w", l, err)
		}
		if have, ok := n.cabling.LinkAt(end); ok {
			return fmt.Errorf("adding link %s: %s is already in link %s", l, end, have)
		}
	}
	if err := n.cabling.AddLink(l); err != nil {
		return fmt.Errorf("adding link: %w", err)
	}
	return nil
}

// Devices returns the IDs of all Devices, sorted.
func (n *Network) Devices() []model.DeviceID {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Sorted(maps.Keys(n.devices))
}

// Cabling returns a copy of the Network's physical topology: every
// Device, Interface and Link, whether up or down. Tests can use it
// as the expected Discovered State.
func (n *Network) Cabling() *model.Topology {
	n.mu.Lock()
	defer n.mu.Unlock()
	t := model.NewTopology()
	for _, id := range n.cabling.Devices() {
		// These adds cannot fail: the IDs come from a valid Topology.
		_ = t.AddDevice(id)
		d, _ := n.cabling.Device(id)
		for _, name := range d.Interfaces {
			_ = t.AddInterface(model.InterfaceID{Device: id, Name: name})
		}
	}
	for _, l := range n.cabling.Links() {
		_ = t.AddLink(l)
	}
	return t
}

// SetAdmin sets an Interface's admin state.
func (n *Network) SetAdmin(i model.InterfaceID, s model.AdminState) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	f, err := n.lookup(i)
	if err != nil {
		return fmt.Errorf("setting admin state: %w", err)
	}
	f.cfg.Admin = s
	return nil
}

// SetLinkUp brings a cabled Link up or down, as a cable pull or a
// webmesh link flap would.
func (n *Network) SetLinkUp(l model.Link, up bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.cabling.HasLink(l) {
		return fmt.Errorf("setting link %s: not cabled", l)
	}
	if up {
		delete(n.linkDown, l)
	} else {
		n.linkDown[l] = true
	}
	return nil
}

// AddTraffic sends octets and packets out of Interface from: it adds
// them to from's out counters and to its peer's in counters. It is an
// error if from is not oper up.
func (n *Network) AddTraffic(from model.InterfaceID, octets, packets uint64) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	src, err := n.lookup(from)
	if err != nil {
		return fmt.Errorf("adding traffic: %w", err)
	}
	if n.oper(from) != model.OperUp {
		return fmt.Errorf("adding traffic on %s: interface is not oper up", from)
	}
	peer, _ := n.cabling.Peer(from) // oper up implies a peer
	dst, err := n.lookup(peer)
	if err != nil {
		return fmt.Errorf("adding traffic: %w", err)
	}
	src.counters.OutOctets += octets
	src.counters.OutPackets += packets
	dst.counters.InOctets += octets
	dst.counters.InPackets += packets
	return nil
}

// trafficRate is a continuous flow out of one Interface, in bits and
// packets per second.
type trafficRate struct {
	bps, pps uint64
}

// SetTraffic makes Interface from continuously send Bps bits and Pps
// packets per second, applied by Run. It is an error if the
// Interface is not declared.
func (n *Network) SetTraffic(from model.InterfaceID, bps, pps uint64) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, err := n.lookup(from); err != nil {
		return fmt.Errorf("setting traffic: %w", err)
	}
	n.traffic[from] = trafficRate{bps: bps, pps: pps}
	return nil
}

// Run applies the traffic rates until ctx is done: every 100 ms it
// adds each rate's share of octets and packets, so a counter read
// over the rate window reports the rate. A flow whose Interface is
// not oper up stops, as a real flow would when its path breaks, and
// resumes when it is up again. Run is not re-entrant.
func (n *Network) Run(ctx context.Context) {
	const tick = 100 * time.Millisecond
	n.mu.Lock()
	rates := make(map[model.InterfaceID]trafficRate, len(n.traffic))
	maps.Copy(rates, n.traffic)
	n.mu.Unlock()
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ms := uint64(tick.Milliseconds())
			for from, r := range rates {
				// one tick's share of the rate, integral
				if err := n.AddTraffic(from, r.bps*ms/8/1000, r.pps*ms/1000); err != nil {
					continue // down for now; the flow resumes when it is up again
				}
			}
		}
	}
}

// AddCounters adds delta to an Interface's counters, field by field.
// delta.Time is ignored. Use it for counters AddTraffic does not
// cover, such as errors and discards.
func (n *Network) AddCounters(i model.InterfaceID, delta model.Counters) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	f, err := n.lookup(i)
	if err != nil {
		return fmt.Errorf("adding counters: %w", err)
	}
	c := &f.counters
	c.InOctets += delta.InOctets
	c.OutOctets += delta.OutOctets
	c.InPackets += delta.InPackets
	c.OutPackets += delta.OutPackets
	c.InErrors += delta.InErrors
	c.OutErrors += delta.OutErrors
	c.InDiscards += delta.InDiscards
	c.OutDiscards += delta.OutDiscards
	return nil
}

// ResetCounters sets an Interface's counters back to zero, as a port
// being recreated (for example by dynamic port breakout) or a counter
// wrapping does. The next sample is then lower than the one before
// it, which rate code must treat as a reset rather than as a negative
// or huge rate.
//
// An operator's counter clear is not such a case on SONiC:
// sonic-clear counters saves a snapshot that show subtracts, and
// leaves COUNTERS_DB, which the SONiC Driver reads, unchanged.
func (n *Network) ResetCounters(i model.InterfaceID) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	f, err := n.lookup(i)
	if err != nil {
		return fmt.Errorf("resetting counters: %w", err)
	}
	f.counters = model.Counters{}
	return nil
}

// ResetDeviceCounters sets every Interface's counters on a Device back
// to zero, as a Device restart does.
func (n *Network) ResetDeviceCounters(id model.DeviceID) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	ifs, ok := n.devices[id]
	if !ok {
		return fmt.Errorf("resetting counters: no such device %s", id)
	}
	for _, f := range ifs {
		f.counters = model.Counters{}
	}
	return nil
}

// SetNeighbor makes Interface i report nb over LLDP, whatever the
// cabling and oper state. nb.LocalInterface is set to i's name. The
// remote end need not exist in the Network, but it must be a valid
// InterfaceID, so that a mistake in a test fails loudly. The one
// exception is an empty RemoteDevice, which reports a neighbor the
// Driver cannot identify; RemoteInterface must still be set.
func (n *Network) SetNeighbor(i model.InterfaceID, nb driver.Neighbor) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, err := n.lookup(i); err != nil {
		return fmt.Errorf("setting neighbor: %w", err)
	}
	// An empty RemoteDevice is allowed: it is how a Driver reports a
	// neighbor it cannot identify.
	if nb.RemoteDevice != "" {
		if err := nb.Remote().Validate(); err != nil {
			return fmt.Errorf("setting neighbor of %s: %w", i, err)
		}
	} else if nb.RemoteInterface == "" {
		return fmt.Errorf("setting neighbor of %s: empty remote Interface", i)
	}
	nb.LocalInterface = i.Name
	n.overrides[i] = neighborOverride{report: &nb}
	return nil
}

// HideNeighbor makes Interface i report no LLDP neighbor. Hiding one
// end of an up Link gives a one-sided report.
func (n *Network) HideNeighbor(i model.InterfaceID) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, err := n.lookup(i); err != nil {
		return fmt.Errorf("hiding neighbor: %w", err)
	}
	n.overrides[i] = neighborOverride{}
	return nil
}

// ResetNeighbor undoes SetNeighbor or HideNeighbor, so Interface i
// again reports its neighbor from the cabling.
func (n *Network) ResetNeighbor(i model.InterfaceID) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.overrides, i)
}

// SetUnreachable makes every call on the Device's Drivers fail with
// driver.ErrUnreachable, or stop failing.
func (n *Network) SetUnreachable(id model.DeviceID, unreachable bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.devices[id]; !ok {
		return fmt.Errorf("setting unreachable: no such device %s", id)
	}
	if unreachable {
		n.unreachable[id] = true
	} else {
		delete(n.unreachable, id)
	}
	return nil
}

// Driver returns a new Driver for the Device.
func (n *Network) Driver(id model.DeviceID) (driver.Driver, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.devices[id]; !ok {
		return nil, fmt.Errorf("fake driver: no such device %s", id)
	}
	return &fakeDriver{net: n, id: id}, nil
}

// lookup returns the Interface. n.mu must be held.
func (n *Network) lookup(i model.InterfaceID) (*iface, error) {
	f, ok := n.devices[i.Device][i.Name]
	if !ok {
		return nil, fmt.Errorf("no such interface %s", i)
	}
	return f, nil
}

// oper derives an Interface's oper state. n.mu must be held.
func (n *Network) oper(i model.InterfaceID) model.OperState {
	f, err := n.lookup(i)
	if err != nil || f.cfg.Admin != model.AdminUp {
		return model.OperDown
	}
	l, ok := n.cabling.LinkAt(i)
	if !ok || n.linkDown[l] {
		return model.OperDown
	}
	peer, _ := l.Peer(i)
	p, err := n.lookup(peer)
	if err != nil || p.cfg.Admin != model.AdminUp {
		return model.OperDown
	}
	return model.OperUp
}

// check returns an error if the Device is unreachable. n.mu must be
// held.
func (n *Network) check(id model.DeviceID) error {
	if n.unreachable[id] {
		return fmt.Errorf("fake device %s: %w", id, driver.ErrUnreachable)
	}
	return nil
}

// The CONFIG_DB keys the write path uses, as SONiC holds them
// (doc/poc-notes/m4-vlan-check.md, question 3 and its addendum):
// they carry no device — one Redis is one switch — so each Device's
// emulation is its own map. The VLAN, its untagged members, the
// VLAN interface's prefixes, the bare keys the CLI maintained, and
// the port addresses the create takes and the delete puts back.
func vlanKey(vid int) string { return "VLAN|Vlan" + strconv.Itoa(vid) }
func memberKey(vid int, port model.InterfaceID) string {
	return "VLAN_MEMBER|Vlan" + strconv.Itoa(vid) + "|" + port.Name
}
func gatewayKey(vid int, prefix string) string {
	return "VLAN_INTERFACE|Vlan" + strconv.Itoa(vid) + "|" + prefix
}
func gatewayBareKey(vid int) string { return "VLAN_INTERFACE|Vlan" + strconv.Itoa(vid) }
func addressKey(port model.InterfaceID, prefix string) string {
	return "INTERFACE|" + port.Name + "|" + prefix
}

// portKey is the bare INTERFACE key: the port's router-interface
// entry, with no address in it.
func portKey(port model.InterfaceID) string { return "INTERFACE|" + port.Name }

// cfg returns one Device's CONFIG_DB emulation, creating it if needed.
// The caller holds the mutex.
func (n *Network) cfg(dev model.DeviceID) map[string]map[string]string {
	m, ok := n.config[dev]
	if !ok {
		m = map[string]map[string]string{}
		n.config[dev] = m
	}
	return m
}

// portHasAddress reports whether the port is still a router interface
// in the CONFIG_DB emulation: an address on it, or the bare key. The
// lab check proved why this matters: a VLAN member written onto a
// routed port half-applies — the key lands in every database and
// orchagent never creates the bridge port.
func (n *Network) portHasAddress(port model.InterfaceID) bool {
	db := n.cfg(port.Device)
	if _, ok := db[portKey(port)]; ok {
		return true
	}
	prefix := "INTERFACE|" + port.Name + "|"
	for k := range db {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// applyStep writes one plan step into the CONFIG_DB emulation. The
// caller holds the mutex. It mirrors internal/driver/sonic/apply.go.
func (n *Network) applyStep(s vnet.Step) error {
	db := n.cfg(s.Device)
	switch s.Kind {
	case vnet.StepRemoveAddress:
		delete(db, addressKey(s.Port, s.Prefix))
		// The bare key goes with the port's last address, the CLI's
		// end state (the addendum): it would keep the port a router
		// interface.
		prefix := "INTERFACE|" + s.Port.Name + "|"
		last := true
		for k := range db {
			if strings.HasPrefix(k, prefix) {
				last = false
				break
			}
		}
		if last {
			delete(db, portKey(s.Port))
		}
	case vnet.StepRestoreAddress:
		// Symmetric with remove: the bare key comes back with the
		// address (the addendum).
		db[portKey(s.Port)] = map[string]string{}
		db[addressKey(s.Port, s.Prefix)] = map[string]string{}
	case vnet.StepCreateVLAN:
		db[vlanKey(s.VLANID)] = map[string]string{"vlanid": strconv.Itoa(s.VLANID)}
	case vnet.StepAddMember:
		if n.portHasAddress(s.Port) {
			return fmt.Errorf("fake device: %s is still a router interface, a VLAN member on it would half-apply", s.Port)
		}
		db[memberKey(s.VLANID, s.Port)] = map[string]string{"tagging_mode": "untagged"}
	case vnet.StepRemoveMember:
		delete(db, memberKey(s.VLANID, s.Port))
	case vnet.StepAddGateway:
		// The bare key is what configures the gateway; the prefixed
		// key alone never lands (the addendum).
		db[gatewayBareKey(s.VLANID)] = map[string]string{}
		db[gatewayKey(s.VLANID, s.Prefix)] = map[string]string{}
	case vnet.StepRemoveGateway:
		delete(db, gatewayKey(s.VLANID, s.Prefix))
		delete(db, gatewayBareKey(s.VLANID))
	case vnet.StepDeleteVLAN:
		delete(db, vlanKey(s.VLANID))
	default:
		return fmt.Errorf("fake device: unknown step %q", s.Kind)
	}
	return nil
}

// observed reads one VLAN out of the Device's CONFIG_DB emulation,
// sorted the way the Driver contract sorts lists.
func (n *Network) observed(dev model.DeviceID, vid int) vnet.Observed {
	db := n.cfg(dev)
	prefix := "VLAN_MEMBER|Vlan" + strconv.Itoa(vid) + "|"
	gwPrefix := "VLAN_INTERFACE|Vlan" + strconv.Itoa(vid) + "|"
	ob := vnet.Observed{}
	if _, ok := db[vlanKey(vid)]; ok {
		ob.VLANExists = true
	}
	for k, fields := range db {
		switch {
		case strings.HasPrefix(k, prefix):
			if fields["tagging_mode"] != "untagged" {
				continue
			}
			// The key carries no device: the suffix is the port's
			// name on this Device.
			if name := strings.TrimPrefix(k, prefix); name != "" {
				m := model.InterfaceID{Device: dev, Name: name}
				ob.Members = append(ob.Members, m)
				ob.Propagated = append(ob.Propagated, m)
			}
		case strings.HasPrefix(k, gwPrefix):
			ob.Gateway = strings.TrimPrefix(k, gwPrefix)
		}
	}
	slices.SortFunc(ob.Members, model.InterfaceID.Compare)
	slices.SortFunc(ob.Propagated, model.InterfaceID.Compare)
	return ob
}

// addresses reads one Device's routed addresses out of its CONFIG_DB
// emulation, sorted the way the Driver contract sorts lists.
func (n *Network) addresses(dev model.DeviceID) map[string][]string {
	out := map[string][]string{}
	for k := range n.cfg(dev) {
		rest, ok := strings.CutPrefix(k, "INTERFACE|")
		if !ok {
			continue
		}
		name, prefix, ok := strings.Cut(rest, "|")
		if !ok || name == "" || prefix == "" {
			continue // "INTERFACE|<port>" carries no address
		}
		out[name] = append(out[name], prefix)
	}
	for _, ps := range out {
		slices.Sort(ps)
	}
	return out
}

// SetAddresses sets the routed addresses a port carries in the
// CONFIG_DB emulation — the bare router-interface key with them, as
// the switch holds it: the state a create's remove steps take and a
// delete puts back (issue #48). The Interface must exist, and each
// prefix must be a CIDR.
func (n *Network) SetAddresses(i model.InterfaceID, prefixes ...string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.check(i.Device); err != nil {
		return err
	}
	if _, ok := n.devices[i.Device][i.Name]; !ok {
		return fmt.Errorf("fake device %s has no Interface %s", i.Device, i.Name)
	}
	db := n.cfg(i.Device)
	for _, p := range prefixes {
		if _, _, err := net.ParseCIDR(p); err != nil {
			return fmt.Errorf("fake device %s: address %q is not a CIDR: %w", i.Device, p, err)
		}
		db[portKey(i)] = map[string]string{}
		db[addressKey(i, p)] = map[string]string{}
	}
	return nil
}
