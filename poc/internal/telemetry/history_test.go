package telemetry_test

import (
	"context"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/telemetry"
)

// SeriesRates looks back only as far as WindowRates can reach, so it
// must agree with WindowRates over every whole prefix. The history
// has jittered times, missed refreshes, idle stretches, gaps and
// resets.
func TestSeriesRatesMatchesWindowRates(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	var h []model.Counters
	now := t0
	var c model.Counters
	for range 400 {
		switch p := rng.IntN(100); {
		case p < 5: // reset
			c = model.Counters{}
		case p < 20: // missed refresh or idle: values repeat
		case p < 25: // a gap in polling
			now = now.Add(time.Duration(2+rng.IntN(8)) * time.Second)
		default:
			c.OutOctets += uint64(rng.IntN(5000))
			c.InPackets += uint64(rng.IntN(50))
		}
		now = now.Add(time.Duration(700+rng.IntN(600)) * time.Millisecond)
		c.Time = now
		h = append(h, c)
	}
	for _, window := range []time.Duration{2 * time.Second, 5 * time.Second, 30 * time.Second} {
		got := telemetry.SeriesRates(h, window, time.Second)
		if len(got) != len(h) {
			t.Fatalf("window %v: %d rates for %d samples", window, len(got), len(h))
		}
		some := 0
		for i := range h {
			want, ok := telemetry.WindowRates(h[:i+1], window, time.Second)
			switch {
			case ok != (got[i] != nil):
				t.Errorf("window %v, sample %d: rates %v, want ok = %v", window, i, got[i], ok)
			case ok && *got[i] != want:
				t.Errorf("window %v, sample %d: rates %+v, want %+v", window, i, *got[i], want)
			case ok:
				some++
			}
		}
		if some < len(h)/2 {
			t.Errorf("window %v: only %d of %d samples have rates", window, some, len(h))
		}
	}
	if got := telemetry.SeriesRates(nil, time.Second, time.Second); len(got) != 0 {
		t.Errorf("SeriesRates(nil) = %v, want empty", got)
	}
}

func TestRatedHistory(t *testing.T) {
	n, drivers, clk := setup(t)
	c := mustNew(t, telemetry.Config{Drivers: drivers, Now: clk.Now})
	leaf := ifc("leaf1", "Ethernet0")

	if h := c.RatedHistory(leaf); len(h) != 0 {
		t.Errorf("before polling: %d samples, want none", len(h))
	}
	if !c.Now().Equal(clk.Now()) {
		t.Errorf("Now = %v, want the configured clock's %v", c.Now(), clk.Now())
	}
	c.Poll(context.Background())
	poll(c, clk, 6, func() {
		if err := n.AddTraffic(leaf, 1000, 10); err != nil {
			t.Fatal(err)
		}
	})
	if err := n.ResetCounters(leaf); err != nil {
		t.Fatal(err)
	}
	poll(c, clk, 1, nil)

	h := c.RatedHistory(leaf)
	if len(h) != 8 {
		t.Fatalf("%d samples, want 8", len(h))
	}
	if h[0].Rates != nil {
		t.Errorf("first sample has rates %+v, want none", *h[0].Rates)
	}
	for i := 1; i < 7; i++ {
		r := h[i].Rates
		if r == nil || r.OutBps != 8000 || !r.To.Equal(h[i].Time) {
			t.Errorf("sample %d: rates %+v, want 8000 b/s out to its own time", i, r)
		}
	}
	if h[7].Rates != nil {
		t.Errorf("sample after a reset has rates %+v, want none", *h[7].Rates)
	}
	// The samples are the same as History's.
	for i, s := range c.History(leaf) {
		if s != h[i].Counters {
			t.Errorf("sample %d = %+v, History has %+v", i, h[i].Counters, s)
		}
	}
	if h := c.RatedHistory(ifc("leaf9", "Ethernet0")); h != nil {
		t.Errorf("unknown Device: %v, want nil", h)
	}
}
