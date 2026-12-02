package intent_test

import (
	"context"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/discovery"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/labtest"
)

// TestLabFlap checks, against the live lab (make lab-test), that the
// lab matches its topology.yml, that flapping a Link through webmesh
// shows up as a Down discrepancy, and that it clears when the Link
// returns.
func TestLabFlap(t *testing.T) {
	cfgs := labtest.Switches(t)
	lab := labtest.Lab(t)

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

	diff := func() []intent.Discrepancy {
		reports, errs := discovery.Collect(ctx, drivers)
		if len(errs) != 0 {
			t.Fatalf("collect errors: %v", errs)
		}
		res, err := discovery.Build(reports)
		if err != nil {
			t.Fatal(err)
		}
		return intent.Compare(lab.Topology, res.Topology, res.Operational, lab.Switches)
	}
	// waitFor polls until ok accepts the differences, and returns how
	// long that took.
	waitFor := func(what string, limit time.Duration, ok func([]intent.Discrepancy) bool) time.Duration {
		t.Helper()
		start := time.Now()
		for {
			ds := diff()
			if ok(ds) {
				return time.Since(start)
			}
			if time.Since(start) > limit {
				t.Fatalf("%s: not within %v; differences: %+v", what, limit, ds)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	none := func(ds []intent.Discrepancy) bool { return len(ds) == 0 }

	// LLDP needs about 30 s after the lab boots.
	waitFor("lab matches topology.yml", 90*time.Second, none)

	flap := labtest.SwitchLinks(t)[0]
	labtest.SetLinkUp(t, flap, false)
	t.Cleanup(func() { labtest.SetLinkUp(t, flap, true) })
	took := waitFor("flap shows as down", 10*time.Second, func(ds []intent.Discrepancy) bool {
		return len(ds) == 1 && ds[0].Kind == intent.Down && *ds[0].Intended == flap
	})
	t.Logf("%s down: Down discrepancy after %v", flap, took.Round(100*time.Millisecond))

	labtest.SetLinkUp(t, flap, true)
	// The Link is back once LLDP sees it again, about 30 s.
	took = waitFor("flap clears", 90*time.Second, none)
	t.Logf("%s up: no differences after %v", flap, took.Round(100*time.Millisecond))
}
