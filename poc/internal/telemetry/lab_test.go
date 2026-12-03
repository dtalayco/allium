package telemetry_test

import (
	"context"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/labtest"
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
	c := telemetry.New(telemetry.Config{Drivers: drivers, Interval: time.Second, History: time.Minute})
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
