package sonic_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/labtest"
	"github.com/dtalayco/allium/poc/internal/model"
)

// expectedNeighbors returns, for each switch, the Neighbors LLDP should
// report: both ends of every switch-to-switch Link in the lab.
func expectedNeighbors(t *testing.T) map[model.DeviceID][]driver.Neighbor {
	t.Helper()
	want := map[model.DeviceID][]driver.Neighbor{}
	for _, l := range labtest.SwitchLinks(t) {
		for _, end := range l.Ends() {
			peer, _ := l.Peer(end)
			want[end.Device] = append(want[end.Device], driver.Neighbor{
				LocalInterface: end.Name, RemoteDevice: peer.Device, RemoteInterface: peer.Name,
			})
		}
	}
	for _, nbs := range want {
		slices.SortFunc(nbs, func(x, y driver.Neighbor) int {
			return strings.Compare(x.LocalInterface, y.LocalInterface)
		})
	}
	return want
}

// TestLabNeighbors checks that, once every switch's chassis ID is
// learned, LLDP neighbors match the lab topology from both ends.
func TestLabNeighbors(t *testing.T) {
	cfgs := labtest.Switches(t)
	want := expectedNeighbors(t)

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
