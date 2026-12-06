package fake

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestFixtureTraffic covers the fixture's traffic section: Load
// rejects what it cannot apply, and Run makes the fixture's flows
// move the counters at the declared rate, on both ends of the Link.
func TestFixtureTraffic(t *testing.T) {
	const fixture = `
defaults:
  speed_bps: 100000000000
devices:
  - name: a
    interfaces:
      - name: Ethernet0
  - name: b
    interfaces:
      - name: Ethernet0
links:
  - a: a:Ethernet0
    b: b:Ethernet0
traffic:
  - from: a:Ethernet0
    bps: 800000
`
	n, err := Load(strings.NewReader(fixture))
	if err != nil {
		t.Fatalf("loading fixture: %v", err)
	}
	dA, err := n.Driver("a")
	if err != nil {
		t.Fatalf("driver a: %v", err)
	}
	db, err := n.Driver("b")
	if err != nil {
		t.Fatalf("driver b: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	a0, err := dA.Counters(ctx)
	if err != nil {
		t.Fatalf("counters a: %v", err)
	}
	b0, err := db.Counters(ctx)
	if err != nil {
		t.Fatalf("counters b: %v", err)
	}
	time.Sleep(300 * time.Millisecond) // a few 100 ms ticks
	a1, err := dA.Counters(ctx)
	if err != nil {
		t.Fatalf("counters a: %v", err)
	}
	b1, err := db.Counters(ctx)
	if err != nil {
		t.Fatalf("counters b: %v", err)
	}
	cancel()

	const perTick = uint64(800000) * 100 / 8 / 1000 // one tick's share
	if got := a1["Ethernet0"].OutOctets - a0["Ethernet0"].OutOctets; got < perTick || got > perTick*5 {
		t.Errorf("out octets moved by %d in 300 ms, want between %d and %d (one tick to five)", got, perTick, perTick*5)
	}
	if got := b1["Ethernet0"].InOctets - b0["Ethernet0"].InOctets; got < perTick || got > perTick*5 {
		t.Errorf("peer in octets moved by %d in 300 ms, want between %d and %d", got, perTick, perTick*5)
	}
}

// TestFixtureTrafficRejects checks the fixture's traffic section
// rejects what it cannot apply. A flow on a declared but uncabled
// Interface loads: Run simply skips it until the Interface is oper
// up, as a flow would on an unplugged cable.
func TestFixtureTrafficRejects(t *testing.T) {
	base := `
devices:
  - name: a
    interfaces:
      - name: Ethernet0
`
	if _, err := Load(strings.NewReader(base + "traffic:\n  - from: a:Ethernet4\n    bps: 800000\n")); err == nil {
		t.Error("a flow on an undeclared Interface loaded, want an error")
	}
	if _, err := Load(strings.NewReader(base + "traffic:\n  - from: a:Ethernet0\n    bps: 0\n")); err == nil {
		t.Error("a zero-rate flow loaded, want an error")
	}
}
