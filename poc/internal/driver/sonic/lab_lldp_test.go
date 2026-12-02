package sonic_test

import (
	"context"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/model"
)

// labTopology is the part of sonic-lab's topology.yml the test needs.
type labTopology struct {
	Topology struct {
		Switches map[string]any `yaml:"switches"`
		Links    []struct {
			Endpoints []struct {
				Device string `yaml:"device"`
				Port   string `yaml:"port"`
			} `yaml:"endpoints"`
		} `yaml:"links"`
	} `yaml:"topology"`
}

// expectedNeighbors reads the lab's topology.yml and returns, for each
// switch, the Neighbors LLDP should report: both ends of every
// switch-to-switch Link. Hosts do not run LLDP, so host Links are
// left out. Switch endpoints are named "<switch>-linux".
func expectedNeighbors(t *testing.T, path string) map[model.DeviceID][]driver.Neighbor {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var topo labTopology
	if err := yaml.Unmarshal(b, &topo); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	isSwitch := func(dev string) (model.DeviceID, bool) {
		name := strings.TrimSuffix(dev, "-linux")
		_, ok := topo.Topology.Switches[name]
		return model.DeviceID(name), ok
	}
	want := map[model.DeviceID][]driver.Neighbor{}
	for _, l := range topo.Topology.Links {
		if len(l.Endpoints) != 2 {
			t.Fatalf("%s: link with %d endpoints", path, len(l.Endpoints))
		}
		a, b := l.Endpoints[0], l.Endpoints[1]
		da, okA := isSwitch(a.Device)
		db, okB := isSwitch(b.Device)
		if !okA || !okB {
			continue
		}
		want[da] = append(want[da], driver.Neighbor{LocalInterface: a.Port, RemoteDevice: db, RemoteInterface: b.Port})
		want[db] = append(want[db], driver.Neighbor{LocalInterface: b.Port, RemoteDevice: da, RemoteInterface: a.Port})
	}
	for _, nbs := range want {
		slices.SortFunc(nbs, func(x, y driver.Neighbor) int {
			return strings.Compare(x.LocalInterface, y.LocalInterface)
		})
	}
	return want
}

// TestLabNeighbors checks that, once every switch's chassis ID is
// learned, LLDP neighbors match the lab topology from both ends. It
// needs ALLIUM_LAB_TOPOLOGY, the lab's topology.yml, as well as
// ALLIUM_LAB_SWITCHES.
func TestLabNeighbors(t *testing.T) {
	cfgs := labSwitches(t)
	path := os.Getenv("ALLIUM_LAB_TOPOLOGY")
	if path == "" {
		t.Skip("ALLIUM_LAB_TOPOLOGY not set; run 'make lab-test' with the lab up")
	}
	want := expectedNeighbors(t, path)

	ctx := context.Background()
	chassis := &sonic.ChassisMap{}
	var drivers []*sonic.Driver
	for _, cfg := range cfgs {
		cfg.Chassis = chassis
		drivers = append(drivers, newDriver(t, cfg))
	}
	if err := sonic.LearnChassis(ctx, chassis, drivers...); err != nil {
		t.Fatal(err)
	}

	// LLDP takes about 30 s after boot to find neighbors, so a freshly
	// started lab may need a little time.
	deadline := time.Now().Add(90 * time.Second)
	for _, d := range drivers {
		for {
			got, err := d.Neighbors(ctx)
			if err != nil {
				t.Fatalf("%s: %v", d.Device(), err)
			}
			// topology.yml has no chassis IDs. Check each one resolves
			// to the reported Device, then compare without them.
			for i, nb := range got {
				if dev, _ := chassis.Lookup(nb.RemoteChassisID); dev != nb.RemoteDevice {
					t.Errorf("%s %s: chassis ID %q maps to %q, but RemoteDevice is %q",
						d.Device(), nb.LocalInterface, nb.RemoteChassisID, dev, nb.RemoteDevice)
				}
				got[i].RemoteChassisID = ""
			}
			w := want[d.Device()]
			if reflect.DeepEqual(got, w) {
				t.Logf("%s: %d neighbors, as in the topology", d.Device(), len(got))
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("%s Neighbors =\n  %+v\nwant\n  %+v", d.Device(), got, w)
				break
			}
			time.Sleep(2 * time.Second)
		}
	}
}
