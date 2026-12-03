package fake_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/fake"
	"github.com/dtalayco/allium/poc/internal/model"
)

const fixture2x4 = "testdata/spine-leaf-2x4.yaml"

func ifc(dev, name string) model.InterfaceID {
	return model.InterfaceID{Device: model.DeviceID(dev), Name: name}
}

func mustLink(t *testing.T, x, y model.InterfaceID) model.Link {
	t.Helper()
	l, err := model.NewLink(x, y)
	if err != nil {
		t.Fatalf("NewLink: %v", err)
	}
	return l
}

func load2x4(t *testing.T) *fake.Network {
	t.Helper()
	n, err := fake.LoadFile(fixture2x4)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	return n
}

func drv(t *testing.T, n *fake.Network, id model.DeviceID) driver.Driver {
	t.Helper()
	d, err := n.Driver(id)
	if err != nil {
		t.Fatalf("Driver(%s): %v", id, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// interfaces returns the Device's Interfaces keyed by name.
func interfaces(t *testing.T, d driver.Driver) map[string]driver.Interface {
	t.Helper()
	list, err := d.Interfaces(context.Background())
	if err != nil {
		t.Fatalf("%s Interfaces: %v", d.Device(), err)
	}
	m := make(map[string]driver.Interface, len(list))
	for _, i := range list {
		m[i.Name] = i
	}
	return m
}

func neighbors(t *testing.T, d driver.Driver) map[string]driver.Neighbor {
	t.Helper()
	list, err := d.Neighbors(context.Background())
	if err != nil {
		t.Fatalf("%s Neighbors: %v", d.Device(), err)
	}
	m := make(map[string]driver.Neighbor, len(list))
	for _, nb := range list {
		m[nb.LocalInterface] = nb
	}
	return m
}

func oper(t *testing.T, n *fake.Network, i model.InterfaceID) model.OperState {
	t.Helper()
	return interfaces(t, drv(t, n, i.Device))[i.Name].Oper
}

func TestFixture2x4Interfaces(t *testing.T) {
	n := load2x4(t)

	wantDevs := []model.DeviceID{"leaf1", "leaf2", "leaf3", "leaf4", "spine1", "spine2"}
	if got := n.Devices(); !slices.Equal(got, wantDevs) {
		t.Fatalf("Devices() = %v, want %v", got, wantDevs)
	}

	for _, id := range wantDevs {
		d := drv(t, n, id)
		if d.Device() != id {
			t.Errorf("Device() = %s, want %s", d.Device(), id)
		}
		list, err := d.Interfaces(context.Background())
		if err != nil {
			t.Fatalf("%s Interfaces: %v", id, err)
		}
		wantN := 3
		if strings.HasPrefix(string(id), "spine") {
			wantN = 4
		}
		if len(list) != wantN {
			t.Errorf("%s: %d Interfaces, want %d", id, len(list), wantN)
		}
		if !slices.IsSortedFunc(list, func(a, b driver.Interface) int { return strings.Compare(a.Name, b.Name) }) {
			t.Errorf("%s: Interfaces not sorted by name", id)
		}
		for _, i := range list {
			wantOper := model.OperUp
			if strings.HasPrefix(string(id), "leaf") && i.Name == "Ethernet8" {
				wantOper = model.OperDown // uncabled host port
			}
			want := driver.Interface{
				Name: i.Name, Admin: model.AdminUp, Oper: wantOper,
				SpeedBps: 100_000_000_000, MTU: 9100,
			}
			if i != want {
				t.Errorf("%s: got %+v, want %+v", id, i, want)
			}
		}
	}
}

// TestNeighborsMatchCabling checks that LLDP neighbors from every
// Driver, matched pairwise, reconstruct the fixture's Links.
func TestNeighborsMatchCabling(t *testing.T) {
	n := load2x4(t)
	found := model.NewTopology()
	reports := make(map[model.InterfaceID]model.InterfaceID)
	for _, id := range n.Devices() {
		for local, nb := range neighbors(t, drv(t, n, id)) {
			reports[ifc(string(id), local)] = nb.Remote()
		}
	}
	for local, remote := range reports {
		if reports[remote] != local {
			t.Errorf("%s reports %s, which reports %s", local, remote, reports[remote])
			continue
		}
		if err := found.AddLink(mustLink(t, local, remote)); err != nil {
			t.Fatalf("AddLink: %v", err)
		}
	}

	want := n.Cabling().Links()
	if got := found.Links(); !slices.Equal(got, want) {
		t.Errorf("Links from neighbors = %v\nwant %v", got, want)
	}
	if len(want) != 8 {
		t.Errorf("fixture has %d Links, want 8", len(want))
	}
}

func TestCablingIsACopy(t *testing.T) {
	n := load2x4(t)
	c := n.Cabling()
	if err := c.AddLink(mustLink(t, ifc("leaf1", "Ethernet8"), ifc("x", "e0"))); err != nil {
		t.Fatalf("AddLink: %v", err)
	}
	if n.Cabling().HasDevice("x") {
		t.Error("changing Cabling() changed the Network")
	}
	if got := len(n.Cabling().Devices()); got != 6 {
		t.Errorf("Cabling has %d Devices, want 6", got)
	}
}

func TestLinkFlap(t *testing.T) {
	n := load2x4(t)
	leaf, spine := ifc("leaf2", "Ethernet4"), ifc("spine2", "Ethernet4")
	l := mustLink(t, leaf, spine)

	if err := n.SetLinkUp(l, false); err != nil {
		t.Fatalf("SetLinkUp(false): %v", err)
	}
	for _, end := range l.Ends() {
		if got := oper(t, n, end); got != model.OperDown {
			t.Errorf("%s oper = %q after link down, want down", end, got)
		}
		if _, ok := neighbors(t, drv(t, n, end.Device))[end.Name]; ok {
			t.Errorf("%s still reports a neighbor after link down", end)
		}
	}
	// Admin state is unaffected.
	if got := interfaces(t, drv(t, n, "leaf2"))["Ethernet4"].Admin; got != model.AdminUp {
		t.Errorf("admin = %q after link down, want up", got)
	}

	if err := n.SetLinkUp(l, true); err != nil {
		t.Fatalf("SetLinkUp(true): %v", err)
	}
	for _, end := range l.Ends() {
		if got := oper(t, n, end); got != model.OperUp {
			t.Errorf("%s oper = %q after link up, want up", end, got)
		}
	}

	notCabled := mustLink(t, ifc("leaf1", "Ethernet8"), ifc("leaf2", "Ethernet8"))
	if err := n.SetLinkUp(notCabled, false); err == nil {
		t.Error("SetLinkUp on an uncabled Link succeeded")
	}
}

func TestAdminDownTakesBothEndsDown(t *testing.T) {
	n := load2x4(t)
	leaf, spine := ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0")
	if err := n.SetAdmin(leaf, model.AdminDown); err != nil {
		t.Fatalf("SetAdmin: %v", err)
	}
	li := interfaces(t, drv(t, n, "leaf1"))["Ethernet0"]
	if li.Admin != model.AdminDown || li.Oper != model.OperDown {
		t.Errorf("leaf end = %+v, want admin and oper down", li)
	}
	if got := oper(t, n, spine); got != model.OperDown {
		t.Errorf("spine end oper = %q, want down", got)
	}
	if err := n.SetAdmin(ifc("leaf1", "Ethernet99"), model.AdminDown); err == nil {
		t.Error("SetAdmin on unknown Interface succeeded")
	}
}

func TestCounters(t *testing.T) {
	n := load2x4(t)
	t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	now := t0
	n.SetClock(func() time.Time { return now })

	leaf, spine := ifc("leaf3", "Ethernet0"), ifc("spine1", "Ethernet8")
	ld, sd := drv(t, n, "leaf3"), drv(t, n, "spine1")

	c, err := ld.Counters(context.Background())
	if err != nil {
		t.Fatalf("Counters: %v", err)
	}
	if len(c) != 3 {
		t.Errorf("leaf3 has counters for %d Interfaces, want 3", len(c))
	}
	if got := c["Ethernet0"]; got != (model.Counters{Time: t0}) {
		t.Errorf("initial counters = %+v, want zero at t0", got)
	}

	if err := n.AddTraffic(leaf, 1500, 1); err != nil {
		t.Fatalf("AddTraffic: %v", err)
	}
	if err := n.AddTraffic(spine, 3000, 2); err != nil {
		t.Fatalf("AddTraffic: %v", err)
	}
	if err := n.AddCounters(leaf, model.Counters{InErrors: 3, OutDiscards: 4, Time: t0.Add(time.Hour)}); err != nil {
		t.Fatalf("AddCounters: %v", err)
	}
	now = t0.Add(5 * time.Second)

	lc, _ := ld.Counters(context.Background())
	wantLeaf := model.Counters{
		OutOctets: 1500, OutPackets: 1, InOctets: 3000, InPackets: 2,
		InErrors: 3, OutDiscards: 4, Time: now,
	}
	if got := lc["Ethernet0"]; got != wantLeaf {
		t.Errorf("leaf counters = %+v\nwant %+v", got, wantLeaf)
	}
	sc, _ := sd.Counters(context.Background())
	wantSpine := model.Counters{InOctets: 1500, InPackets: 1, OutOctets: 3000, OutPackets: 2, Time: now}
	if got := sc["Ethernet8"]; got != wantSpine {
		t.Errorf("spine counters = %+v\nwant %+v", got, wantSpine)
	}
	if got := lc["Ethernet4"]; got != (model.Counters{Time: now}) {
		t.Errorf("other Interface counters = %+v, want zero", got)
	}
}

func TestResetCounters(t *testing.T) {
	n := load2x4(t)
	leaf, spine := ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0")
	ld, sd := drv(t, n, "leaf1"), drv(t, n, "spine1")
	if err := n.AddTraffic(leaf, 1500, 1); err != nil {
		t.Fatal(err)
	}
	if err := n.AddTraffic(ifc("leaf1", "Ethernet4"), 700, 1); err != nil {
		t.Fatal(err)
	}
	if err := n.AddCounters(leaf, model.Counters{InErrors: 3}); err != nil {
		t.Fatal(err)
	}

	// Resetting one Interface clears all of its counters, and only its.
	if err := n.ResetCounters(leaf); err != nil {
		t.Fatal(err)
	}
	lc, _ := ld.Counters(context.Background())
	if got := lc["Ethernet0"]; got != (model.Counters{Time: got.Time}) {
		t.Errorf("leaf1:Ethernet0 after reset = %+v, want zero", got)
	}
	if got := lc["Ethernet4"].OutOctets; got != 700 {
		t.Errorf("leaf1:Ethernet4 OutOctets = %d, want 700 (not reset)", got)
	}
	sc, _ := sd.Counters(context.Background())
	if got := sc["Ethernet0"].InOctets; got != 1500 {
		t.Errorf("peer spine1:Ethernet0 InOctets = %d, want 1500 (not reset)", got)
	}

	// Counting starts again from zero.
	if err := n.AddTraffic(leaf, 100, 1); err != nil {
		t.Fatal(err)
	}
	lc, _ = ld.Counters(context.Background())
	if got := lc["Ethernet0"].OutOctets; got != 100 {
		t.Errorf("OutOctets after reset and more traffic = %d, want 100", got)
	}

	// Resetting a Device clears every Interface on it, and no other.
	if err := n.ResetDeviceCounters("leaf1"); err != nil {
		t.Fatal(err)
	}
	lc, _ = ld.Counters(context.Background())
	for name, c := range lc {
		if c != (model.Counters{Time: c.Time}) {
			t.Errorf("leaf1:%s after device reset = %+v, want zero", name, c)
		}
	}
	sc, _ = sd.Counters(context.Background())
	if got := sc["Ethernet0"].InOctets; got != 1600 {
		t.Errorf("spine1:Ethernet0 InOctets = %d, want 1600 (not reset)", got)
	}

	if err := n.ResetCounters(spine); err != nil {
		t.Errorf("ResetCounters(%s): %v", spine, err)
	}
	if err := n.ResetCounters(ifc("leaf1", "Ethernet99")); err == nil {
		t.Error("ResetCounters on unknown Interface succeeded")
	}
	if err := n.ResetDeviceCounters("leaf9"); err == nil {
		t.Error("ResetDeviceCounters on unknown Device succeeded")
	}
}

func TestAddTrafficErrors(t *testing.T) {
	n := load2x4(t)
	l := mustLink(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0"))
	if err := n.SetLinkUp(l, false); err != nil {
		t.Fatalf("SetLinkUp: %v", err)
	}
	for _, i := range []model.InterfaceID{
		ifc("leaf1", "Ethernet0"),  // link down
		ifc("leaf1", "Ethernet8"),  // uncabled
		ifc("leaf1", "Ethernet99"), // unknown
	} {
		if err := n.AddTraffic(i, 1, 1); err == nil {
			t.Errorf("AddTraffic(%s) succeeded", i)
		}
	}
	if err := n.AddCounters(ifc("leaf1", "Ethernet99"), model.Counters{}); err == nil {
		t.Error("AddCounters on unknown Interface succeeded")
	}
}

func TestOneSidedNeighbor(t *testing.T) {
	n := load2x4(t)
	leaf, spine := ifc("leaf4", "Ethernet4"), ifc("spine2", "Ethernet12")
	if err := n.HideNeighbor(spine); err != nil {
		t.Fatalf("HideNeighbor: %v", err)
	}
	if _, ok := neighbors(t, drv(t, n, "spine2"))[spine.Name]; ok {
		t.Error("hidden end still reports a neighbor")
	}
	nb, ok := neighbors(t, drv(t, n, "leaf4"))[leaf.Name]
	if !ok || nb.Remote() != spine {
		t.Errorf("other end reports %+v, %v; want %s", nb, ok, spine)
	}
	// Hiding LLDP does not change oper state.
	if got := oper(t, n, spine); got != model.OperUp {
		t.Errorf("hidden end oper = %q, want up", got)
	}

	n.ResetNeighbor(spine)
	if nb, ok := neighbors(t, drv(t, n, "spine2"))[spine.Name]; !ok || nb.Remote() != leaf {
		t.Errorf("after reset, reports %+v, %v; want %s", nb, ok, leaf)
	}
}

func TestMismatchedNeighbor(t *testing.T) {
	n := load2x4(t)
	leaf := ifc("leaf1", "Ethernet4")
	wrong := driver.Neighbor{LocalInterface: "ignored", RemoteDevice: "spine2", RemoteInterface: "Ethernet8"}
	if err := n.SetNeighbor(leaf, wrong); err != nil {
		t.Fatalf("SetNeighbor: %v", err)
	}
	nb := neighbors(t, drv(t, n, "leaf1"))[leaf.Name]
	want := driver.Neighbor{LocalInterface: leaf.Name, RemoteDevice: "spine2", RemoteInterface: "Ethernet8"}
	if nb != want {
		t.Errorf("neighbor = %+v, want %+v", nb, want)
	}

	// An override applies even on an uncabled, down Interface.
	host := ifc("leaf1", "Ethernet8")
	if err := n.SetNeighbor(host, driver.Neighbor{RemoteDevice: "host1", RemoteInterface: "eth1"}); err != nil {
		t.Fatalf("SetNeighbor: %v", err)
	}
	if nb, ok := neighbors(t, drv(t, n, "leaf1"))[host.Name]; !ok || nb.RemoteDevice != "host1" {
		t.Errorf("override on down Interface = %+v, %v", nb, ok)
	}

	if err := n.SetNeighbor(ifc("leaf1", "Ethernet99"), want); err == nil {
		t.Error("SetNeighbor on unknown Interface succeeded")
	}
	// An unidentified remote Device is allowed; the remote Interface
	// is still required.
	unknown := ifc("spine1", "Ethernet12")
	if err := n.SetNeighbor(unknown, driver.Neighbor{RemoteInterface: "eth1"}); err != nil {
		t.Errorf("SetNeighbor with no remote Device: %v", err)
	}
	if nb := neighbors(t, drv(t, n, "spine1"))[unknown.Name]; nb.RemoteDevice != "" || nb.RemoteInterface != "eth1" {
		t.Errorf("unidentified neighbor = %+v", nb)
	}
	for _, bad := range []driver.Neighbor{
		{RemoteDevice: "host1"}, // no remote Interface
		{RemoteDevice: "-", RemoteInterface: ""},
		{LocalInterface: "ignored"}, // nothing
	} {
		if err := n.SetNeighbor(leaf, bad); err == nil {
			t.Errorf("SetNeighbor(%+v) succeeded, want error", bad)
		}
	}
	// A rejected report leaves the earlier one in place.
	if nb := neighbors(t, drv(t, n, "leaf1"))[leaf.Name]; nb != want {
		t.Errorf("after rejected SetNeighbor, neighbor = %+v, want %+v", nb, want)
	}
	if err := n.HideNeighbor(ifc("leaf1", "Ethernet99")); err == nil {
		t.Error("HideNeighbor on unknown Interface succeeded")
	}
}

func TestUnreachable(t *testing.T) {
	n := load2x4(t)
	d := drv(t, n, "spine1")
	if err := n.SetUnreachable("spine1", true); err != nil {
		t.Fatalf("SetUnreachable: %v", err)
	}
	ctx := context.Background()
	_, err1 := d.Interfaces(ctx)
	_, err2 := d.Neighbors(ctx)
	_, err3 := d.Counters(ctx)
	for _, err := range []error{err1, err2, err3} {
		if !errors.Is(err, driver.ErrUnreachable) {
			t.Errorf("err = %v, want ErrUnreachable", err)
		}
	}
	// Other Devices are unaffected.
	if _, err := drv(t, n, "spine2").Interfaces(ctx); err != nil {
		t.Errorf("spine2 Interfaces: %v", err)
	}
	if err := n.SetUnreachable("spine1", false); err != nil {
		t.Fatalf("SetUnreachable: %v", err)
	}
	if _, err := d.Interfaces(ctx); err != nil {
		t.Errorf("Interfaces after recovery: %v", err)
	}
	if err := n.SetUnreachable("nope", true); err == nil {
		t.Error("SetUnreachable on unknown Device succeeded")
	}
}

func TestCloseAndContext(t *testing.T) {
	n := load2x4(t)

	d, err := n.Driver("leaf1")
	if err != nil {
		t.Fatalf("Driver: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if d.Device() != "leaf1" {
		t.Errorf("Device() after Close = %s, want leaf1", d.Device())
	}
	ctx := context.Background()
	_, err1 := d.Interfaces(ctx)
	_, err2 := d.Neighbors(ctx)
	_, err3 := d.Counters(ctx)
	for _, err := range []error{err1, err2, err3} {
		if !errors.Is(err, driver.ErrClosed) {
			t.Errorf("call after Close: err = %v, want ErrClosed", err)
		}
	}

	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	live := drv(t, n, "leaf1")
	_, err1 = live.Interfaces(cctx)
	_, err2 = live.Neighbors(cctx)
	_, err3 = live.Counters(cctx)
	for _, err := range []error{err1, err2, err3} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("call with cancelled context: err = %v, want context.Canceled", err)
		}
	}

	if _, err := n.Driver("nope"); err == nil {
		t.Error("Driver for unknown Device succeeded")
	}
}

func TestLoadOverrides(t *testing.T) {
	const y = `
defaults:
  speed_bps: 25000000000
  mtu: 9100
devices:
  - name: a
    interfaces:
      - name: e0
        speed_bps: 0
        mtu: 1500
      - name: e1
        admin: down
  - name: b
    interfaces:
      - name: e0
        admin: up
      - name: e1
links:
  - a: a:e0
    b: b:e0
    up: false
  - a: a:e1
    b: b:e1
`
	n, err := fake.Load(strings.NewReader(y))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := interfaces(t, drv(t, n, "a"))
	if got, want := a["e0"], (driver.Interface{Name: "e0", Admin: model.AdminUp, Oper: model.OperDown, SpeedBps: 0, MTU: 1500}); got != want {
		t.Errorf("a:e0 = %+v, want %+v", got, want)
	}
	if got, want := a["e1"], (driver.Interface{Name: "e1", Admin: model.AdminDown, Oper: model.OperDown, SpeedBps: 25_000_000_000, MTU: 9100}); got != want {
		t.Errorf("a:e1 = %+v, want %+v", got, want)
	}
	if got := interfaces(t, drv(t, n, "b"))["e0"].Admin; got != model.AdminUp {
		t.Errorf("b:e0 admin = %q, want up", got)
	}
	if got := oper(t, n, ifc("b", "e1")); got != model.OperDown {
		t.Errorf("b:e1 oper = %q, want down (peer admin down)", got)
	}
}

func TestLoadEmpty(t *testing.T) {
	n, err := fake.Load(strings.NewReader(""))
	if err != nil {
		t.Fatalf("Load(empty): %v", err)
	}
	if len(n.Devices()) != 0 {
		t.Errorf("Devices() = %v, want none", n.Devices())
	}
}

func TestLoadErrors(t *testing.T) {
	dev := "devices:\n  - name: a\n    interfaces:\n      - name: e0\n      - name: e1\n"
	tests := map[string]string{
		"unknown field":        "devicez: []\n",
		"bad yaml":             "devices: [\n",
		"bad admin":            "devices:\n  - name: a\n    interfaces:\n      - name: e0\n        admin: sideways\n",
		"empty device name":    "devices:\n  - name: \"\"\n",
		"duplicate device":     "devices:\n  - name: a\n  - name: a\n",
		"duplicate interface":  "devices:\n  - name: a\n    interfaces:\n      - name: e0\n      - name: e0\n",
		"empty interface name": "devices:\n  - name: a\n    interfaces:\n      - name: \"\"\n",
		"link to undeclared":   dev + "links:\n  - a: a:e0\n    b: b:e0\n",
		"link without colon":   dev + "links:\n  - a: a-e0\n    b: a:e1\n",
		"link empty name":      dev + "links:\n  - a: \"a:\"\n    b: a:e1\n",
		"link b without colon": dev + "links:\n  - a: a:e0\n    b: a-e1\n",
		"self link":            dev + "links:\n  - a: a:e0\n    b: a:e0\n",
		"interface cabled twice": dev + "  - name: b\n    interfaces:\n      - name: e0\n" +
			"links:\n  - a: a:e0\n    b: a:e1\n  - a: a:e0\n    b: b:e0\n",
	}
	for name, y := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := fake.Load(strings.NewReader(y)); err == nil {
				t.Error("Load succeeded, want error")
			}
		})
	}
}

func TestLoadFileMissing(t *testing.T) {
	if _, err := fake.LoadFile("testdata/does-not-exist.yaml"); err == nil {
		t.Error("LoadFile of missing file succeeded")
	}
}

func TestZeroConfigIsAdminUp(t *testing.T) {
	n := fake.New()
	for _, id := range []model.DeviceID{"a", "b"} {
		if err := n.AddDevice(id); err != nil {
			t.Fatalf("AddDevice: %v", err)
		}
		if err := n.AddInterface(ifc(string(id), "e0"), fake.InterfaceConfig{}); err != nil {
			t.Fatalf("AddInterface: %v", err)
		}
	}
	if err := n.AddLink(mustLink(t, ifc("a", "e0"), ifc("b", "e0"))); err != nil {
		t.Fatalf("AddLink: %v", err)
	}
	got := interfaces(t, drv(t, n, "a"))["e0"]
	if got.Admin != model.AdminUp || got.Oper != model.OperUp {
		t.Errorf("zero-config Interface = %+v, want admin and oper up", got)
	}

	// Admin unknown is still reachable through SetAdmin.
	if err := n.SetAdmin(ifc("a", "e0"), model.AdminUnknown); err != nil {
		t.Fatalf("SetAdmin: %v", err)
	}
	got = interfaces(t, drv(t, n, "a"))["e0"]
	if got.Admin != model.AdminUnknown || got.Oper != model.OperDown {
		t.Errorf("after SetAdmin(unknown) = %+v, want admin unknown, oper down", got)
	}
}

func TestBuildWithoutFixture(t *testing.T) {
	n := fake.New()
	if err := n.AddInterface(ifc("a", "e0"), fake.InterfaceConfig{}); err == nil {
		t.Error("AddInterface on unknown Device succeeded")
	}
	if err := n.AddDevice(""); err == nil {
		t.Error("AddDevice(\"\") succeeded")
	}
	if err := n.AddInterface(ifc("a", ""), fake.InterfaceConfig{}); err == nil {
		t.Error("AddInterface with empty name succeeded")
	}
}

// TestConcurrentUse runs Driver reads alongside Network changes; run
// with -race.
func TestConcurrentUse(t *testing.T) {
	n := load2x4(t)
	l := mustLink(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0"))
	ctx := context.Background()
	var wg sync.WaitGroup
	for _, id := range n.Devices() {
		d := drv(t, n, id)
		wg.Go(func() {
			for range 50 {
				_, _ = d.Interfaces(ctx)
				_, _ = d.Neighbors(ctx)
				_, _ = d.Counters(ctx)
			}
		})
	}
	wg.Go(func() {
		for i := range 50 {
			_ = n.SetLinkUp(l, i%2 == 0)
			_ = n.AddTraffic(ifc("leaf2", "Ethernet0"), 100, 1)
			_ = n.HideNeighbor(ifc("leaf3", "Ethernet0"))
			n.ResetNeighbor(ifc("leaf3", "Ethernet0"))
		}
	})
	wg.Wait()
}
