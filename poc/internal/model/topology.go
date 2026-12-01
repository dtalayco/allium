package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Device is a Device as seen in one Topology: its identity and the
// names of its Interfaces, sorted.
type Device struct {
	ID         DeviceID `json:"id"`
	Interfaces []string `json:"interfaces"`
}

// Topology is the structure of a network: Devices, their Interfaces,
// and the Links between Interfaces. Intended State and Discovered
// State are each held as a Topology.
//
// Each Interface is an end of at most one Link. The zero value is an
// empty Topology, ready to use. Read methods also accept a nil
// *Topology and treat it as empty; Add methods on a nil *Topology
// return an error.
//
// A Topology only grows: there is no way to remove a Device,
// Interface or Link, or to move an Interface to a different Link.
// To track a network that changes, such as Discovered State as Links
// flap or are recabled, build a new Topology on each pass (for
// example, each LLDP discovery pass) and replace the old one. Treat a
// Topology as an immutable snapshot once it has been published to
// other goroutines; readers can then use it without locking, and only
// the swap needs synchronization.
type Topology struct {
	devices map[DeviceID]map[string]struct{}
	links   map[InterfaceID]Link // both ends of each Link
}

var errNilTopology = errors.New("nil *Topology")

// devs and lnks return t's maps, or nil if t is nil, so that read
// methods treat a nil *Topology as empty.
func (t *Topology) devs() map[DeviceID]map[string]struct{} {
	if t == nil {
		return nil
	}
	return t.devices
}

func (t *Topology) lnks() map[InterfaceID]Link {
	if t == nil {
		return nil
	}
	return t.links
}

// NewTopology returns an empty Topology. It is equivalent to
// new(Topology).
func NewTopology() *Topology {
	return &Topology{}
}

// AddDevice adds a Device with no Interfaces. Adding a Device that is
// already present does nothing.
func (t *Topology) AddDevice(id DeviceID) error {
	if t == nil {
		return fmt.Errorf("adding device %q: %w", id, errNilTopology)
	}
	if id == "" {
		return errors.New("adding device: empty ID")
	}
	if t.devices == nil {
		t.devices = make(map[DeviceID]map[string]struct{})
	}
	if _, ok := t.devices[id]; !ok {
		t.devices[id] = make(map[string]struct{})
	}
	return nil
}

// AddInterface adds an Interface, adding its Device if needed. Adding
// an Interface that is already present does nothing.
func (t *Topology) AddInterface(i InterfaceID) error {
	if err := i.Validate(); err != nil {
		return fmt.Errorf("adding interface: %w", err)
	}
	if err := t.AddDevice(i.Device); err != nil {
		return fmt.Errorf("adding interface %s: %w", i, err)
	}
	t.devices[i.Device][i.Name] = struct{}{}
	return nil
}

// AddLink adds a Link, adding its Interfaces and Devices if needed.
// Adding a Link that is already present does nothing. It is an error
// if either end is already an end of a different Link; the Topology
// is unchanged in that case.
func (t *Topology) AddLink(l Link) error {
	if t == nil {
		return fmt.Errorf("adding link %s: %w", l, errNilTopology)
	}
	if l == (Link{}) {
		return errors.New("adding link: zero Link")
	}
	for _, end := range l.Ends() {
		if have, ok := t.links[end]; ok && have != l {
			return fmt.Errorf("adding link %s: %s is already in link %s", l, end, have)
		}
	}
	if t.links == nil {
		t.links = make(map[InterfaceID]Link)
	}
	for _, end := range l.Ends() {
		if err := t.AddInterface(end); err != nil {
			return fmt.Errorf("adding link %s: %w", l, err)
		}
		t.links[end] = l
	}
	return nil
}

// HasDevice reports whether the Device is present.
func (t *Topology) HasDevice(id DeviceID) bool {
	_, ok := t.devs()[id]
	return ok
}

// Device returns the Device with the given ID.
func (t *Topology) Device(id DeviceID) (Device, bool) {
	ifs, ok := t.devs()[id]
	if !ok {
		return Device{}, false
	}
	return Device{ID: id, Interfaces: slices.Sorted(maps.Keys(ifs))}, true
}

// Devices returns the IDs of all Devices, sorted.
func (t *Topology) Devices() []DeviceID {
	return slices.Sorted(maps.Keys(t.devs()))
}

// HasInterface reports whether the Interface is present.
func (t *Topology) HasInterface(i InterfaceID) bool {
	ifs, ok := t.devs()[i.Device]
	if !ok {
		return false
	}
	_, ok = ifs[i.Name]
	return ok
}

// HasLink reports whether the Link is present.
func (t *Topology) HasLink(l Link) bool {
	have, ok := t.lnks()[l.a]
	return ok && have == l
}

// LinkAt returns the Link that has i as an end.
func (t *Topology) LinkAt(i InterfaceID) (Link, bool) {
	l, ok := t.lnks()[i]
	return l, ok
}

// Peer returns the Interface at the other end of the Link on i.
func (t *Topology) Peer(i InterfaceID) (InterfaceID, bool) {
	l, ok := t.lnks()[i]
	if !ok {
		return InterfaceID{}, false
	}
	return l.Peer(i)
}

// Links returns all Links, sorted by Link.Compare.
func (t *Topology) Links() []Link {
	seen := make(map[Link]struct{}, len(t.lnks())/2)
	for _, l := range t.lnks() {
		seen[l] = struct{}{}
	}
	return slices.SortedFunc(maps.Keys(seen), Link.Compare)
}

// LinksOf returns the Links with an end on the Device, sorted by
// Link.Compare.
func (t *Topology) LinksOf(id DeviceID) []Link {
	var out []Link
	for name := range t.devs()[id] {
		if l, ok := t.lnks()[InterfaceID{Device: id, Name: name}]; ok {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, Link.Compare)
	// A Link with both ends on this Device appears twice.
	return slices.Compact(out)
}
