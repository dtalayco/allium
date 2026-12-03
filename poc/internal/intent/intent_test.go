package intent_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/dtalayco/allium/poc/internal/discovery"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/fake"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/model"
)

// spine-leaf-2x4.yml is the topology.yml that sonic-lab's tgen
// generates for make topo-up (tgen -s 2 -l 4 -h 1). The fake Driver's
// fixture is cabled the same way, without hosts.
const (
	labFile     = "testdata/spine-leaf-2x4.yml"
	fakeFixture = "../driver/fake/testdata/spine-leaf-2x4.yaml"
)

func ifc(dev, name string) model.InterfaceID {
	return model.InterfaceID{Device: model.DeviceID(dev), Name: name}
}

func link(t *testing.T, x, y model.InterfaceID) model.Link {
	t.Helper()
	l, err := model.NewLink(x, y)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func loadLab(t *testing.T) *intent.SonicLab {
	t.Helper()
	lab, err := intent.LoadSonicLab(labFile)
	if err != nil {
		t.Fatal(err)
	}
	return lab
}

func TestLoadSonicLab(t *testing.T) {
	lab := loadLab(t)
	wantSwitches := []model.DeviceID{"leaf1", "leaf2", "leaf3", "leaf4", "spine1", "spine2"}
	if !reflect.DeepEqual(lab.Switches, wantSwitches) {
		t.Errorf("Switches = %v", lab.Switches)
	}
	if want := []model.DeviceID{"host1", "host2", "host3", "host4"}; !reflect.DeepEqual(lab.Hosts, want) {
		t.Errorf("Hosts = %v", lab.Hosts)
	}
	if n := len(lab.Topology.Links()); n != 12 {
		t.Errorf("%d Links, want 12 (8 switch, 4 host)", n)
	}
	for _, l := range []model.Link{
		link(t, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet0")),
		link(t, ifc("spine2", "Ethernet12"), ifc("leaf4", "Ethernet4")),
		link(t, ifc("leaf1", "Ethernet8"), ifc("host1", "Ethernet0")),
	} {
		if !lab.Topology.HasLink(l) {
			t.Errorf("Link %s missing", l)
		}
	}
	if d, _ := lab.Topology.Device("spine1"); len(d.Interfaces) != 4 {
		t.Errorf("spine1 = %+v, want 4 Interfaces", d)
	}
}

func TestParseSonicLabErrors(t *testing.T) {
	const devices = `
topology:
  switches:
    s1: {ports: {Ethernet0: {}, Ethernet4: {}}}
    s2: {ports: {Ethernet0: {}}}
  hosts:
    h1: {ports: {Ethernet0: {}}}
`
	cases := map[string]string{
		"not yaml":          "topology: [",
		"one endpoint":      devices + "  links:\n    - endpoints: [{device: s1-linux, port: Ethernet0}]\n",
		"unlisted port":     devices + "  links:\n    - endpoints: [{device: s1-linux, port: Ethernet8}, {device: s2-linux, port: Ethernet0}]\n",
		"unknown device":    devices + "  links:\n    - endpoints: [{device: s9-linux, port: Ethernet0}, {device: s2-linux, port: Ethernet0}]\n",
		"port on two links": devices + "  links:\n    - endpoints: [{device: s1-linux, port: Ethernet0}, {device: s2-linux, port: Ethernet0}]\n    - endpoints: [{device: s1-linux, port: Ethernet0}, {device: h1, port: Ethernet0}]\n",
		"self link":         devices + "  links:\n    - endpoints: [{device: s1-linux, port: Ethernet0}, {device: s1-linux, port: Ethernet0}]\n",
		"switch and host":   "topology:\n  switches: {x: {ports: {}}}\n  hosts: {x: {ports: {}}}\n",
		"empty port name":   "topology:\n  switches: {x: {ports: {\"\": {}}}}\n",
		"empty host port":   "topology:\n  hosts: {x: {ports: {\"\": {}}}}\n",
	}
	for name, y := range cases {
		if _, err := intent.ParseSonicLab([]byte(y)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := intent.ParseSonicLab([]byte(devices + "  links:\n    - endpoints: [{device: s1-linux, port: Ethernet4}, {device: h1, port: Ethernet0}]\n")); err != nil {
		t.Errorf("valid host link: %v", err)
	}
	if _, err := intent.LoadSonicLab("testdata/missing.yml"); err == nil {
		t.Error("LoadSonicLab(missing): no error")
	}
}

// discover runs discovery over the fake network.
func discover(t *testing.T, n *fake.Network) *discovery.Result {
	t.Helper()
	var drivers []driver.Driver
	for _, id := range n.Devices() {
		d, err := n.Driver(id)
		if err != nil {
			t.Fatal(err)
		}
		drivers = append(drivers, d)
	}
	reports, errs := discovery.Collect(context.Background(), drivers)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	res, err := discovery.Build(reports)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// compare runs discovery on n and compares it with the lab's intent.
func compare(t *testing.T, n *fake.Network) []intent.Discrepancy {
	t.Helper()
	lab := loadLab(t)
	res := discover(t, n)
	return intent.Compare(lab.Topology, res.Topology, res.Operational, lab.Switches)
}

func loadFake(t *testing.T) *fake.Network {
	t.Helper()
	n, err := fake.LoadFile(fakeFixture)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// brief is a Discrepancy without its Detail.
type brief struct {
	Kind                 intent.Kind
	Intended, Discovered string
}

func briefs(ds []intent.Discrepancy) []brief {
	var out []brief
	for _, d := range ds {
		b := brief{Kind: d.Kind}
		if d.Intended != nil {
			b.Intended = d.Intended.String()
		}
		if d.Discovered != nil {
			b.Discovered = d.Discovered.String()
		}
		if d.Detail == "" {
			panic("Discrepancy without Detail")
		}
		out = append(out, b)
	}
	return out
}

func check(t *testing.T, got []intent.Discrepancy, want []brief) {
	t.Helper()
	if !reflect.DeepEqual(briefs(got), want) {
		t.Errorf("Compare =\n  %+v\nwant\n  %+v\n(full: %+v)", briefs(got), want, got)
	}
}

func TestCompareMatches(t *testing.T) {
	// Host Links are intended but not discoverable, so not compared.
	check(t, compare(t, loadFake(t)), nil)
}

func TestCompareDown(t *testing.T) {
	n := loadFake(t)
	l := link(t, ifc("spine2", "Ethernet0"), ifc("leaf1", "Ethernet4"))
	if err := n.SetLinkUp(l, false); err != nil {
		t.Fatal(err)
	}
	got := compare(t, n)
	check(t, got, []brief{{Kind: intent.Down, Intended: l.String()}})
	if !strings.Contains(got[0].Detail, "leaf1:Ethernet4 and spine2:Ethernet0 oper down") {
		t.Errorf("Detail = %q", got[0].Detail)
	}

	// The Link comes back: no difference.
	if err := n.SetLinkUp(l, true); err != nil {
		t.Fatal(err)
	}
	check(t, compare(t, n), nil)
}

func TestCompareAdminDownOneEnd(t *testing.T) {
	n := loadFake(t)
	if err := n.SetAdmin(ifc("leaf1", "Ethernet0"), model.AdminDown); err != nil {
		t.Fatal(err)
	}
	got := compare(t, n)
	l := link(t, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet0"))
	check(t, got, []brief{{Kind: intent.Down, Intended: l.String()}})
}

func TestCompareMissing(t *testing.T) {
	n := loadFake(t)
	// Both ends up, but LLDP sees nothing (say, LLDP is disabled).
	l := link(t, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet0"))
	for _, end := range l.Ends() {
		if err := n.HideNeighbor(end); err != nil {
			t.Fatal(err)
		}
	}
	check(t, compare(t, n), []brief{{Kind: intent.Missing, Intended: l.String()}})
}

func TestCompareMiswired(t *testing.T) {
	n := loadFake(t)
	// leaf1:Ethernet0 is cabled to spine1:Ethernet4, where leaf2 should
	// be: both ends report it.
	if err := n.SetNeighbor(ifc("leaf1", "Ethernet0"), driver.Neighbor{RemoteDevice: "spine1", RemoteInterface: "Ethernet4"}); err != nil {
		t.Fatal(err)
	}
	if err := n.SetNeighbor(ifc("spine1", "Ethernet4"), driver.Neighbor{RemoteDevice: "leaf1", RemoteInterface: "Ethernet0"}); err != nil {
		t.Fatal(err)
	}
	wrong := link(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet4"))
	check(t, compare(t, n), []brief{
		{Kind: intent.Miswired, Intended: link(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0")).String(), Discovered: wrong.String()},
		{Kind: intent.Miswired, Intended: link(t, ifc("leaf2", "Ethernet0"), ifc("spine1", "Ethernet4")).String(), Discovered: wrong.String()},
	})
}

func TestCompareUnexpected(t *testing.T) {
	lab := loadLab(t)
	discovered := model.NewTopology()
	for _, l := range lab.Topology.Links() {
		if lab.Topology.HasDevice(l.A().Device) && !strings.HasPrefix(string(l.B().Device), "host") {
			if err := discovered.AddLink(l); err != nil {
				t.Fatal(err)
			}
		}
	}
	extra := link(t, ifc("leaf1", "Ethernet12"), ifc("leaf2", "Ethernet12"))
	if err := discovered.AddLink(extra); err != nil {
		t.Fatal(err)
	}
	got := intent.Compare(lab.Topology, discovered, nil, lab.Switches)
	check(t, got, []brief{{Kind: intent.Unexpected, Discovered: extra.String()}})
}

func TestCompareOrder(t *testing.T) {
	n := loadFake(t)
	down := link(t, ifc("spine2", "Ethernet12"), ifc("leaf4", "Ethernet4"))
	if err := n.SetLinkUp(down, false); err != nil {
		t.Fatal(err)
	}
	missing := link(t, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet0"))
	for _, end := range missing.Ends() {
		if err := n.HideNeighbor(end); err != nil {
			t.Fatal(err)
		}
	}
	// Sorted by Link: leaf1... before leaf4...
	check(t, compare(t, n), []brief{
		{Kind: intent.Missing, Intended: missing.String()},
		{Kind: intent.Down, Intended: down.String()},
	})
}
