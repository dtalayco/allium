// Package drivertest checks that a driver.Driver meets the contract
// documented on driver.Driver. Each Driver's tests call Run.
package drivertest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dtalayco/allium/poc/internal/driver"
)

// Target says how to get Drivers to check.
type Target struct {
	// New returns a new Driver for a reachable Device. Run closes it.
	// Required.
	New func(t *testing.T) driver.Driver

	// Unreachable returns a new Driver whose Device cannot be reached.
	// Run closes it. If nil, the unreachable check is skipped.
	Unreachable func(t *testing.T) driver.Driver
}

// method is one Driver method under test. call runs it and checks
// the result's form when it succeeds.
type method struct {
	name string
	call func(t *testing.T, ctx context.Context, d driver.Driver) error
}

var methods = []method{
	{"Interfaces", func(t *testing.T, ctx context.Context, d driver.Driver) error {
		ifs, err := d.Interfaces(ctx)
		if err == nil && !slices.IsSortedFunc(ifs, func(a, b driver.Interface) int {
			return strings.Compare(a.Name, b.Name)
		}) {
			t.Errorf("Interfaces not sorted by name: %v", names(ifs))
		}
		for i := 1; err == nil && i < len(ifs); i++ {
			if ifs[i].Name == ifs[i-1].Name {
				t.Errorf("Interfaces lists %q twice", ifs[i].Name)
			}
		}
		return err
	}},
	{"Neighbors", func(t *testing.T, ctx context.Context, d driver.Driver) error {
		nbs, err := d.Neighbors(ctx)
		if err == nil && !slices.IsSortedFunc(nbs, func(a, b driver.Neighbor) int {
			return strings.Compare(a.LocalInterface, b.LocalInterface)
		}) {
			t.Errorf("Neighbors not sorted by local Interface: %v", nbs)
		}
		return err
	}},
	{"Counters", func(t *testing.T, ctx context.Context, d driver.Driver) error {
		cs, err := d.Counters(ctx)
		for name, c := range cs {
			if err == nil && c.Time.IsZero() {
				t.Errorf("Counters[%q] has no Time", name)
			}
		}
		return err
	}},
}

func names(ifs []driver.Interface) []string {
	out := make([]string, len(ifs))
	for i, f := range ifs {
		out[i] = f.Name
	}
	return out
}

// Run checks the Driver contract against target.
func Run(t *testing.T, target Target) {
	t.Helper()
	if target.New == nil {
		t.Fatal("drivertest: Target.New is nil")
	}
	open := func(t *testing.T, newDriver func(*testing.T) driver.Driver) driver.Driver {
		d := newDriver(t)
		t.Cleanup(func() { _ = d.Close() })
		return d
	}

	t.Run("Results", func(t *testing.T) {
		d := open(t, target.New)
		if d.Device() == "" {
			t.Error("Device() is empty")
		}
		for _, m := range methods {
			err := m.call(t, context.Background(), d)
			if err != nil && !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("%s: %v", m.name, err)
			}
		}
	})

	t.Run("ContextDone", func(t *testing.T) {
		d := open(t, target.New)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		for _, m := range methods {
			if err := m.call(t, ctx, d); !errors.Is(err, context.Canceled) {
				t.Errorf("%s with canceled context: err = %v, want context.Canceled", m.name, err)
			}
		}
	})

	t.Run("Closed", func(t *testing.T) {
		d := open(t, target.New)
		id := d.Device()
		if err := d.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := d.Close(); err != nil {
			t.Errorf("second Close: %v", err)
		}
		if d.Device() != id {
			t.Errorf("Device() after Close = %q, want %q", d.Device(), id)
		}
		for _, m := range methods {
			if err := m.call(t, context.Background(), d); !errors.Is(err, driver.ErrClosed) {
				t.Errorf("%s after Close: err = %v, want ErrClosed", m.name, err)
			}
		}
	})

	t.Run("Unreachable", func(t *testing.T) {
		if target.Unreachable == nil {
			t.Skip("no unreachable target")
		}
		d := open(t, target.Unreachable)
		for _, m := range methods {
			err := m.call(t, context.Background(), d)
			if !errors.Is(err, driver.ErrUnreachable) && !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("%s on unreachable Device: err = %v, want ErrUnreachable", m.name, err)
			}
		}
	})

	t.Run("Concurrent", func(t *testing.T) {
		d := open(t, target.New)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for range 5 {
					for _, m := range methods {
						err := m.call(t, context.Background(), d)
						if err != nil && !errors.Is(err, errors.ErrUnsupported) {
							t.Errorf("%s: %v", m.name, err)
						}
					}
				}
			})
		}
		wg.Wait()
	})
}
