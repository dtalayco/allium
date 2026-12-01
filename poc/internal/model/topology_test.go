package model_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/dtalayco/allium/poc/internal/model"
)

// spineLeaf builds the POC's initial lab shape (doc/poc.md, G-1):
// spines spine1..spineS, leaves leaf1..leafL, one host per leaf.
// Leaf i connects to spine j on leaf Ethernet(4*(j-1)) and spine
// Ethernet(4*(i-1)); host i connects to leaf i on Ethernet(4*S).
func spineLeaf(t *testing.T, spines, leaves int) *model.Topology {
	t.Helper()
	topo := model.NewTopology()
	for i := 1; i <= leaves; i++ {
		leaf := fmt.Sprintf("leaf%d", i)
		for j := 1; j <= spines; j++ {
			spine := fmt.Sprintf("spine%d", j)
			l := mustLink(t,
				ifc(leaf, fmt.Sprintf("Ethernet%d", 4*(j-1))),
				ifc(spine, fmt.Sprintf("Ethernet%d", 4*(i-1))))
			if err := topo.AddLink(l); err != nil {
				t.Fatalf("AddLink: %v", err)
			}
		}
		host := fmt.Sprintf("host%d", i)
		l := mustLink(t, ifc(host, "eth1"), ifc(leaf, fmt.Sprintf("Ethernet%d", 4*spines)))
		if err := topo.AddLink(l); err != nil {
			t.Fatalf("AddLink: %v", err)
		}
	}
	return topo
}

func TestBuildSpineLeaf(t *testing.T) {
	topo := spineLeaf(t, 2, 4)

	if got := len(topo.Devices()); got != 2+4+4 {
		t.Errorf("len(Devices()) = %d, want 10", got)
	}
	if got := len(topo.Links()); got != 2*4+4 {
		t.Errorf("len(Links()) = %d, want 12", got)
	}

	spine, ok := topo.Device("spine1")
	if !ok {
		t.Fatal("spine1 missing")
	}
	wantIfs := []string{"Ethernet0", "Ethernet12", "Ethernet4", "Ethernet8"}
	if !slices.Equal(spine.Interfaces, wantIfs) {
		t.Errorf("spine1 Interfaces = %v, want %v", spine.Interfaces, wantIfs)
	}
	if got := len(topo.LinksOf("spine1")); got != 4 {
		t.Errorf("len(LinksOf(spine1)) = %d, want 4", got)
	}
	if got := len(topo.LinksOf("leaf2")); got != 3 {
		t.Errorf("len(LinksOf(leaf2)) = %d, want 3", got)
	}

	// Every Link's ends find the Link and each other.
	for _, l := range topo.Links() {
		for _, end := range l.Ends() {
			if !topo.HasInterface(end) {
				t.Errorf("%s: end %s not in topology", l, end)
			}
			if got, ok := topo.LinkAt(end); !ok || got != l {
				t.Errorf("LinkAt(%s) = %v, %v; want %v", end, got, ok, l)
			}
		}
	}

	if !slices.IsSortedFunc(topo.Links(), model.Link.Compare) {
		t.Error("Links() not sorted")
	}
	if !slices.IsSorted(topo.Devices()) {
		t.Error("Devices() not sorted")
	}
}

func TestTopologyLookups(t *testing.T) {
	topo := spineLeaf(t, 2, 4)
	leaf3Up := ifc("leaf3", "Ethernet4") // to spine2
	spine2Down := ifc("spine2", "Ethernet8")

	if p, ok := topo.Peer(leaf3Up); !ok || p != spine2Down {
		t.Errorf("Peer(%s) = %s, %v; want %s", leaf3Up, p, ok, spine2Down)
	}
	if p, ok := topo.Peer(spine2Down); !ok || p != leaf3Up {
		t.Errorf("Peer(%s) = %s, %v; want %s", spine2Down, p, ok, leaf3Up)
	}
	if !topo.HasLink(mustLink(t, spine2Down, leaf3Up)) {
		t.Error("HasLink(spine2–leaf3) = false, want true")
	}

	missing := []struct {
		name string
		ok   bool
	}{
		{"HasDevice(spine9)", topo.HasDevice("spine9")},
		{"HasInterface(leaf1:Ethernet99)", topo.HasInterface(ifc("leaf1", "Ethernet99"))},
		{"HasInterface(nodev:Ethernet0)", topo.HasInterface(ifc("nodev", "Ethernet0"))},
		{"HasLink(leaf1–leaf2)", topo.HasLink(mustLink(t, ifc("leaf1", "Ethernet0"), ifc("leaf2", "Ethernet0")))},
		{"HasLink(zero)", topo.HasLink(model.Link{})},
	}
	for _, m := range missing {
		if m.ok {
			t.Errorf("%s = true, want false", m.name)
		}
	}
	if _, ok := topo.Device("spine9"); ok {
		t.Error("Device(spine9) found")
	}
	if _, ok := topo.LinkAt(ifc("leaf1", "Ethernet99")); ok {
		t.Error("LinkAt(leaf1:Ethernet99) found")
	}
	if _, ok := topo.Peer(ifc("leaf1", "Ethernet99")); ok {
		t.Error("Peer(leaf1:Ethernet99) found")
	}
	if got := topo.LinksOf("spine9"); len(got) != 0 {
		t.Errorf("LinksOf(spine9) = %v, want none", got)
	}
}

func TestDeviceReturnsCopy(t *testing.T) {
	topo := spineLeaf(t, 1, 1)
	d, _ := topo.Device("leaf1")
	d.Interfaces[0] = "changed"
	d2, _ := topo.Device("leaf1")
	if d2.Interfaces[0] == "changed" {
		t.Error("modifying a returned Device changed the Topology")
	}
}

func TestAddIdempotent(t *testing.T) {
	topo := model.NewTopology()
	l := mustLink(t, ifc("a", "e0"), ifc("b", "e0"))
	for range 2 {
		if err := topo.AddDevice("a"); err != nil {
			t.Fatalf("AddDevice: %v", err)
		}
		if err := topo.AddInterface(ifc("a", "e0")); err != nil {
			t.Fatalf("AddInterface: %v", err)
		}
		if err := topo.AddLink(l); err != nil {
			t.Fatalf("AddLink: %v", err)
		}
		// The same Link given in the other order is the same Link.
		if err := topo.AddLink(mustLink(t, ifc("b", "e0"), ifc("a", "e0"))); err != nil {
			t.Fatalf("AddLink reversed: %v", err)
		}
	}
	if got := topo.Links(); len(got) != 1 || got[0] != l {
		t.Errorf("Links() = %v, want [%v]", got, l)
	}
	if d, _ := topo.Device("a"); len(d.Interfaces) != 1 {
		t.Errorf("a Interfaces = %v, want [e0]", d.Interfaces)
	}
}

func TestAddLinkConflict(t *testing.T) {
	topo := model.NewTopology()
	first := mustLink(t, ifc("a", "e0"), ifc("b", "e0"))
	if err := topo.AddLink(first); err != nil {
		t.Fatalf("AddLink: %v", err)
	}
	// c:e0 is new, but a:e0 is already in a Link.
	conflict := mustLink(t, ifc("c", "e0"), ifc("a", "e0"))
	if err := topo.AddLink(conflict); err == nil {
		t.Fatal("AddLink with an Interface already in another Link succeeded")
	}
	// The failed add left nothing behind.
	if topo.HasDevice("c") {
		t.Error("failed AddLink added Device c")
	}
	if got := topo.Links(); len(got) != 1 || got[0] != first {
		t.Errorf("Links() = %v, want [%v]", got, first)
	}
}

func TestAddErrors(t *testing.T) {
	topo := model.NewTopology()
	if err := topo.AddDevice(""); err == nil {
		t.Error("AddDevice(\"\") succeeded")
	}
	if err := topo.AddInterface(ifc("a", "")); err == nil {
		t.Error("AddInterface with empty name succeeded")
	}
	if err := topo.AddInterface(ifc("", "e0")); err == nil {
		t.Error("AddInterface with empty device succeeded")
	}
	if err := topo.AddLink(model.Link{}); err == nil {
		t.Error("AddLink(zero) succeeded")
	}
	if len(topo.Devices()) != 0 {
		t.Errorf("Devices() = %v after failed adds, want none", topo.Devices())
	}
}

func TestLoopbackLinkOnOneDevice(t *testing.T) {
	topo := model.NewTopology()
	l := mustLink(t, ifc("leaf1", "Ethernet0"), ifc("leaf1", "Ethernet4"))
	if err := topo.AddLink(l); err != nil {
		t.Fatalf("AddLink: %v", err)
	}
	if got := topo.LinksOf("leaf1"); len(got) != 1 {
		t.Errorf("LinksOf(leaf1) = %v, want one Link", got)
	}
}

func TestZeroTopologyIsUsable(t *testing.T) {
	t.Run("reads", func(t *testing.T) {
		var topo model.Topology
		if len(topo.Devices()) != 0 || len(topo.Links()) != 0 {
			t.Error("zero Topology is not empty")
		}
		if topo.HasDevice("a") || topo.HasInterface(ifc("a", "e0")) {
			t.Error("zero Topology has a Device or Interface")
		}
	})
	t.Run("AddDevice", func(t *testing.T) {
		var topo model.Topology
		if err := topo.AddDevice("a"); err != nil {
			t.Fatalf("AddDevice: %v", err)
		}
		if !topo.HasDevice("a") {
			t.Error("Device a missing")
		}
	})
	t.Run("AddInterface", func(t *testing.T) {
		var topo model.Topology
		if err := topo.AddInterface(ifc("a", "e0")); err != nil {
			t.Fatalf("AddInterface: %v", err)
		}
		if !topo.HasInterface(ifc("a", "e0")) {
			t.Error("Interface a:e0 missing")
		}
	})
	t.Run("AddLink", func(t *testing.T) {
		var topo model.Topology
		l := mustLink(t, ifc("a", "e0"), ifc("b", "e0"))
		if err := topo.AddLink(l); err != nil {
			t.Fatalf("AddLink: %v", err)
		}
		if !topo.HasLink(l) {
			t.Error("Link missing")
		}
	})
	t.Run("field of a struct", func(t *testing.T) {
		var holder struct{ Topo model.Topology }
		if err := holder.Topo.AddLink(mustLink(t, ifc("a", "e0"), ifc("b", "e0"))); err != nil {
			t.Fatalf("AddLink: %v", err)
		}
	})
}
