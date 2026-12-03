package telemetry_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/fake"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/telemetry"
)

// The fake fixture: spine j connects to leaf i on spinej:Ethernet(4*(i-1))
// and leafi:Ethernet(4*(j-1)).
const fixture = "../driver/fake/testdata/spine-leaf-2x4.yaml"

func ifc(dev, name string) model.InterfaceID {
	return model.InterfaceID{Device: model.DeviceID(dev), Name: name}
}

// setup loads the fake network with a clock that the returned
// function advances by one second.
func setup(t *testing.T) (*fake.Network, []driver.Driver, func()) {
	t.Helper()
	n, err := fake.LoadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	n.SetClock(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	})
	tick := func() {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(time.Second)
	}
	var drivers []driver.Driver
	for _, id := range n.Devices() {
		d, err := n.Driver(id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		drivers = append(drivers, d)
	}
	return n, drivers, tick
}

func octets(h []model.Counters) []uint64 {
	var out []uint64
	for _, s := range h {
		out = append(out, s.OutOctets)
	}
	return out
}

func TestHistoryWraps(t *testing.T) {
	n, drivers, tick := setup(t)
	// Room for 4 samples.
	c := telemetry.New(telemetry.Config{Drivers: drivers, Interval: time.Second, History: 3 * time.Second})
	leaf := ifc("leaf1", "Ethernet0")

	if h := c.History(leaf); len(h) != 0 {
		t.Errorf("History before polling = %v, want none", h)
	}
	if _, ok := c.Latest(leaf); ok {
		t.Error("Latest before polling: ok = true")
	}
	if s, _ := c.Status("leaf1"); !s.Stale() {
		t.Errorf("Status before polling = %+v, want stale", s)
	}

	for i := range 6 {
		if i > 0 {
			if err := n.AddTraffic(leaf, 100, 1); err != nil {
				t.Fatal(err)
			}
			tick()
		}
		c.Poll(context.Background())
	}
	h := c.History(leaf)
	if got, want := octets(h), []uint64{200, 300, 400, 500}; !slices.Equal(got, want) {
		t.Errorf("OutOctets history = %v, want %v (the newest 4, oldest first)", got, want)
	}
	for i := 1; i < len(h); i++ {
		if h[i].Time.Sub(h[i-1].Time) != time.Second {
			t.Errorf("sample times %v then %v, want 1 s apart", h[i-1].Time, h[i].Time)
		}
	}
	last, ok := c.Latest(leaf)
	if !ok || last != h[len(h)-1] {
		t.Errorf("Latest = %+v, %v; want the newest sample %+v", last, ok, h[len(h)-1])
	}
	s, ok := c.Status("leaf1")
	if !ok || s.Stale() || !s.LastSample.Equal(last.Time) || s.LastAttempt.IsZero() {
		t.Errorf("Status = %+v, %v; want current, last sample at %v", s, ok, last.Time)
	}

	// The history is a copy.
	h[0].OutOctets = 999
	if c.History(leaf)[0].OutOctets == 999 {
		t.Error("History returned the Collector's own buffer")
	}
	// Every Interface of every Device is polled.
	if got := len(c.History(ifc("spine2", "Ethernet12"))); got != 4 {
		t.Errorf("spine2:Ethernet12 has %d samples, want 4", got)
	}
}

func TestUnreachableIsStale(t *testing.T) {
	n, drivers, tick := setup(t)
	var logs bytes.Buffer
	c := telemetry.New(telemetry.Config{
		Drivers: drivers,
		Logger:  slog.New(slog.NewTextHandler(&logs, nil)),
	})
	leaf := ifc("leaf1", "Ethernet0")
	c.Poll(context.Background())
	good, _ := c.Status("leaf1")

	if err := n.SetUnreachable("leaf1", true); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		tick()
		c.Poll(context.Background())
	}
	s, _ := c.Status("leaf1")
	if !s.Stale() || !errors.Is(s.Err, driver.ErrUnreachable) {
		t.Errorf("Status = %+v, want stale with ErrUnreachable", s)
	}
	if !s.LastSample.Equal(good.LastSample) || !s.LastAttempt.After(good.LastAttempt) {
		t.Errorf("Status = %+v, want the last good sample kept (%v) and a later attempt", s, good.LastSample)
	}
	if got := len(c.History(leaf)); got != 1 {
		t.Errorf("leaf1 history has %d samples, want the 1 from before", got)
	}
	if got := len(c.History(ifc("spine1", "Ethernet0"))); got != 4 {
		t.Errorf("spine1 history has %d samples, want 4: the others keep polling", got)
	}

	if err := n.SetUnreachable("leaf1", false); err != nil {
		t.Fatal(err)
	}
	tick()
	c.Poll(context.Background())
	if s, _ := c.Status("leaf1"); s.Stale() || s.Err != nil {
		t.Errorf("Status after recovery = %+v, want current", s)
	}
	if got := len(c.History(leaf)); got != 2 {
		t.Errorf("leaf1 history has %d samples after recovery, want 2", got)
	}
	// One warning for the failure and one note for the recovery, not
	// one per failed read.
	if got := strings.Count(logs.String(), "counter read failed"); got != 1 {
		t.Errorf("logged the failure %d times, want 1:\n%s", got, logs.String())
	}
	if got := strings.Count(logs.String(), "recovered"); got != 1 {
		t.Errorf("logged the recovery %d times, want 1:\n%s", got, logs.String())
	}
}

func TestUnknown(t *testing.T) {
	_, drivers, _ := setup(t)
	c := telemetry.New(telemetry.Config{Drivers: drivers})
	c.Poll(context.Background())
	if _, ok := c.Status("leaf9"); ok {
		t.Error("Status of an unknown Device: ok = true")
	}
	if h := c.History(ifc("leaf9", "Ethernet0")); h != nil {
		t.Errorf("History of an unknown Device = %v", h)
	}
	if h := c.History(ifc("leaf1", "Ethernet99")); h != nil {
		t.Errorf("History of an unknown Interface = %v", h)
	}
	if _, ok := c.Latest(ifc("leaf1", "Ethernet99")); ok {
		t.Error("Latest of an unknown Interface: ok = true")
	}
	want := []model.DeviceID{"leaf1", "leaf2", "leaf3", "leaf4", "spine1", "spine2"}
	if got := c.Devices(); !slices.Equal(got, want) {
		t.Errorf("Devices = %v, want %v", got, want)
	}
}

// stalled is a Driver whose Counters blocks until release is closed
// or ctx is done.
type stalled struct {
	driver.Driver
	release chan struct{}
}

func (s stalled) Counters(ctx context.Context) (map[string]model.Counters, error) {
	select {
	case <-s.release:
		return s.Driver.Counters(ctx)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// A Device whose reads hang delays only its own samples.
func TestRunSlowDevice(t *testing.T) {
	_, drivers, _ := setup(t)
	release := make(chan struct{})
	for i, d := range drivers {
		if d.Device() == "leaf1" {
			drivers[i] = stalled{Driver: d, release: release}
		}
	}
	c := telemetry.New(telemetry.Config{Drivers: drivers, Interval: 10 * time.Millisecond, History: time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()

	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("%s: not within 5 s", what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	// Readers run alongside, for the race detector.
	var wg sync.WaitGroup
	wg.Go(func() {
		for ctx.Err() == nil {
			_ = c.History(ifc("spine1", "Ethernet0"))
			_, _ = c.Status("spine1")
		}
	})

	waitFor("others sampled while leaf1 hangs", func() bool {
		return len(c.History(ifc("spine1", "Ethernet0"))) >= 5
	})
	if got := len(c.History(ifc("leaf1", "Ethernet0"))); got != 0 {
		t.Errorf("leaf1 has %d samples while hung, want 0", got)
	}
	close(release)
	waitFor("leaf1 sampled once released", func() bool {
		return len(c.History(ifc("leaf1", "Ethernet0"))) >= 2
	})

	cancel()
	wg.Wait()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// Cancelling Run while a read hangs is not recorded as a Device
// failure.
func TestRunCancelNotAFailure(t *testing.T) {
	_, drivers, _ := setup(t)
	for i, d := range drivers {
		drivers[i] = stalled{Driver: d, release: make(chan struct{})}
	}
	c := telemetry.New(telemetry.Config{Drivers: drivers[:1]})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v, want context.Canceled", err)
	}
	s, _ := c.Status(drivers[0].Device())
	if s.Err != nil || !s.LastAttempt.IsZero() {
		t.Errorf("Status after cancel = %+v, want no attempt recorded", s)
	}
}
