package model

// The Virtual Network model: validation and the VLAN allocator, with
// the planted-case style util.test.mjs uses — exact values, and the
// refusals named.

import (
	"net"
	"strings"
	"testing"
)

// vnetFixture: leaf1 with two fabric ports (Ethernet0, Ethernet4,
// linked to spine1) and two host-facing ports (Ethernet8, Ethernet12,
// no Link). taken: the two host-port subnets the lab already holds.
func vnetFixture(t *testing.T) (*Topology, []string) {
	t.Helper()
	topo := NewTopology()
	for _, d := range []DeviceID{"leaf1", "spine1", "leaf2"} {
		if err := topo.AddDevice(d); err != nil {
			t.Fatal(err)
		}
	}
	ports := []InterfaceID{
		{Device: "leaf1", Name: "Ethernet0"}, {Device: "leaf1", Name: "Ethernet4"},
		{Device: "leaf1", Name: "Ethernet8"}, {Device: "leaf1", Name: "Ethernet12"},
		{Device: "spine1", Name: "Ethernet0"}, {Device: "spine1", Name: "Ethernet1"}, {Device: "leaf2", Name: "Ethernet8"},
	}
	for _, p := range ports {
		if err := topo.AddInterface(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, pair := range [][2]InterfaceID{
		{{Device: "leaf1", Name: "Ethernet0"}, {Device: "spine1", Name: "Ethernet0"}},
		{{Device: "leaf1", Name: "Ethernet4"}, {Device: "spine1", Name: "Ethernet1"}},
	} {
		l, err := NewLink(pair[0], pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if err := topo.AddLink(l); err != nil {
			t.Fatal(err)
		}
	}
	return topo, []string{"10.1.1.1/24", "10.1.2.1/24"}
}

func gw(t *testing.T, cidr string) string {
	t.Helper()
	if _, _, err := net.ParseCIDR(cidr); err != nil {
		t.Fatal(err)
	}
	return cidr
}

func validVN(t *testing.T) VirtualNetwork {
	return VirtualNetwork{
		Name:    "blue",
		Device:  "leaf1",
		VLANID:  100,
		Members: []InterfaceID{{Device: "leaf1", Name: "Ethernet8"}, {Device: "leaf1", Name: "Ethernet12"}},
		Gateway: gw(t, "10.1.100.1/24"),
	}
}

func TestValidateVirtualNetworkAcceptsTheScenario(t *testing.T) {
	topo, taken := vnetFixture(t)
	vn := validVN(t)
	if err := ValidateVirtualNetwork(vn, nil, topo, taken, nil); err != nil {
		t.Fatalf("the M4 scenario should validate: %v", err)
	}
}

func TestValidateVirtualNetworkRefusals(t *testing.T) {
	topo, taken := vnetFixture(t)
	base := validVN(t)
	cases := []struct {
		name string
		mut  func(v *VirtualNetwork)
		want string
	}{
		{"empty name", func(v *VirtualNetwork) { v.Name = "" }, "empty name"},
		{"empty device", func(v *VirtualNetwork) { v.Device = "" }, "empty device"},
		{"no members", func(v *VirtualNetwork) { v.Members = nil }, "no members"},
		{"VLAN too high", func(v *VirtualNetwork) { v.VLANID = 4095 }, "want 2..4094"},
		{"VLAN negative", func(v *VirtualNetwork) { v.VLANID = -1 }, "want 2..4094"},
		{"member on another Device", func(v *VirtualNetwork) {
			v.Members = append(v.Members, InterfaceID{Device: "leaf2", Name: "Ethernet8"})
		}, "one Device"},
		{"member not in topology", func(v *VirtualNetwork) {
			v.Members = append(v.Members, InterfaceID{Device: "leaf1", Name: "Ethernet99"})
		}, "not in the Intended topology"},
		{"member on a fabric Link", func(v *VirtualNetwork) { v.Members = []InterfaceID{{Device: "leaf1", Name: "Ethernet0"}} }, "not host-facing"},
		{"gateway outside 10/8", func(v *VirtualNetwork) { v.Gateway = gw(t, "192.168.1.1/24") }, "outside 10.0.0.0/8"},
		{"gateway overlaps an in-use subnet", func(v *VirtualNetwork) { v.Gateway = gw(t, "10.1.1.0/24") }, "overlaps the in-use subnet"},
	}
	for _, c := range cases {
		vn := base
		vn.Members = append([]InterfaceID{}, base.Members...)
		c.mut(&vn)
		err := ValidateVirtualNetwork(vn, nil, topo, taken, nil)
		if err == nil {
			t.Errorf("%s: want a refusal, got nil", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %q, want it to say %q", c.name, err, c.want)
		}
	}
}

func TestValidateVirtualNetworkUniqueness(t *testing.T) {
	topo, taken := vnetFixture(t)
	blue := validVN(t)
	// The same VLAN on the same Device is taken; on another Device it
	// is not; an overlapping gateway is, whatever the VLAN.
	// The same VLAN on another Device is free: VLAN IDs are unique
	// per Device, so leaf2 may hold 100 while leaf1 holds it.
	other := VirtualNetwork{
		Name:    "red",
		Device:  "leaf2",
		VLANID:  100,
		Members: []InterfaceID{{Device: "leaf2", Name: "Ethernet8"}},
		Gateway: gw(t, "10.1.101.1/24"),
	}
	if err := ValidateVirtualNetwork(other, []VirtualNetwork{blue}, topo, taken, nil); err != nil {
		t.Fatalf("same VLAN on another Device should be free: %v", err)
	}
	// The same VLAN on the same Device is taken. blue here holds
	// only Ethernet8, and red takes Ethernet12: a member another
	// network holds is its own refusal, and it fires first.
	blueOne := validVN(t)
	blueOne.Members = []InterfaceID{{Device: "leaf1", Name: "Ethernet8"}}
	other.Device = "leaf1"
	other.Members = []InterfaceID{{Device: "leaf1", Name: "Ethernet12"}}
	err := ValidateVirtualNetwork(other, []VirtualNetwork{blueOne}, topo, taken, nil)
	if err == nil || !strings.Contains(err.Error(), "already taken") {
		t.Fatalf("duplicate VLAN on one Device: got %v", err)
	}
	// A free VLAN still refuses a gateway overlapping another's.
	other.VLANID = 200
	other.Gateway = gw(t, "10.1.100.128/25")
	err = ValidateVirtualNetwork(other, []VirtualNetwork{blueOne}, topo, taken, nil)
	if err == nil {
		t.Fatal("a free VLAN should still refuse an overlapping gateway, got nil")
	}
	// A member another network already holds is refused, naming the
	// holder (review round 1, F4).
	other.VLANID = 300
	other.Gateway = ""
	other.Members = []InterfaceID{{Device: "leaf1", Name: "Ethernet8"}}
	err = ValidateVirtualNetwork(other, []VirtualNetwork{blueOne}, topo, taken, nil)
	if err == nil || !strings.Contains(err.Error(), `already belongs to "blue"`) {
		t.Fatalf("a held member should be refused by name: got %v", err)
	}
	// A duplicated member is refused (F8), and so are the name
	// shapes the URL and the map cannot carry (F12).
	dup := validVN(t)
	dup.Members = append(append([]InterfaceID{}, dup.Members...), dup.Members[0])
	if err := ValidateVirtualNetwork(dup, nil, topo, taken, nil); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("a duplicated member: got %v", err)
	}
	long := validVN(t)
	long.Name = strings.Repeat("x", MaxNameLen+1)
	if err := ValidateVirtualNetwork(long, nil, topo, taken, nil); err == nil {
		t.Fatal("an over-long name should be refused")
	}
	slashy := validVN(t)
	slashy.Name = "a/b"
	if err := ValidateVirtualNetwork(slashy, nil, topo, taken, nil); err == nil {
		t.Fatal("a name with a slash should be refused")
	}
}

func TestAllocateVLANID(t *testing.T) {
	topo, _ := vnetFixture(t)
	_ = topo
	set := []VirtualNetwork{
		{Name: "blue", Device: "leaf1", VLANID: 1},
		{Name: "red", Device: "leaf2", VLANID: 2},
	}
	// Per-Device uniqueness: leaf1 holds 1, leaf2 holds 2, so leaf1's
	// smallest free is 2 — the same ID leaf2 holds, which is legal.
	id, err := AllocateVLANID("leaf1", set)
	if err != nil || id != 2 {
		t.Fatalf("leaf1: got %d, %v; want 2 (only 1 is taken there)", id, err)
	}
	id, err = AllocateVLANID("leaf3", set)
	if err != nil || id != MinVLANID {
		t.Fatalf("leaf3: got %d, %v; want %d (nothing taken there)", id, err, MinVLANID)
	}
	full := []VirtualNetwork{}
	for i := 1; i <= MaxVLANID; i++ {
		full = append(full, VirtualNetwork{Name: "n", Device: "leaf1", VLANID: i})
	}
	if _, err = AllocateVLANID("leaf1", full); err == nil {
		t.Fatal("a full Device should refuse an allocation")
	}
}
