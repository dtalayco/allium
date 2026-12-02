package sonic_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/drivertest"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/model"
)

// TestLab runs against a live sonic-lab. It needs ALLIUM_LAB_SWITCHES
// ("leaf1=172.18.0.8:6380 leaf2=..."), set by lab/lab-test.sh, which
// runs it in a container on the lab network (make lab-test).
func TestLab(t *testing.T) {
	for _, cfg := range labSwitches(t) {
		addr := cfg.Addr
		t.Run(string(cfg.Device), func(t *testing.T) {
			t.Run("Interfaces", func(t *testing.T) { checkLabInterfaces(t, cfg) })
			drivertest.Run(t, drivertest.Target{
				Unsupported: unsupported,
				New:         func(t *testing.T) driver.Driver { return newDriver(t, cfg) },
				Unreachable: func(t *testing.T) driver.Driver {
					host, _, err := net.SplitHostPort(addr)
					if err != nil {
						t.Fatal(err)
					}
					bad := cfg
					bad.Addr = net.JoinHostPort(host, "1") // nothing listens
					return newDriver(t, bad)
				},
			})
		})
	}
}

// labSwitches returns a Config for each switch in
// ALLIUM_LAB_SWITCHES, or skips t if it is not set.
func labSwitches(t *testing.T) []sonic.Config {
	t.Helper()
	spec := os.Getenv("ALLIUM_LAB_SWITCHES")
	if spec == "" {
		t.Skip("ALLIUM_LAB_SWITCHES not set; run 'make lab-test' with the lab up")
	}
	var cfgs []sonic.Config
	for _, entry := range strings.Fields(spec) {
		name, addr, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("bad ALLIUM_LAB_SWITCHES entry %q", entry)
		}
		cfgs = append(cfgs, sonic.Config{Device: model.DeviceID(name), Addr: addr})
	}
	return cfgs
}

// checkLabInterfaces checks that the Driver lists every front-panel
// port. sonic-lab's KVM platform gives each switch 32 ports,
// Ethernet0 to Ethernet124, all admin up at 100G with MTU 9100; only
// the cabled ones are oper up.
func checkLabInterfaces(t *testing.T, cfg sonic.Config) {
	d := newDriver(t, cfg)
	ifs, err := d.Interfaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]driver.Interface{}
	up := 0
	for _, f := range ifs {
		got[f.Name] = f
		if f.Oper == model.OperUp {
			up++
		}
	}
	if len(ifs) != 32 {
		t.Errorf("got %d Interfaces, want 32", len(ifs))
	}
	for i := 0; i < 128; i += 4 {
		name := fmt.Sprintf("Ethernet%d", i)
		f, ok := got[name]
		switch {
		case !ok:
			t.Errorf("%s missing", name)
		case f.Admin != model.AdminUp || f.Oper == model.OperUnknown ||
			f.SpeedBps != 100_000_000_000 || f.MTU != 9100:
			t.Errorf("%s = %+v", name, f)
		}
	}
	if up == 0 {
		t.Error("no Interface is oper up")
	}
	t.Logf("%d Interfaces, %d oper up", len(ifs), up)
}
