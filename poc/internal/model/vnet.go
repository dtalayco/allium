package model

// VirtualNetwork is M4's Intended State: a VLAN-backed network on one
// Device, the POC's first write path. It is data — the controller
// computes a plan from it, shows the plan, and only then writes to the
// switch (issue #44). VLAN membership is a local property in
// doc/model/composition.md's terms: everything here lives on one
// Device, and spanning leaves would make it a link contract (M6).

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
)

// MaxNameLen is the longest a Virtual Network's name may be. The name
// becomes a URL path segment and a label on the map; a wall of text
// in either is not a name (review round 1, F12).
const MaxNameLen = 64

// InterfaceAddress is one prefix on one Interface, as the switch
// holds it in its INTERFACE table: the key carries the host address
// and the prefix length ("10.1.1.1/24"), so the model keeps the CIDR
// string and not a normalized network.
type InterfaceAddress struct {
	Iface  InterfaceID `json:"iface"`
	Prefix string      `json:"prefix"`
}

// VirtualNetwork names a VLAN on one Device. VLANID 0 means "not
// allocated yet": the caller asks AllocateVLANID and stores the
// result. Members are host-facing Interfaces (they carry no fabric
// Link), all on Device. Gateway is the VLAN interface's prefix,
// optional; the lab's scenario gives 10.1.100.1/24.
//
// Taken holds the addresses the create took from the member ports,
// recorded when the apply landed: deleting the network puts them
// back, and nothing else knows what the ports held before (issue
// #45's delete plan, and doc/poc.md's "deleting blue restores the
// previous addressing").
type VirtualNetwork struct {
	Name    string             `json:"name"`
	Device  DeviceID           `json:"device"`
	VLANID  int                `json:"vlan_id"`
	Members []InterfaceID      `json:"members"`
	Gateway string             `json:"gateway,omitempty"`
	Taken   []InterfaceAddress `json:"taken,omitempty"`
}

// MinVLANID is the bottom of the VLAN range the controller allocates
// from and accepts. SONiC's range is 1..4094, but VLAN 1 is the
// bridge's default VLAN, and the lab image's vlanmgrd cannot manage
// it cleanly: deleting Vlan1 always fails (bridge vlan del vid 1 is
// not supported), and the failed delete jams every later VLAN event
// until vlanmgrd restarts (doc/poc-notes/m4-vlan-check.md, the
// addendum). Allocation starts at 2, and validation refuses 1.
const MinVLANID = 2

// MaxVLANID is the top of the VLAN range a switch can hold. SONiC
// takes 1 through 4094; 0 is reserved as "allocate" in this model and
// is not a legal VLAN ID on a switch.
const MaxVLANID = 4094

// ten is the pool the lab advertises: a Virtual Network's gateway must
// sit inside it, so the fabric routes to it without extra config
// (doc/poc-notes/m4-vlan-check.md, question 2).
var ten = &net.IPNet{IP: net.IPv4(10, 0, 0, 0), Mask: net.CIDRMask(8, 32)}

// subnetsOverlap reports whether two CIDR prefixes share any
// address. A non-empty intersection always puts one prefix's network
// address inside the other.
func subnetsOverlap(a, b string) bool {
	_, na, err := net.ParseCIDR(a)
	if err != nil {
		return false
	}
	_, nb, err := net.ParseCIDR(b)
	if err != nil {
		return false
	}
	return na.Contains(nb.IP) || nb.Contains(na.IP)
}

// ValidateVirtualNetwork reports why vn cannot be Intended State.
// The set is every other Virtual Network the controller holds, the
// topology is the Intended topology (members must exist there and be
// host-facing: no Link at all, or a Link whose peer is a Host — a
// fabric Link between two switches disqualifies a member), taken is
// every subnet already in use on the fabric (switch-port addresses
// and other gateways), and hosts names the Host Devices, which the
// topology does not mark on its own. A gateway that overlaps a taken
// subnet is not allocatable. A member belongs to at most one network
// in the set and is listed once; the name is at most MaxNameLen
// characters and carries no "/" (review round 1, F4, F8, F12).
func ValidateVirtualNetwork(vn VirtualNetwork, set []VirtualNetwork, topo *Topology, taken []string, hosts []DeviceID) error {
	if vn.Name == "" {
		return errors.New("virtual network has empty name")
	}
	if len(vn.Name) > MaxNameLen {
		return fmt.Errorf("virtual network name is %d characters, the limit is %d", len(vn.Name), MaxNameLen)
	}
	if strings.Contains(vn.Name, "/") {
		return fmt.Errorf("virtual network name %q contains %q: the name is a URL path segment", vn.Name, "/")
	}
	if vn.Device == "" {
		return fmt.Errorf("virtual network %q has empty device", vn.Name)
	}
	if len(vn.Members) == 0 {
		return fmt.Errorf("virtual network %q has no members", vn.Name)
	}
	if vn.VLANID != 0 && (vn.VLANID < MinVLANID || vn.VLANID > MaxVLANID) {
		return fmt.Errorf("virtual network %q has VLAN ID %d, want %d..%d or 0 to allocate", vn.Name, vn.VLANID, MinVLANID, MaxVLANID)
	}
	for _, m := range vn.Members {
		if m.Device != vn.Device {
			return fmt.Errorf("virtual network %q is on %s but member %s is on %s: M4 holds one Device", vn.Name, vn.Device, m, m.Device)
		}
		if topo == nil || !topo.HasInterface(m) {
			return fmt.Errorf("virtual network %q member %s is not in the Intended topology", vn.Name, m)
		}
		if peer, ok := topo.Peer(m); ok {
			if !isHost(peer.Device, hosts) {
				return fmt.Errorf("virtual network %q member %s is on a fabric Link, not host-facing", vn.Name, m)
			}
		}
	}
	// A member belongs to one network (review round 1, F4): a second
	// network taking the same port would write a second untagged
	// membership, and deleting the first would put an address back on
	// a port that is still a member. A duplicated member never reads
	// applied either (F8): the plan would add it twice and the
	// switch deduplicates.
	seen := map[InterfaceID]bool{}
	for _, m := range vn.Members {
		if seen[m] {
			return fmt.Errorf("virtual network %q lists member %s twice", vn.Name, m)
		}
		seen[m] = true
		for _, o := range set {
			if o.Name != vn.Name && slices.Contains(o.Members, m) {
				return fmt.Errorf("virtual network %q member %s already belongs to %q", vn.Name, m, o.Name)
			}
		}
	}
	if vn.VLANID != 0 {
		for _, o := range set {
			if o.Name != vn.Name && o.Device == vn.Device && o.VLANID == vn.VLANID {
				return fmt.Errorf("VLAN ID %d is already taken on %s by %q", vn.VLANID, vn.Device, o.Name)
			}
		}
	}
	if vn.Gateway != "" {
		_, gwNet, err := net.ParseCIDR(vn.Gateway)
		if err != nil {
			return fmt.Errorf("virtual network %q gateway %q is not a CIDR prefix", vn.Name, vn.Gateway)
		}
		if !ten.Contains(gwNet.IP) {
			return fmt.Errorf("virtual network %q gateway %s is outside 10.0.0.0/8", vn.Name, vn.Gateway)
		}
		for _, o := range set {
			if o.Name != vn.Name && o.Gateway != "" && subnetsOverlap(o.Gateway, vn.Gateway) {
				return fmt.Errorf("virtual network %q gateway %s overlaps %q's gateway %s", vn.Name, vn.Gateway, o.Name, o.Gateway)
			}
		}
		for _, t := range taken {
			if subnetsOverlap(t, vn.Gateway) {
				return fmt.Errorf("virtual network %q gateway %s overlaps the in-use subnet %s", vn.Name, vn.Gateway, t)
			}
		}
	}
	return nil
}

// isHost reports whether d is one of the Host Devices.
func isHost(d DeviceID, hosts []DeviceID) bool {
	for _, h := range hosts {
		if h == d {
			return true
		}
	}
	return false
}

// AllocateVLANID returns the smallest VLAN ID on device that no
// Virtual Network in set already holds there, starting at MinVLANID.
// VLAN IDs are unique per Device, so another Device's VLAN does not
// block one here.
func AllocateVLANID(device DeviceID, set []VirtualNetwork) (int, error) {
	used := map[int]bool{}
	for _, o := range set {
		if o.Device == device && o.VLANID != 0 {
			used[o.VLANID] = true
		}
	}
	for id := MinVLANID; id <= MaxVLANID; id++ {
		if !used[id] {
			return id, nil
		}
	}
	return 0, fmt.Errorf("no free VLAN ID on %s: %d..%d are all taken", device, MinVLANID, MaxVLANID)
}
