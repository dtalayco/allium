package telemetry_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/labtest"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/poller"
	"github.com/dtalayco/allium/poc/internal/telemetry"
)

// TestLabCollector runs the Collector against the live lab for a few
// seconds, and checks that the traffic source's switch port gains
// about one sample per interval and that its counters follow the
// lab-test.sh pings (make lab-test; see package labtest).
func TestLabCollector(t *testing.T) {
	from, _ := labtest.Traffic(t)
	lab := labtest.Lab(t)
	links := lab.Topology.LinksOf(from)
	if len(links) != 1 {
		t.Fatalf("%s has %d Links in topology.yml, want 1", from, len(links))
	}
	port := links[0].A()
	if port.Device == from {
		port = links[0].B()
	}

	var drivers []driver.Driver
	for _, cfg := range labtest.Switches(t) {
		d, err := sonic.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		drivers = append(drivers, d)
	}
	c := mustNew(t, telemetry.Config{Drivers: drivers, Interval: time.Second, History: time.Minute})
	ctx, cancel := context.WithTimeout(context.Background(), 5500*time.Millisecond)
	defer cancel()
	_ = c.Run(ctx)

	h := c.History(port)
	t.Logf("%s: %d samples in 5.5 s", port, len(h))
	if len(h) < 5 || len(h) > 7 {
		t.Errorf("%s has %d samples, want about 6 (one per second)", port, len(h))
	}
	for i := 1; i < len(h); i++ {
		if h[i].InOctets < h[i-1].InOctets || !h[i].Time.After(h[i-1].Time) {
			t.Errorf("sample %d: %+v after %+v, want counters and time to advance", i, h[i], h[i-1])
		}
	}
	if n := len(h); n >= 2 {
		secs := h[n-1].Time.Sub(h[0].Time).Seconds()
		in := float64(h[n-1].InOctets-h[0].InOctets) / secs
		t.Logf("%s: %.0f B/s in over %.1f s", port, in, secs)
		if in < 20_000 {
			t.Errorf("%s: %.0f B/s in, want over 20 KB/s from %s's pings", port, in, from)
		}
	}
	for _, id := range c.Devices() {
		if s, _ := c.Status(id); s.Stale() {
			t.Errorf("%s: status %+v, want current", id, s)
		}
	}
}

// TestLabRates runs the Collector against the live lab for a rate
// window and checks Link rates against the lab-test.sh pings: on the
// traffic source's host Link and its leaf's uplinks they follow the
// pings, both ends of a busy Link agree, and Links off the path are
// near idle (make lab-test; see package labtest).
func TestLabRates(t *testing.T) {
	from, to := labtest.Traffic(t)
	lab := labtest.Lab(t)
	hostLink := func(h model.DeviceID) (model.Link, model.InterfaceID) {
		links := lab.Topology.LinksOf(h)
		if len(links) != 1 {
			t.Fatalf("%s has %d Links in topology.yml, want 1", h, len(links))
		}
		port := links[0].A()
		if port.Device == h {
			port = links[0].B()
		}
		return links[0], port
	}
	srcLink, srcPort := hostLink(from)
	_, dstPort := hostLink(to)

	var drivers []driver.Driver
	for _, cfg := range labtest.Switches(t) {
		d, err := sonic.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		drivers = append(drivers, d)
	}
	c := mustNew(t, telemetry.Config{Drivers: drivers, Interval: time.Second, History: time.Minute})
	// A window and a bit, so the rates span the whole window.
	ctx, cancel := context.WithTimeout(context.Background(), telemetry.DefaultWindow+2500*time.Millisecond)
	defer cancel()
	_ = c.Run(ctx)
	// Oper state and speeds, as the topology pass supplies them.
	pass := poller.New(poller.Config{Drivers: drivers}).Poll(context.Background())
	if pass.Err != nil || len(pass.Errors) > 0 {
		t.Fatalf("topology pass: %v, %v", pass.Err, pass.Errors)
	}
	op := pass.Discovered.Operational

	// The pings are about 80 KB/s each way (labtest.Traffic);
	// background traffic is under 1 KB/s.
	const busy, idle = 8 * 20_000, 8 * 5_000 // b/s
	views := func(d telemetry.Direction) []*telemetry.Flow { return []*telemetry.Flow{d.Sent, d.Received} }
	logDir := func(d telemetry.Direction) {
		t.Helper()
		for _, f := range views(d) {
			if f != nil && f.Utilization != nil {
				t.Logf("%s -> %s: %.0f b/s, utilization %.2g", d.From, d.To, f.Bps, *f.Utilization)
			}
		}
	}

	// The source's host Link: the switch end sees the pings in and the
	// replies out. The host is not managed, so it has no view.
	lr := c.LinkRates(srcLink, op)
	for _, d := range []telemetry.Direction{lr.AB, lr.BA} {
		logDir(d)
		f := d.Received
		if d.From == srcPort {
			f = d.Sent
		}
		switch {
		case f == nil:
			t.Errorf("%s -> %s: no rate at %s", d.From, d.To, srcPort)
		case f.Bps < busy:
			t.Errorf("%s -> %s: %.0f b/s, want over %d from the pings", d.From, d.To, f.Bps, busy)
		case f.Utilization == nil || !near(*f.Utilization, f.Bps/float64(mustSpeed(t, op, srcPort))):
			t.Errorf("%s -> %s: utilization %v, want b/s over speed", d.From, d.To, f.Utilization)
		}
	}

	// The fabric: the source leaf sends the pings up, over one or both
	// spines, and Links that touch neither leaf are idle.
	srcLeaf, dstLeaf := srcPort.Device, dstPort.Device
	var up float64
	for _, l := range labtest.SwitchLinks(t) {
		lr := c.LinkRates(l, op)
		for _, d := range []telemetry.Direction{lr.AB, lr.BA} {
			logDir(d)
			if d.Sent == nil || d.Received == nil {
				t.Errorf("%s -> %s: a view is missing: %+v, %+v", d.From, d.To, d.Sent, d.Received)
				continue
			}
			s, r := d.Sent.Bps, d.Received.Bps
			if s > busy && math.Abs(s-r) > 0.2*s {
				t.Errorf("%s -> %s: ends disagree: %.0f b/s sent, %.0f received", d.From, d.To, s, r)
			}
			if d.From.Device == srcLeaf && srcLeaf != dstLeaf {
				up += s
			}
			if d.From.Device != srcLeaf && d.To.Device != srcLeaf &&
				d.From.Device != dstLeaf && d.To.Device != dstLeaf && (s > idle || r > idle) {
				t.Errorf("%s -> %s: %.0f b/s sent, %.0f received; want under %d off the traffic path",
					d.From, d.To, s, r, idle)
			}
		}
	}
	if srcLeaf != dstLeaf && up < busy {
		t.Errorf("%s uplinks: %.0f b/s out in all, want over %d from the pings", srcLeaf, up, busy)
	}
}

func mustSpeed(t *testing.T, op *model.Operational, i model.InterfaceID) uint64 {
	t.Helper()
	s, ok := op.Interface(i)
	if !ok || s.SpeedBps == 0 {
		t.Fatalf("%s: no speed in Operational State", i)
	}
	return s.SpeedBps
}
