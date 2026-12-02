package discovery_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/dtalayco/allium/poc/internal/discovery"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/fake"
	"github.com/dtalayco/allium/poc/internal/model"
)

// The fake fixture: spine j connects to leaf i on spinej:Ethernet(4*(i-1))
// and leafi:Ethernet(4*(j-1)). Each leaf's Ethernet8 is uncabled.
const fixture = "../driver/fake/testdata/spine-leaf-2x4.yaml"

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

func load(t *testing.T) *fake.Network {
	t.Helper()
	n, err := fake.LoadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// discover runs Collect and Build over every Device in n.
func discover(t *testing.T, n *fake.Network) (*discovery.Result, map[model.DeviceID]error) {
	t.Helper()
	var drivers []driver.Driver
	for _, id := range n.Devices() {
		d, err := n.Driver(id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		drivers = append(drivers, d)
	}
	reports, errs := discovery.Collect(context.Background(), drivers)
	res, err := discovery.Build(reports)
	if err != nil {
		t.Fatal(err)
	}
	return res, errs
}

// brief is an Inconsistency without its Detail, for comparisons.
type brief struct {
	Kind          discovery.Kind
	Local, Remote model.InterfaceID
}

func briefs(res *discovery.Result) []brief {
	var out []brief
	for _, i := range res.Inconsistencies {
		if i.Detail == "" {
			panic("Inconsistency without Detail")
		}
		out = append(out, brief{i.Kind, i.Local, i.Remote})
	}
	return out
}

func checkInconsistencies(t *testing.T, res *discovery.Result, want []brief) {
	t.Helper()
	if got := briefs(res); !reflect.DeepEqual(got, want) {
		t.Errorf("Inconsistencies =\n  %+v\nwant\n  %+v\n(full: %+v)", got, want, res.Inconsistencies)
	}
}

func TestAllConsistent(t *testing.T) {
	n := load(t)
	res, errs := discover(t, n)
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if got, want := res.Topology.Links(), n.Cabling().Links(); !reflect.DeepEqual(got, want) {
		t.Errorf("Links = %v, want the cabling %v", got, want)
	}
	checkInconsistencies(t, res, nil)
	// Every Device and Interface is present, cabled or not.
	if got := len(res.Topology.Devices()); got != 6 {
		t.Errorf("%d Devices, want 6", got)
	}
	if !res.Topology.HasInterface(ifc("leaf1", "Ethernet8")) {
		t.Error("uncabled leaf1:Ethernet8 missing")
	}
	// Operational State comes from the same reports.
	if got := len(res.Operational.Interfaces()); got != 20 {
		t.Errorf("Operational has %d Interfaces, want 20", got)
	}
	if s, _ := res.Operational.Interface(ifc("leaf1", "Ethernet0")); s.Oper != model.OperUp || s.Admin != model.AdminUp || s.SpeedBps != 100_000_000_000 {
		t.Errorf("leaf1:Ethernet0 state = %+v", s)
	}
	if s, _ := res.Operational.Interface(ifc("leaf1", "Ethernet8")); s.Oper != model.OperDown {
		t.Errorf("uncabled leaf1:Ethernet8 state = %+v, want oper down", s)
	}
}

func TestOneSided(t *testing.T) {
	n := load(t)
	if err := n.HideNeighbor(ifc("leaf1", "Ethernet0")); err != nil {
		t.Fatal(err)
	}
	res, _ := discover(t, n)
	// The Link is still discovered, from spine1's report.
	if !res.Topology.HasLink(link(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0"))) {
		t.Error("one-sided Link missing")
	}
	if len(res.Topology.Links()) != 8 {
		t.Errorf("%d Links, want 8", len(res.Topology.Links()))
	}
	checkInconsistencies(t, res, []brief{
		{discovery.OneSided, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet0")},
	})
}

func TestUnreachableDevice(t *testing.T) {
	n := load(t)
	if err := n.SetUnreachable("spine1", true); err != nil {
		t.Fatal(err)
	}
	res, errs := discover(t, n)
	if !errors.Is(errs["spine1"], driver.ErrUnreachable) || len(errs) != 1 {
		t.Errorf("errors = %v, want only spine1 unreachable", errs)
	}
	// The leaves' claims keep spine1's Links, one-sided.
	if len(res.Topology.Links()) != 8 {
		t.Errorf("%d Links, want 8", len(res.Topology.Links()))
	}
	checkInconsistencies(t, res, []brief{
		{discovery.OneSided, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0")},
		{discovery.OneSided, ifc("leaf2", "Ethernet0"), ifc("spine1", "Ethernet4")},
		{discovery.OneSided, ifc("leaf3", "Ethernet0"), ifc("spine1", "Ethernet8")},
		{discovery.OneSided, ifc("leaf4", "Ethernet0"), ifc("spine1", "Ethernet12")},
	})
}

func TestMismatched(t *testing.T) {
	n := load(t)
	// leaf1:Ethernet0 is cabled to spine1:Ethernet0 but claims
	// spine2:Ethernet0, which is (and says it is) cabled to
	// leaf1:Ethernet4.
	if err := n.SetNeighbor(ifc("leaf1", "Ethernet0"), driver.Neighbor{RemoteDevice: "spine2", RemoteInterface: "Ethernet0"}); err != nil {
		t.Fatal(err)
	}
	res, _ := discover(t, n)
	if res.Topology.HasLink(link(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0"))) {
		t.Error("disputed Link was discovered")
	}
	if !res.Topology.HasLink(link(t, ifc("leaf1", "Ethernet4"), ifc("spine2", "Ethernet0"))) {
		t.Error("mutual Link missing")
	}
	checkInconsistencies(t, res, []brief{
		{discovery.Mismatched, ifc("leaf1", "Ethernet0"), ifc("spine2", "Ethernet0")},
		{discovery.Mismatched, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet0")},
	})
}

func TestStale(t *testing.T) {
	n := load(t)
	l := link(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0"))
	if err := n.SetLinkUp(l, false); err != nil {
		t.Fatal(err)
	}
	// LLDP still lists both ends, as SONiC does for up to two minutes.
	for _, end := range l.Ends() {
		peer, _ := l.Peer(end)
		if err := n.SetNeighbor(end, driver.Neighbor{RemoteDevice: peer.Device, RemoteInterface: peer.Name}); err != nil {
			t.Fatal(err)
		}
	}
	res, _ := discover(t, n)
	if res.Topology.HasLink(l) {
		t.Error("down Link was discovered")
	}
	checkInconsistencies(t, res, []brief{
		{discovery.Stale, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0")},
		{discovery.Stale, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet0")},
	})

	// Once LLDP ages out, nothing is reported.
	for _, end := range l.Ends() {
		n.ResetNeighbor(end)
	}
	res, _ = discover(t, n)
	checkInconsistencies(t, res, nil)
	if len(res.Topology.Links()) != 7 {
		t.Errorf("%d Links, want 7", len(res.Topology.Links()))
	}
}

func TestUnknownDeviceAndInterface(t *testing.T) {
	n := load(t)
	if err := n.SetNeighbor(ifc("leaf1", "Ethernet0"), driver.Neighbor{RemoteInterface: "eth1", RemoteChassisID: "aa:bb"}); err != nil {
		t.Fatal(err)
	}
	if err := n.SetNeighbor(ifc("leaf2", "Ethernet0"), driver.Neighbor{RemoteDevice: "spine1", RemoteInterface: "Ethernet99"}); err != nil {
		t.Fatal(err)
	}
	res, _ := discover(t, n)
	checkInconsistencies(t, res, []brief{
		{discovery.UnknownDevice, ifc("leaf1", "Ethernet0"), model.InterfaceID{Name: "eth1"}},
		{discovery.UnknownInterface, ifc("leaf2", "Ethernet0"), ifc("spine1", "Ethernet99")},
		// spine1's ends of both Links name Interfaces whose own
		// reports are unusable.
		{discovery.Mismatched, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet0")},
		{discovery.Mismatched, ifc("spine1", "Ethernet4"), ifc("leaf2", "Ethernet0")},
	})
	if got := res.Inconsistencies[0].RemoteChassisID; got != "aa:bb" {
		t.Errorf("RemoteChassisID = %q, want aa:bb", got)
	}
	// The Mismatched detail names the other end's own problem.
	for _, i := range res.Inconsistencies[2:] {
		if !strings.Contains(i.Detail, "unknown-") {
			t.Errorf("Mismatched detail %q does not say what is wrong with the other end", i.Detail)
		}
	}
	if len(res.Topology.Links()) != 6 {
		t.Errorf("%d Links, want 6", len(res.Topology.Links()))
	}
}

func TestStaleChassisMap(t *testing.T) {
	n := load(t)
	// spine1 was recreated with a new chassis ID that the chassis map
	// doesn't have yet, so leaf1 can't identify it. spine1 still
	// identifies leaf1.
	if err := n.SetNeighbor(ifc("leaf1", "Ethernet0"), driver.Neighbor{RemoteInterface: "Ethernet0", RemoteChassisID: "fe:19:00:00:00:01"}); err != nil {
		t.Fatal(err)
	}
	res, _ := discover(t, n)
	if !res.Topology.HasLink(link(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0"))) {
		t.Error("Link lost to a stale chassis map")
	}
	if len(res.Topology.Links()) != 8 {
		t.Errorf("%d Links, want 8", len(res.Topology.Links()))
	}
	checkInconsistencies(t, res, []brief{
		{discovery.UnknownDevice, ifc("leaf1", "Ethernet0"), model.InterfaceID{Name: "Ethernet0"}},
		{discovery.OneSided, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet0")},
	})
	if d := res.Inconsistencies[1].Detail; !strings.Contains(d, "fe:19:00:00:00:01") || !strings.Contains(d, "stale") {
		t.Errorf("OneSided detail %q should name the chassis ID and a stale map", d)
	}
}

func TestConflict(t *testing.T) {
	n := load(t)
	// spine1:Ethernet0 reports nothing, and two leaves claim it.
	if err := n.HideNeighbor(ifc("spine1", "Ethernet0")); err != nil {
		t.Fatal(err)
	}
	if err := n.SetNeighbor(ifc("leaf2", "Ethernet0"), driver.Neighbor{RemoteDevice: "spine1", RemoteInterface: "Ethernet0"}); err != nil {
		t.Fatal(err)
	}
	res, _ := discover(t, n)
	checkInconsistencies(t, res, []brief{
		{discovery.OneSided, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0")},
		{discovery.Conflict, ifc("leaf2", "Ethernet0"), ifc("spine1", "Ethernet0")},
		{discovery.OneSided, ifc("leaf2", "Ethernet0"), ifc("spine1", "Ethernet0")},
		{discovery.Mismatched, ifc("spine1", "Ethernet4"), ifc("leaf2", "Ethernet0")},
	})
	if !res.Topology.HasLink(link(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0"))) {
		t.Error("first one-sided claim not kept")
	}
}

func TestBuildEdgeCases(t *testing.T) {
	up := func(names ...string) []driver.Interface {
		var out []driver.Interface
		for _, n := range names {
			out = append(out, driver.Interface{Name: n, Oper: model.OperUp})
		}
		return out
	}
	res, err := discovery.Build(map[model.DeviceID]discovery.Report{
		"a": {
			Interfaces: up("e0", "e1"),
			Neighbors: []driver.Neighbor{
				{LocalInterface: "e0", RemoteDevice: "a", RemoteInterface: "e0"}, // itself
				{LocalInterface: "e9", RemoteDevice: "b", RemoteInterface: "e0"}, // not listed
				{LocalInterface: "e1", RemoteDevice: "b", RemoteInterface: "e1"},
			},
		},
		"b": {
			// b:e1 is oper down but a still sees it.
			Interfaces: []driver.Interface{{Name: "e0", Oper: model.OperUp}, {Name: "e1", Oper: model.OperDown}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkInconsistencies(t, res, []brief{
		{discovery.Mismatched, ifc("a", "e0"), ifc("a", "e0")},
		{discovery.Stale, ifc("a", "e1"), ifc("b", "e1")},
		{discovery.UnknownInterface, ifc("a", "e9"), ifc("b", "e0")},
	})
	if len(res.Topology.Links()) != 0 {
		t.Errorf("Links = %v, want none", res.Topology.Links())
	}

	res, err = discovery.Build(nil)
	if err != nil || len(res.Topology.Devices()) != 0 || len(res.Inconsistencies) != 0 {
		t.Errorf("Build(nil) = %+v, %v", res, err)
	}

	// Invalid input: an Interface with an empty name.
	if _, err := discovery.Build(map[model.DeviceID]discovery.Report{"a": {Interfaces: up("")}}); err == nil {
		t.Error("Build with an empty Interface name: no error")
	}
	if _, err := discovery.Build(map[model.DeviceID]discovery.Report{"": {}}); err == nil {
		t.Error("Build with an empty DeviceID: no error")
	}
}

func TestCollectErrors(t *testing.T) {
	n := load(t)
	var drivers []driver.Driver
	for _, id := range n.Devices() {
		d, err := n.Driver(id)
		if err != nil {
			t.Fatal(err)
		}
		drivers = append(drivers, d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reports, errs := discovery.Collect(ctx, drivers)
	if len(reports) != 0 || len(errs) != len(drivers) {
		t.Fatalf("canceled: %d reports, %d errors", len(reports), len(errs))
	}
	for id, err := range errs {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v, want Canceled", id, err)
		}
	}

	// Neighbors failing after Interfaces succeeds.
	d := drivers[1]
	reports, errs = discovery.Collect(context.Background(), []driver.Driver{neighborsFail{d}})
	if len(reports) != 0 || len(errs) != 1 || errs[d.Device()] == nil {
		t.Errorf("neighbors failing: reports %v, errors %v", reports, errs)
	}
}

type neighborsFail struct{ driver.Driver }

func (neighborsFail) Neighbors(context.Context) ([]driver.Neighbor, error) {
	return nil, errors.New("boom")
}
