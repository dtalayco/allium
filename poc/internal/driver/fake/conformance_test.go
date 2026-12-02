package fake_test

import (
	"testing"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/drivertest"
)

func TestConformance(t *testing.T) {
	newDriver := func(unreachable bool) func(t *testing.T) driver.Driver {
		return func(t *testing.T) driver.Driver {
			n := load2x4(t)
			if err := n.SetUnreachable("leaf1", unreachable); err != nil {
				t.Fatal(err)
			}
			d, err := n.Driver("leaf1")
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
	}
	drivertest.Run(t, drivertest.Target{
		New:         newDriver(false),
		Unreachable: newDriver(true),
	})
}
