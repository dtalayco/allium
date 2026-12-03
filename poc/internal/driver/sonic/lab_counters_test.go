package sonic_test

import (
	"context"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/labtest"
)

// TestLabCounters checks, against the live lab, that counters cover
// every port, never go backwards, and follow the traffic lab-test.sh
// sends from one host to another (make lab-test; see package
// labtest).
func TestLabCounters(t *testing.T) {
	from, _ := labtest.Traffic(t)
	lab := labtest.Lab(t)
	links := lab.Topology.LinksOf(from)
	if len(links) != 1 {
		t.Fatalf("%s has %d Links in topology.yml, want 1", from, len(links))
	}
	// port is the switch end of the traffic source's Link.
	port := links[0].A()
	if port.Device == from {
		port = links[0].B()
	}

	var cfgFound bool
	for _, cfg := range labtest.Switches(t) {
		if cfg.Device != port.Device {
			continue
		}
		cfgFound = true
		d := newDriver(t, cfg)
		ctx := context.Background()
		first, err := d.Counters(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(first) != 32 {
			t.Errorf("counters for %d ports, want 32", len(first))
		}
		// SONiC refreshes counters every second (A1); wait for a few
		// refreshes.
		time.Sleep(3 * time.Second)
		second, err := d.Counters(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for name, c1 := range first {
			c2, ok := second[name]
			switch {
			case !ok:
				t.Errorf("%s missing from the second sample", name)
			case c2.InOctets < c1.InOctets || c2.OutOctets < c1.OutOctets ||
				c2.InPackets < c1.InPackets || c2.OutPackets < c1.OutPackets:
				t.Errorf("%s went backwards: %+v then %+v", name, c1, c2)
			case !c2.Time.After(c1.Time):
				t.Errorf("%s: Time did not advance: %v then %v", name, c1.Time, c2.Time)
			}
		}
		c1, c2 := first[port.Name], second[port.Name]
		secs := c2.Time.Sub(c1.Time).Seconds()
		in := float64(c2.InOctets-c1.InOctets) / secs
		out := float64(c2.OutOctets-c1.OutOctets) / secs
		t.Logf("%s: %.0f B/s in, %.0f B/s out, over %.1f s", port, in, out, secs)
		// About 80 KB/s each way (see labtest.Traffic). The bound is
		// well above background traffic, and leaves room for SONiC's
		// once-a-second refresh.
		if in < 20_000 || out < 20_000 {
			t.Errorf("%s: %.0f B/s in, %.0f B/s out; want over 20 KB/s each way from %s's pings", port, in, out, from)
		}
	}
	if !cfgFound {
		t.Fatalf("%s's switch %s is not among the lab switches", from, port.Device)
	}
}
