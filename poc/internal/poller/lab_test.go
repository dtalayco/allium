package poller_test

import (
	"context"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/labtest"
	"github.com/dtalayco/allium/poc/internal/poller"
)

// TestLabPoller runs the poller over the live lab, wired as
// cmd/allium wires it: SONiC Drivers sharing a ChassisMap, with
// chassis IDs learned only by Prepare on each pass. It checks that
// passes settle to no errors, inconsistencies or discrepancies, and
// that a flap shows as down and clears (make lab-test; see package
// labtest).
func TestLabPoller(t *testing.T) {
	cfgs := labtest.Switches(t)
	lab := labtest.Lab(t)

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
	p := poller.New(poller.Config{
		Drivers:  drivers,
		Intended: lab.Topology,
		Prepare:  func(ctx context.Context) error { return sonic.LearnChassis(ctx, chassis, sonics...) },
	})

	ctx := context.Background()
	// waitFor polls until ok accepts a Snapshot, and returns how long
	// that took.
	waitFor := func(what string, limit time.Duration, ok func(*poller.Snapshot) bool) time.Duration {
		t.Helper()
		start := time.Now()
		for {
			s := p.Poll(ctx)
			if s.Err != nil {
				t.Fatalf("pass %d: %v", s.Seq, s.Err)
			}
			if ok(s) {
				return time.Since(start)
			}
			if time.Since(start) > limit {
				t.Fatalf("%s: not within %v; pass %d: errors %v, inconsistencies %+v, discrepancies %+v",
					what, limit, s.Seq, s.Errors, s.Discovered.Inconsistencies, s.Discrepancies)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	clean := func(s *poller.Snapshot) bool {
		return len(s.Errors) == 0 && len(s.Discovered.Inconsistencies) == 0 && len(s.Discrepancies) == 0
	}

	// LLDP needs about 30 s after the lab boots.
	waitFor("lab matches topology.yml", 90*time.Second, clean)
	s := p.Latest()
	if got, want := len(s.Discovered.Topology.Links()), len(labtest.SwitchLinks(t)); got != want {
		t.Errorf("discovered %d Links, want %d", got, want)
	}
	if len(s.Managed) != len(lab.Switches) {
		t.Errorf("Managed = %v, want the lab's switches %v", s.Managed, lab.Switches)
	}

	flap := labtest.SwitchLinks(t)[0]
	labtest.SetLinkUp(t, flap, false)
	t.Cleanup(func() { labtest.SetLinkUp(t, flap, true) })
	took := waitFor("flap shows as down", 10*time.Second, func(s *poller.Snapshot) bool {
		ds := s.Discrepancies
		return len(s.Errors) == 0 && len(ds) == 1 && ds[0].Kind == intent.Down && *ds[0].Intended == flap
	})
	t.Logf("%s down: Down discrepancy after %v", flap, took.Round(100*time.Millisecond))

	labtest.SetLinkUp(t, flap, true)
	// The Link is back once LLDP sees it again, about 30 s.
	took = waitFor("flap clears", 90*time.Second, clean)
	t.Logf("%s up: clean after %v", flap, took.Round(100*time.Millisecond))
}
