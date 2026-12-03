package telemetry_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/telemetry"
)

var t0 = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

// samples returns one sample a second from t0, with OutOctets set to
// each of vals.
func samples(vals ...uint64) []model.Counters { return spaced(time.Second, vals...) }

// spaced returns one sample every d from t0, with OutOctets set to
// each of vals.
func spaced(d time.Duration, vals ...uint64) []model.Counters {
	var h []model.Counters
	for i, v := range vals {
		h = append(h, model.Counters{OutOctets: v, Time: t0.Add(time.Duration(i) * d)})
	}
	return h
}

func near(got, want float64) bool { return math.Abs(got-want) <= 1e-9*math.Max(1, math.Abs(want)) }

func TestWindowRates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		h      []model.Counters
		window time.Duration
		ok     bool
		bps    float64 // OutBps
		from   int     // index of the sample From should be
		to     int     // and To
	}{
		{name: "none", h: nil},
		{name: "one sample", h: samples(100)},
		{name: "two samples", h: samples(100, 200), window: 5 * time.Second, ok: true, bps: 800, from: 0, to: 1},
		{name: "steady, longer than the window", h: samples(0, 100, 200, 300, 400, 500, 600, 700),
			window: 5 * time.Second, ok: true, bps: 800, from: 2, to: 7},
		{name: "burst averaged over the window", h: samples(0, 0, 0, 0, 5000, 5000, 5000),
			window: 5 * time.Second, ok: true, bps: 8000, from: 0, to: 5},
		{name: "idle", h: samples(7, 7, 7, 7, 7, 7, 7, 7),
			window: 5 * time.Second, ok: true, bps: 0, from: 1, to: 6},
		// A read that saw no refresh repeats the values before it. At
		// the newest end, the earlier sample with those values is
		// used: a naive rate would be (600-200)/5 s.
		{name: "missed refresh at the newest end", h: samples(0, 100, 200, 300, 400, 500, 600, 600),
			window: 5 * time.Second, ok: true, bps: 800, from: 2, to: 6},
		// At the oldest end, likewise: a naive rate would be
		// (700-200)/4 s.
		{name: "missed refresh at the oldest end", h: samples(0, 100, 200, 200, 400, 500, 600, 700),
			window: 4 * time.Second, ok: true, bps: 800, from: 2, to: 7},
		// Two seconds apart, a repeat is idle, not a missed refresh.
		{name: "slow polls keep the newest sample", h: spaced(2*time.Second, 0, 200, 400, 400),
			window: 5 * time.Second, ok: true, bps: 8 * 50, from: 1, to: 3},
		{name: "reset is no rate", h: samples(100, 200, 300, 50), window: 5 * time.Second},
		{name: "rates restart after a reset", h: samples(100, 200, 300, 50, 150),
			window: 5 * time.Second, ok: true, bps: 800, from: 3, to: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := telemetry.WindowRates(tc.h, tc.window, time.Second)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (rates %+v)", ok, tc.ok, r)
			}
			if !ok {
				return
			}
			if !near(r.OutBps, tc.bps) || r.InBps != 0 || r.OutPps != 0 {
				t.Errorf("OutBps = %v, want %v; InBps %v, OutPps %v, want 0", r.OutBps, tc.bps, r.InBps, r.OutPps)
			}
			if !r.From.Equal(tc.h[tc.from].Time) || !r.To.Equal(tc.h[tc.to].Time) {
				t.Errorf("from %v to %v, want samples %d to %d", r.From, r.To, tc.from, tc.to)
			}
		})
	}
}

// A reset in any counter is a reset, and samples at the same time
// give no rate.
func TestWindowRatesEdges(t *testing.T) {
	h := samples(100, 200, 300)
	h[2].InErrors = 0
	h[1].InErrors = 5
	if r, ok := telemetry.WindowRates(h, 5*time.Second, time.Second); ok {
		t.Errorf("errors counter went down: rates %+v, want none", r)
	}
	h = samples(100, 200)
	h[1].Time = h[0].Time
	if r, ok := telemetry.WindowRates(h, 5*time.Second, time.Second); ok {
		t.Errorf("two samples at one time: rates %+v, want none", r)
	}
}

// poll ticks the clock (except before the first poll) and polls,
// polls times.
func poll(c *telemetry.Collector, clk *clock, times int, before func()) {
	for range times {
		if before != nil {
			before()
		}
		clk.tick()
		c.Poll(context.Background())
	}
}

func TestCollectorRates(t *testing.T) {
	n, drivers, clk := setup(t)
	c := mustNew(t, telemetry.Config{Drivers: drivers, Now: clk.Now})
	leaf := ifc("leaf1", "Ethernet0")

	if _, ok := c.Rates(leaf); ok {
		t.Error("Rates before polling: ok = true")
	}
	c.Poll(context.Background())
	if _, ok := c.Rates(leaf); ok {
		t.Error("Rates after one poll: ok = true")
	}
	// 1000 octets and 10 packets out a second, 2 errors and 1 discard
	// in.
	steady := func() {
		if err := n.AddTraffic(leaf, 1000, 10); err != nil {
			t.Fatal(err)
		}
		if err := n.AddCounters(leaf, model.Counters{InErrors: 2, InDiscards: 1}); err != nil {
			t.Fatal(err)
		}
	}
	poll(c, clk, 10, steady)
	r, ok := c.Rates(leaf)
	want := telemetry.Rates{OutBps: 8000, OutPps: 10, InErrorsPerSec: 2, InDiscardsPerSec: 1,
		From: clk.Now().Add(-telemetry.DefaultWindow), To: clk.Now()}
	if !ok || r != want {
		t.Errorf("Rates = %+v, %v; want %+v", r, ok, want)
	}
	// The peer counts it in.
	if r, ok := c.Rates(ifc("spine1", "Ethernet0")); !ok || r.InBps != 8000 || r.InPps != 10 || r.OutBps != 0 {
		t.Errorf("peer Rates = %+v, %v; want 8000 b/s and 10 p/s in", r, ok)
	}
	if _, ok := c.Rates(ifc("leaf1", "Ethernet99")); ok {
		t.Error("Rates of an unknown Interface: ok = true")
	}
	if _, ok := c.Rates(ifc("leaf9", "Ethernet0")); ok {
		t.Error("Rates of an unknown Device: ok = true")
	}
}

func TestCollectorRatesBurst(t *testing.T) {
	n, drivers, clk := setup(t)
	c := mustNew(t, telemetry.Config{Drivers: drivers, Now: clk.Now})
	leaf := ifc("leaf1", "Ethernet0")
	poll(c, clk, 6, nil)
	if err := n.AddTraffic(leaf, 50_000, 50); err != nil {
		t.Fatal(err)
	}
	// The burst stays in the 5 s window for 5 polls, smoothed over
	// it. Idle ends of the window may move back up to 1.5 s (see
	// WindowRates), so the span is 5 to 6.5 s.
	for i := range 5 {
		poll(c, clk, 1, nil)
		r, ok := c.Rates(leaf)
		span := r.To.Sub(r.From)
		if !ok || span < 5*time.Second || span > 6500*time.Millisecond ||
			!near(r.OutBps*span.Seconds(), 8*50_000) || !near(r.OutPps*span.Seconds(), 50) {
			t.Errorf("poll %d after the burst: Rates = %+v, %v; want 50000 octets and 50 packets over 5 to 6.5 s",
				i+1, r, ok)
		}
	}
	poll(c, clk, 1, nil)
	if r, ok := c.Rates(leaf); !ok || r.OutBps != 0 {
		t.Errorf("burst out of the window: Rates = %+v, %v; want 0", r, ok)
	}
}

// A reset gives no rate for one interval, and never a negative or huge
// one (the open criterion from #14).
func TestCollectorRatesReset(t *testing.T) {
	n, drivers, clk := setup(t)
	c := mustNew(t, telemetry.Config{Drivers: drivers, Now: clk.Now})
	leaf := ifc("leaf1", "Ethernet0")
	steady := func() {
		if err := n.AddTraffic(leaf, 1000, 10); err != nil {
			t.Fatal(err)
		}
	}
	poll(c, clk, 6, steady)

	for _, reset := range []struct {
		name string
		do   func() error
	}{
		{"port reset", func() error { return n.ResetCounters(leaf) }},
		{"device restart", func() error { return n.ResetDeviceCounters("leaf1") }},
	} {
		if err := reset.do(); err != nil {
			t.Fatal(err)
		}
		poll(c, clk, 1, steady)
		if r, ok := c.Rates(leaf); ok {
			t.Errorf("%s: Rates right after = %+v, want none", reset.name, r)
		}
		// Two samples after the reset; then a full window.
		for i := range 6 {
			poll(c, clk, 1, steady)
			r, ok := c.Rates(leaf)
			if !ok || r.OutBps != 8000 {
				t.Errorf("%s: poll %d after: Rates = %+v, %v; want 8000 b/s", reset.name, i+2, r, ok)
			}
			if span := r.To.Sub(r.From); span != min(time.Duration(i+1)*time.Second, telemetry.DefaultWindow) {
				t.Errorf("%s: poll %d after: rates span %v, want only samples since the reset", reset.name, i+2, span)
			}
		}
	}
}

// Rates are withheld while a Device's samples are stale, or an
// Interface is missing from the latest read.
func TestCollectorRatesStale(t *testing.T) {
	n, drivers, clk := setup(t)
	c := mustNew(t, telemetry.Config{Drivers: drivers, Now: clk.Now})
	leaf := ifc("leaf1", "Ethernet0")
	poll(c, clk, 3, nil)
	if _, ok := c.Rates(leaf); !ok {
		t.Fatal("no Rates before the Device became unreachable")
	}
	if err := n.SetUnreachable("leaf1", true); err != nil {
		t.Fatal(err)
	}
	poll(c, clk, 1, nil)
	if r, ok := c.Rates(leaf); ok {
		t.Errorf("Rates while unreachable = %+v, want none", r)
	}
	if err := n.SetUnreachable("leaf1", false); err != nil {
		t.Fatal(err)
	}
	poll(c, clk, 1, nil)
	if _, ok := c.Rates(leaf); !ok {
		t.Error("no Rates after recovery")
	}
}

func TestLinkRates(t *testing.T) {
	n, drivers, clk := setup(t)
	c := mustNew(t, telemetry.Config{Drivers: drivers, Now: clk.Now})
	leaf, spine := ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0")
	l, err := model.NewLink(leaf, spine)
	if err != nil {
		t.Fatal(err)
	}
	// Traffic both ways: 1.25 GB/s leaf to spine, 0.25 GB/s back.
	traffic := func() {
		if err := n.AddTraffic(leaf, 1_250_000_000, 1000); err != nil {
			t.Fatal(err)
		}
		if err := n.AddTraffic(spine, 250_000_000, 200); err != nil {
			t.Fatal(err)
		}
	}
	poll(c, clk, 6, traffic)

	const speed = 100_000_000_000
	op := model.NewOperational()
	for _, i := range l.Ends() {
		if err := op.Set(i, model.InterfaceState{Admin: model.AdminUp, Oper: model.OperUp, SpeedBps: speed}); err != nil {
			t.Fatal(err)
		}
	}
	lr := c.LinkRates(l, op)
	// l is canonical: A is leaf1:Ethernet0, B is spine1:Ethernet0.
	if lr.Link != l || lr.AB.From != leaf || lr.AB.To != spine || lr.BA.From != spine || lr.BA.To != leaf {
		t.Fatalf("LinkRates ends = %+v", lr)
	}
	check := func(what string, f *telemetry.Flow, bps, pps, util float64) {
		t.Helper()
		switch {
		case f == nil:
			t.Errorf("%s: no rate, want %v b/s", what, bps)
		case f.Bps != bps || f.Pps != pps:
			t.Errorf("%s: %v b/s, %v p/s; want %v, %v", what, f.Bps, f.Pps, bps, pps)
		case f.Utilization == nil || !near(*f.Utilization, util):
			t.Errorf("%s: utilization %v, want %v", what, f.Utilization, util)
		}
	}
	// Both ends agree.
	check("a to b, sent", lr.AB.Sent, 10e9, 1000, 0.1)
	check("a to b, received", lr.AB.Received, 10e9, 1000, 0.1)
	check("b to a, sent", lr.BA.Sent, 2e9, 200, 0.02)
	check("b to a, received", lr.BA.Received, 2e9, 200, 0.02)

	// Speed unknown: rates, but no utilization.
	if err := op.Set(spine, model.InterfaceState{Admin: model.AdminUp, Oper: model.OperUp}); err != nil {
		t.Fatal(err)
	}
	lr = c.LinkRates(l, op)
	if f := lr.BA.Sent; f == nil || f.Bps != 2e9 || f.Utilization != nil {
		t.Errorf("speed unknown: b to a sent = %+v, want 2e9 b/s and no utilization", f)
	}
	if f := lr.AB.Sent; f == nil || f.Utilization == nil {
		t.Errorf("speed unknown at b only: a to b sent = %+v, want a's utilization", f)
	}

	// An end on a Device with no Operational State (unmanaged, or not
	// read this pass) does not make the Link down.
	op.Delete(spine)
	if lr := c.LinkRates(l, op); lr.AB.Sent == nil {
		t.Errorf("one end unknown: a to b sent = nil, want a's view")
	}

	// A stale end has no view; the other end still has.
	if err := n.SetUnreachable("spine1", true); err != nil {
		t.Fatal(err)
	}
	poll(c, clk, 1, func() {
		if err := n.AddTraffic(leaf, 1_250_000_000, 1000); err != nil {
			t.Fatal(err)
		}
	})
	lr = c.LinkRates(l, op)
	if lr.AB.Received != nil || lr.BA.Sent != nil {
		t.Errorf("spine1 stale: its views = %+v, %+v; want none", lr.AB.Received, lr.BA.Sent)
	}
	if lr.AB.Sent == nil {
		t.Error("spine1 stale: leaf1's view of a to b = nil, want it")
	}

	// A down Link has no rates, even though counters are current.
	if err := n.SetUnreachable("spine1", false); err != nil {
		t.Fatal(err)
	}
	poll(c, clk, 1, nil)
	if err := op.Set(leaf, model.InterfaceState{Admin: model.AdminUp, Oper: model.OperDown, SpeedBps: speed}); err != nil {
		t.Fatal(err)
	}
	lr = c.LinkRates(l, op)
	if lr.AB.Sent != nil || lr.AB.Received != nil || lr.BA.Sent != nil || lr.BA.Received != nil {
		t.Errorf("Link down: LinkRates = %+v, want no rates", lr)
	}
}

// With polls further apart than the refresh period, a repeat means
// the Interface was idle, not that a read missed a refresh, so the
// newest sample is kept: the rate falls once traffic stops.
func TestCollectorRatesSlowPoll(t *testing.T) {
	n, drivers, clk := setup(t)
	c := mustNew(t, telemetry.Config{Drivers: drivers, Interval: 2 * time.Second, Window: 5 * time.Second, Now: clk.Now})
	leaf := ifc("leaf1", "Ethernet0")
	c.Poll(context.Background())
	poll2s := func(octets uint64) {
		if octets > 0 {
			if err := n.AddTraffic(leaf, octets, 1); err != nil {
				t.Fatal(err)
			}
		}
		clk.tick()
		poll(c, clk, 1, nil)
	}
	poll2s(200) // 100 B/s
	poll2s(200)
	poll2s(0) // stopped
	// Samples at 0, 2, 4, 6 s: 0, 200, 400, 400 octets. The window
	// holds 2 to 6 s.
	r, ok := c.Rates(leaf)
	if !ok || r.OutBps != 8*50 || r.To.Sub(r.From) != 4*time.Second {
		t.Errorf("Rates = %+v, %v; want 400 b/s over 2 to 6 s", r, ok)
	}
}
