package discovery_test

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/discovery"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/labtest"
	"github.com/dtalayco/allium/poc/internal/model"
)

// TestLabDiscovery checks that discovery against the live lab finds
// exactly the lab's switch-to-switch Links, with no Inconsistencies
// (make lab-test; see package labtest).
func TestLabDiscovery(t *testing.T) {
	cfgs := labtest.Switches(t)
	want := labtest.SwitchLinks(t)
	slices.SortFunc(want, model.Link.Compare)

	ctx := context.Background()
	chassis := &sonic.ChassisMap{}
	var sonics []*sonic.Driver
	var drivers []driver.Driver
	for _, cfg := range cfgs {
		cfg.Chassis = chassis
		d, err := sonic.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		sonics = append(sonics, d)
		drivers = append(drivers, d)
	}
	if err := sonic.LearnChassis(ctx, chassis, sonics...); err != nil {
		t.Fatal(err)
	}

	// LLDP needs about 30 s after a switch boots.
	deadline := time.Now().Add(90 * time.Second)
	for {
		reports, errs := discovery.Collect(ctx, drivers)
		if len(errs) != 0 {
			t.Fatalf("collect errors: %v", errs)
		}
		res, err := discovery.Build(reports)
		if err != nil {
			t.Fatal(err)
		}
		got := res.Topology.Links()
		if reflect.DeepEqual(got, want) && len(res.Inconsistencies) == 0 {
			t.Logf("%d Links discovered, as in the topology; %d Devices", len(got), len(res.Topology.Devices()))
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("discovered Links =\n  %v\nwant\n  %v\ninconsistencies: %+v", got, want, res.Inconsistencies)
		}
		time.Sleep(2 * time.Second)
	}
}
