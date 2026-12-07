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

	// Unsupported names the methods ("Neighbors", "Counters") the
	// Driver does not implement yet. Each must return an error
	// wrapping errors.ErrUnsupported, and no other method may.
	Unsupported []string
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
	{"Addresses", func(t *testing.T, ctx context.Context, d driver.Driver) error {
		as, err := d.Addresses(ctx)
		if err != nil {
			return err
		}
		ifs, ierr := d.Interfaces(ctx)
		if ierr != nil {
			t.Errorf("Interfaces, after Addresses succeeded: %v", ierr)
			return nil
		}
		known := map[string]bool{}
		for _, f := range ifs {
			known[f.Name] = true
		}
		for name, prefixes := range as {
			if !known[name] {
				t.Errorf("Addresses has %q, which Interfaces does not list", name)
			}
			if len(prefixes) == 0 {
				t.Errorf("Addresses[%q] is empty; a port with no address should be absent", name)
			}
			if !slices.IsSorted(prefixes) {
				t.Errorf("Addresses[%q] not sorted: %v", name, prefixes)
			}
		}
		return nil
	}},
	{"VirtualNetworkState", func(t *testing.T, ctx context.Context, d driver.Driver) error {
		_, err := d.VirtualNetworkState(ctx, 4094)
		return err
	}},
	{"Apply", func(t *testing.T, ctx context.Context, d driver.Driver) error {
		res, err := d.Apply(ctx, nil)
		if err != nil {
			return err
		}
		if len(res) != 0 {
			t.Errorf("Apply with no steps returned %d results, want 0", len(res))
		}
		return nil
	}},
	{"Counters", func(t *testing.T, ctx context.Context, d driver.Driver) error {
		cs, err := d.Counters(ctx)
		if err != nil {
			return err
		}
		for name, c := range cs {
			if c.Time.IsZero() {
				t.Errorf("Counters[%q] has no Time", name)
			}
		}
		// Every key names an Interface. Not every Interface need have
		// counters: a Device may not have them for a new port yet.
		ifs, ierr := d.Interfaces(ctx)
		if ierr != nil {
			t.Errorf("Interfaces, after Counters succeeded: %v", ierr)
			return nil
		}
		known := map[string]bool{}
		for _, f := range ifs {
			known[f.Name] = true
		}
		for name := range cs {
			if !known[name] {
				t.Errorf("Counters has %q, which Interfaces does not list", name)
			}
		}
		return nil
	}},
}

func names(ifs []driver.Interface) []string {
	out := make([]string, len(ifs))
	for i, f := range ifs {
		out[i] = f.Name
	}
	return out
}

// checkUnsupported reports whether err is the error expected from
// an unsupported method. For a method in unsupported it fails t
// unless err wraps errors.ErrUnsupported. For any other method it
// fails t if err does, and returns false.
func checkUnsupported(t *testing.T, m method, unsupported []string, err error) bool {
	t.Helper()
	isUnsupported := errors.Is(err, errors.ErrUnsupported)
	if slices.Contains(unsupported, m.name) {
		if !isUnsupported {
			t.Errorf("%s is listed as unsupported, but err = %v", m.name, err)
		}
		return true
	}
	if isUnsupported {
		t.Errorf("%s returned ErrUnsupported but is not listed in Target.Unsupported: %v", m.name, err)
		return true
	}
	return false
}

// Run checks the Driver contract against target.
func Run(t *testing.T, target Target) {
	t.Helper()
	if target.New == nil {
		t.Fatal("drivertest: Target.New is nil")
	}
	for _, name := range target.Unsupported {
		if !slices.ContainsFunc(methods, func(m method) bool { return m.name == name }) {
			t.Fatalf("drivertest: Target.Unsupported names unknown method %q", name)
		}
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
			if !checkUnsupported(t, m, target.Unsupported, err) && err != nil {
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
			if !checkUnsupported(t, m, target.Unsupported, err) && !errors.Is(err, driver.ErrUnreachable) {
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
						if !checkUnsupported(t, m, target.Unsupported, err) && err != nil {
							t.Errorf("%s: %v", m.name, err)
						}
					}
				}
			})
		}
		wg.Wait()
	})
}
