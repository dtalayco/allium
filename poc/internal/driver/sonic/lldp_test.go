package sonic_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/redis/redistest"
)

// Chassis IDs in the recorded data.
const (
	leaf1Chassis  = "4e:a9:5c:67:d5:54"
	spine1Chassis = "be:f0:39:39:92:9c"
	spine2Chassis = "02:ae:68:92:00:84"
	leaf2Chassis  = "4e:be:62:e5:96:53"
	leaf3Chassis  = "76:4b:8b:89:ba:c1"
	leaf4Chassis  = "42:fc:35:15:b2:8d"
)

// startRecorded serves testdata/<name>.json.
func startRecorded(t *testing.T, name string) *redistest.Server {
	t.Helper()
	data, err := redistest.LoadData("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := redistest.Start(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func startData(t *testing.T, data redistest.Data) *redistest.Server {
	t.Helper()
	s, err := redistest.Start(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestNeighborsRecorded(t *testing.T) {
	ctx := context.Background()
	chassis := &sonic.ChassisMap{}
	drivers := map[string]*sonic.Driver{}
	var all []*sonic.Driver
	for _, sw := range []string{"leaf1", "spine1", "spine2"} {
		s := startRecorded(t, sw)
		d := newDriver(t, sonic.Config{Device: model.DeviceID(sw), Addr: s.Addr(), Chassis: chassis})
		drivers[sw] = d
		all = append(all, d)
	}
	if err := sonic.LearnChassis(ctx, chassis, all...); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]model.DeviceID{leaf1Chassis: "leaf1", spine1Chassis: "spine1", spine2Chassis: "spine2"} {
		if got, ok := chassis.Lookup(id); !ok || got != want {
			t.Errorf("Lookup(%s) = %q, %v; want %q", id, got, ok, want)
		}
	}

	// leaf2..leaf4 are not loaded, so spine ports to them have an
	// unidentified remote. Order is lexical.
	want := map[string][]driver.Neighbor{
		"leaf1": {
			{LocalInterface: "Ethernet0", RemoteDevice: "spine1", RemoteInterface: "Ethernet0", RemoteChassisID: spine1Chassis},
			{LocalInterface: "Ethernet4", RemoteDevice: "spine2", RemoteInterface: "Ethernet0", RemoteChassisID: spine2Chassis},
		},
		"spine1": {
			{LocalInterface: "Ethernet0", RemoteDevice: "leaf1", RemoteInterface: "Ethernet0", RemoteChassisID: leaf1Chassis},
			{LocalInterface: "Ethernet12", RemoteInterface: "Ethernet0", RemoteChassisID: leaf4Chassis},
			{LocalInterface: "Ethernet4", RemoteInterface: "Ethernet0", RemoteChassisID: leaf2Chassis},
			{LocalInterface: "Ethernet8", RemoteInterface: "Ethernet0", RemoteChassisID: leaf3Chassis},
		},
		"spine2": {
			{LocalInterface: "Ethernet0", RemoteDevice: "leaf1", RemoteInterface: "Ethernet4", RemoteChassisID: leaf1Chassis},
			{LocalInterface: "Ethernet12", RemoteInterface: "Ethernet4", RemoteChassisID: leaf4Chassis},
			{LocalInterface: "Ethernet4", RemoteInterface: "Ethernet4", RemoteChassisID: leaf2Chassis},
			{LocalInterface: "Ethernet8", RemoteInterface: "Ethernet4", RemoteChassisID: leaf3Chassis},
		},
	}
	for sw, w := range want {
		got, err := drivers[sw].Neighbors(ctx)
		if err != nil {
			t.Fatalf("%s: %v", sw, err)
		}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("%s Neighbors =\n  %+v\nwant\n  %+v", sw, got, w)
		}
	}
}

func TestNeighborsWithoutChassisMap(t *testing.T) {
	s := startRecorded(t, "leaf1")
	d := newDriver(t, sonic.Config{Addr: s.Addr()})
	got, err := d.Neighbors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []driver.Neighbor{
		{LocalInterface: "Ethernet0", RemoteInterface: "Ethernet0", RemoteChassisID: spine1Chassis},
		{LocalInterface: "Ethernet4", RemoteInterface: "Ethernet0", RemoteChassisID: spine2Chassis},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Neighbors = %+v, want %+v", got, want)
	}
}

func TestNeighborsRemotePort(t *testing.T) {
	appl := sonic.DefaultDBs.Appl
	s := startData(t, redistest.Data{appl: {
		"LLDP_ENTRY_TABLE:Ethernet0": {"lldp_rem_port_desc": "Ethernet8", "lldp_rem_port_id": "fortyGigE0/8", "lldp_rem_chassis_id": "AA:BB:CC:00:00:01"},
		// An alias is not an Interface name, so this one is skipped.
		"LLDP_ENTRY_TABLE:Ethernet4": {"lldp_rem_port_id": "fortyGigE0/4"},
		"LLDP_ENTRY_TABLE:Ethernet8": {"lldp_rem_chassis_id": "aa:bb:cc:00:00:02"},
	}})
	chassis := &sonic.ChassisMap{}
	chassis.Set("aa:bb:cc:00:00:01", "spine9") // matched regardless of case
	d := newDriver(t, sonic.Config{Addr: s.Addr(), Chassis: chassis})
	got, err := d.Neighbors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []driver.Neighbor{
		{LocalInterface: "Ethernet0", RemoteDevice: "spine9", RemoteInterface: "Ethernet8", RemoteChassisID: "AA:BB:CC:00:00:01"},
		// Ethernet4 and Ethernet8 have no remote port name.
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Neighbors = %+v, want %+v", got, want)
	}
}

func TestNeighborsNone(t *testing.T) {
	s := startData(t, redistest.Data{})
	d := newDriver(t, sonic.Config{Addr: s.Addr()})
	got, err := d.Neighbors(context.Background())
	if err != nil || len(got) != 0 {
		t.Errorf("Neighbors = %v, %v; want none", got, err)
	}
}

func TestChassisID(t *testing.T) {
	ctx := context.Background()
	cfg, appl := sonic.DefaultDBs.Config, sonic.DefaultDBs.Appl

	s := startRecorded(t, "leaf1")
	d := newDriver(t, sonic.Config{Addr: s.Addr()})
	if id, err := d.ChassisID(ctx); err != nil || id != leaf1Chassis {
		t.Errorf("ChassisID = %q, %v; want %q", id, err, leaf1Chassis)
	}

	// Before LLDP starts: the MAC from DEVICE_METADATA.
	s = startData(t, redistest.Data{cfg: {"DEVICE_METADATA|localhost": {"mac": "aa:bb:cc:dd:ee:ff"}}})
	d = newDriver(t, sonic.Config{Addr: s.Addr()})
	if id, err := d.ChassisID(ctx); err != nil || id != "aa:bb:cc:dd:ee:ff" {
		t.Errorf("ChassisID fallback = %q, %v", id, err)
	}

	s = startData(t, redistest.Data{appl: {"LLDP_LOC_CHASSIS": {"lldp_loc_sys_name": "x"}}})
	d = newDriver(t, sonic.Config{Addr: s.Addr()})
	if _, err := d.ChassisID(ctx); err == nil || errors.Is(err, driver.ErrUnreachable) {
		t.Errorf("no chassis ID: err = %v, want a non-Unreachable error", err)
	}

	_ = d.Close()
	if _, err := d.ChassisID(ctx); !errors.Is(err, driver.ErrClosed) {
		t.Errorf("after Close: err = %v, want ErrClosed", err)
	}
}

func TestChassisMap(t *testing.T) {
	var nilMap *sonic.ChassisMap
	if _, ok := nilMap.Lookup("x"); ok {
		t.Error("nil map Lookup found something")
	}

	var m sonic.ChassisMap // zero value is usable
	if _, ok := m.Lookup("x"); ok {
		t.Error("empty map Lookup found something")
	}
	m.Set("AA:00", "leaf1")
	m.Set("bb:00", "leaf2")
	// leaf1 gets a new MAC, as when the lab is recreated.
	m.Set("cc:00", "leaf1")
	if _, ok := m.Lookup("aa:00"); ok {
		t.Error("leaf1's old chassis ID still maps")
	}
	for id, want := range map[string]model.DeviceID{"CC:00": "leaf1", "bb:00": "leaf2"} {
		if got, ok := m.Lookup(id); !ok || got != want {
			t.Errorf("Lookup(%s) = %q, %v; want %q", id, got, ok, want)
		}
	}
}

func TestLearnChassisPartialFailure(t *testing.T) {
	ctx := context.Background()
	good := startRecorded(t, "leaf1")
	bad := startRecorded(t, "spine1")
	badAddr := bad.Addr()
	bad.Close()

	m := &sonic.ChassisMap{}
	err := sonic.LearnChassis(ctx, m,
		newDriver(t, sonic.Config{Device: "spine1", Addr: badAddr}),
		newDriver(t, sonic.Config{Device: "leaf1", Addr: good.Addr()}),
	)
	if !errors.Is(err, driver.ErrUnreachable) {
		t.Errorf("err = %v, want ErrUnreachable for spine1", err)
	}
	if dev, ok := m.Lookup(leaf1Chassis); !ok || dev != "leaf1" {
		t.Errorf("leaf1 not learned after spine1 failed: %q, %v", dev, ok)
	}
}
