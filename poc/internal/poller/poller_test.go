package poller_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/fake"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/poller"
)

// The fake fixture: spine j connects to leaf i on spinej:Ethernet(4*(i-1))
// and leafi:Ethernet(4*(j-1)).
const fixture = "../driver/fake/testdata/spine-leaf-2x4.yaml"

func setup(t *testing.T) (*fake.Network, []driver.Driver) {
	t.Helper()
	n, err := fake.LoadFile(fixture)
	if err != nil {
		t.Fatal(err)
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
	return n, drivers
}

func link(t *testing.T, a, b string) model.Link {
	t.Helper()
	parse := func(s string) model.InterfaceID {
		dev, name, _ := strings.Cut(s, ":")
		return model.InterfaceID{Device: model.DeviceID(dev), Name: name}
	}
	l, err := model.NewLink(parse(a), parse(b))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func kinds(ds []intent.Discrepancy) []intent.Kind {
	var out []intent.Kind
	for _, d := range ds {
		out = append(out, d.Kind)
	}
	return out
}

func TestPollHealthy(t *testing.T) {
	n, drivers := setup(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	p := poller.New(poller.Config{
		Drivers:  drivers,
		Intended: n.Cabling(),
		Now:      func() time.Time { return now },
	})
	if p.Latest() != nil {
		t.Fatal("Latest before the first pass is not nil")
	}
	s := p.Poll(context.Background())
	if p.Latest() != s {
		t.Error("Latest is not the Snapshot Poll returned")
	}
	if s.Seq != 1 || !s.Time.Equal(now) {
		t.Errorf("Seq, Time = %d, %v; want 1, %v", s.Seq, s.Time, now)
	}
	if !slices.IsSorted(s.Managed) || len(s.Managed) != 6 {
		t.Errorf("Managed = %v, want 6 Devices, sorted", s.Managed)
	}
	if s.Err != nil || len(s.Errors) != 0 {
		t.Fatalf("Err = %v, Errors = %v", s.Err, s.Errors)
	}
	if got := len(s.Discovered.Topology.Links()); got != 8 {
		t.Errorf("discovered %d Links, want 8", got)
	}
	if len(s.Discovered.Inconsistencies) != 0 || len(s.Discrepancies) != 0 {
		t.Errorf("Inconsistencies = %v, Discrepancies = %v; want none", s.Discovered.Inconsistencies, s.Discrepancies)
	}
	if len(s.Intended.Links()) != 8 {
		t.Error("Intended not carried into the Snapshot")
	}
	if s2 := p.Poll(context.Background()); s2.Seq != 2 {
		t.Errorf("second pass Seq = %d, want 2", s2.Seq)
	}
}

func TestPollLinkDown(t *testing.T) {
	n, drivers := setup(t)
	p := poller.New(poller.Config{Drivers: drivers, Intended: n.Cabling()})
	l := link(t, "leaf1:Ethernet0", "spine1:Ethernet0")
	if err := n.SetLinkUp(l, false); err != nil {
		t.Fatal(err)
	}
	s := p.Poll(context.Background())
	if got := kinds(s.Discrepancies); !slices.Equal(got, []intent.Kind{intent.Down}) {
		t.Fatalf("Discrepancies = %v, want one down", s.Discrepancies)
	}
	if *s.Discrepancies[0].Intended != l {
		t.Errorf("down Link = %v, want %v", s.Discrepancies[0].Intended, l)
	}

	if err := n.SetLinkUp(l, true); err != nil {
		t.Fatal(err)
	}
	if s := p.Poll(context.Background()); len(s.Discrepancies) != 0 {
		t.Errorf("after the Link came back: Discrepancies = %v", s.Discrepancies)
	}
}

// An unreachable Device shows only in Errors (and one-sided
// inconsistencies), not as a Discrepancy: its neighbors still report
// its Links.
func TestPollUnreachable(t *testing.T) {
	n, drivers := setup(t)
	p := poller.New(poller.Config{Drivers: drivers, Intended: n.Cabling()})
	if err := n.SetUnreachable("leaf1", true); err != nil {
		t.Fatal(err)
	}
	s := p.Poll(context.Background())
	if len(s.Errors) != 1 || !errors.Is(s.Errors["leaf1"], driver.ErrUnreachable) {
		t.Errorf("Errors = %v, want leaf1 unreachable", s.Errors)
	}
	if len(s.Discrepancies) != 0 {
		t.Errorf("Discrepancies = %v, want none", s.Discrepancies)
	}
	if got := len(s.Discovered.Inconsistencies); got != 2 {
		t.Errorf("%d inconsistencies, want 2 (one-sided, from each spine)", got)
	}
}

func TestPollNoIntended(t *testing.T) {
	_, drivers := setup(t)
	p := poller.New(poller.Config{Drivers: drivers})
	s := p.Poll(context.Background())
	if s.Discrepancies != nil || s.Intended != nil {
		t.Errorf("Discrepancies = %v, Intended = %v; want nil", s.Discrepancies, s.Intended)
	}
	if got := len(s.Discovered.Topology.Links()); got != 8 {
		t.Errorf("discovered %d Links, want 8", got)
	}
}

func TestPollPrepare(t *testing.T) {
	_, drivers := setup(t)
	var calls atomic.Int32
	var logs bytes.Buffer
	p := poller.New(poller.Config{
		Drivers: drivers,
		Prepare: func(context.Context) error {
			calls.Add(1)
			return errors.New("prepare failed")
		},
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	s := p.Poll(context.Background())
	if calls.Load() != 1 {
		t.Errorf("Prepare called %d times, want 1", calls.Load())
	}
	if s.Discovered == nil || len(s.Discovered.Topology.Links()) != 8 {
		t.Error("pass did not go on after Prepare failed")
	}
	if !strings.Contains(logs.String(), "prepare failed") {
		t.Errorf("log = %q, want the Prepare error", logs.String())
	}
}

// A done context is reported per Device, like any other failure.
func TestPollContextDone(t *testing.T) {
	_, drivers := setup(t)
	p := poller.New(poller.Config{Drivers: drivers})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := p.Poll(ctx)
	if len(s.Errors) != 6 {
		t.Errorf("Errors = %v, want one per Device", s.Errors)
	}
	for id, err := range s.Errors {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Errors[%s] = %v, want context.Canceled", id, err)
		}
	}
}

func TestRun(t *testing.T) {
	_, drivers := setup(t)
	p := poller.New(poller.Config{Drivers: drivers, Interval: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for s := p.Latest(); s == nil || s.Seq < 3; s = p.Latest() {
		if time.Now().After(deadline) {
			t.Fatalf("Run did not complete 3 passes; Latest = %+v", s)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestNext(t *testing.T) {
	_, drivers := setup(t)
	p := poller.New(poller.Config{Drivers: drivers})
	ch := p.Next()
	if p.Next() != ch {
		t.Error("Next changed with no pass in between")
	}
	select {
	case <-ch:
		t.Fatal("Next closed before any pass")
	default:
	}
	s := p.Poll(context.Background())
	select {
	case <-ch:
	default:
		t.Fatal("Next not closed by a pass")
	}
	if p.Latest() != s {
		t.Error("Latest is not the pass that closed Next")
	}
	ch2 := p.Next()
	select {
	case <-ch2:
		t.Fatal("a new Next is already closed")
	default:
	}
	p.Poll(context.Background())
	<-ch2
	if p.Latest().Seq != 2 {
		t.Errorf("Latest().Seq = %d, want 2", p.Latest().Seq)
	}
}
