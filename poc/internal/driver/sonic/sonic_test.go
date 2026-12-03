package sonic_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/drivertest"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/redis/redistest"
)

// leaf1.json is recorded from the lab by testdata/record.sh, as are
// spine1.json and spine2.json. leaf1 is
// cabled on Ethernet0 (spine1), Ethernet4 (spine2) and Ethernet8
// (host1); its other 29 ports are admin up and oper down.
const leaf1 = "testdata/leaf1.json"

func startLeaf1(t *testing.T) *redistest.Server {
	t.Helper()
	data, err := redistest.LoadData(leaf1)
	if err != nil {
		t.Fatal(err)
	}
	s, err := redistest.Start(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func newDriver(t *testing.T, cfg sonic.Config) *sonic.Driver {
	t.Helper()
	if cfg.Device == "" {
		cfg.Device = "leaf1"
	}
	d, err := sonic.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestInterfacesRecorded(t *testing.T) {
	s := startLeaf1(t)
	d := newDriver(t, sonic.Config{Addr: s.Addr()})

	ifs, err := d.Interfaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ifs) != 32 {
		t.Fatalf("got %d Interfaces, want 32", len(ifs))
	}
	// Lexical order, as the Driver contract states.
	if ifs[0].Name != "Ethernet0" || ifs[1].Name != "Ethernet100" || ifs[31].Name != "Ethernet96" {
		t.Errorf("order: first %s, %s; last %s", ifs[0].Name, ifs[1].Name, ifs[31].Name)
	}
	byName := map[string]driver.Interface{}
	for _, f := range ifs {
		byName[f.Name] = f
	}
	for i := 0; i < 128; i += 4 {
		name := fmt.Sprintf("Ethernet%d", i)
		f, ok := byName[name]
		if !ok {
			t.Errorf("%s missing", name)
			continue
		}
		oper := model.OperDown
		if i <= 8 {
			oper = model.OperUp
		}
		want := driver.Interface{Name: name, Admin: model.AdminUp, Oper: oper, SpeedBps: 100_000_000_000, MTU: 9100}
		if f != want {
			t.Errorf("%s = %+v, want %+v", name, f, want)
		}
	}
}

func TestInterfacesPartialState(t *testing.T) {
	s, err := redistest.Start(redistest.Data{
		sonic.DefaultDBs.Config: {
			"PORT|Ethernet0":  {"admin_status": "up", "speed": "40000"},
			"PORT|Ethernet4":  {"admin_status": "down", "speed": "100000", "mtu": "1500"},
			"PORT|Ethernet8":  {"admin_status": "up", "speed": "100000"},
			"PORT|Ethernet12": {"speed": "fast"},
		},
		sonic.DefaultDBs.Appl: {
			// APPL_DB overrides CONFIG_DB where it has a field.
			"PORT_TABLE:Ethernet0": {"admin_status": "down", "oper_status": "down", "speed": "25000", "mtu": "9100"},
			// No PORT_TABLE:Ethernet4 yet (port being created).
			"PORT_TABLE:Ethernet8":    {"admin_status": "up", "oper_status": "testing", "mtu": "x"},
			"PORT_TABLE:Ethernet12":   {"admin_status": "bogus", "speed": "99999999999999999"},
			"PORT_TABLE:PortInitDone": {"lanes": "0"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	d := newDriver(t, sonic.Config{Addr: s.Addr()})

	ifs, err := d.Interfaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []driver.Interface{
		{Name: "Ethernet0", Admin: model.AdminDown, Oper: model.OperDown, SpeedBps: 25_000_000_000, MTU: 9100},
		{Name: "Ethernet12"},
		{Name: "Ethernet4", Admin: model.AdminDown, SpeedBps: 100_000_000_000, MTU: 1500},
		{Name: "Ethernet8", Admin: model.AdminUp, SpeedBps: 100_000_000_000},
	}
	if len(ifs) != len(want) {
		t.Fatalf("Interfaces = %+v, want %+v", ifs, want)
	}
	for i := range want {
		if ifs[i] != want[i] {
			t.Errorf("[%d] = %+v, want %+v", i, ifs[i], want[i])
		}
	}
}

func TestCustomDBs(t *testing.T) {
	s, err := redistest.Start(redistest.Data{
		9: {"PORT|Ethernet0": {"admin_status": "up"}},
		8: {"PORT_TABLE:Ethernet0": {"oper_status": "up"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	d := newDriver(t, sonic.Config{Addr: s.Addr(), DBs: sonic.DBs{Appl: 8, Config: 9}})
	ifs, err := d.Interfaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ifs) != 1 || ifs[0].Admin != model.AdminUp || ifs[0].Oper != model.OperUp {
		t.Errorf("Interfaces = %+v", ifs)
	}
}

func TestNewValidates(t *testing.T) {
	for _, cfg := range []sonic.Config{
		{Addr: "x:1"},
		{Device: "leaf1"},
	} {
		if _, err := sonic.New(cfg); err == nil {
			t.Errorf("New(%+v): no error", cfg)
		}
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("redis error reply", func(t *testing.T) {
		s := startLeaf1(t)
		d := newDriver(t, sonic.Config{Addr: s.Addr()})
		for _, cmd := range []string{"SCAN", "HGETALL"} {
			s.FailCommand(cmd)
			_, err := d.Interfaces(ctx)
			if err == nil || errors.Is(err, driver.ErrUnreachable) {
				t.Errorf("Interfaces, %s fails: err = %v, want a non-Unreachable error", cmd, err)
			}
			_, err = d.Neighbors(ctx)
			if err == nil || errors.Is(err, driver.ErrUnreachable) {
				t.Errorf("Neighbors, %s fails: err = %v, want a non-Unreachable error", cmd, err)
			}
			_, err = d.Counters(ctx)
			if cmd == "HGETALL" && (err == nil || errors.Is(err, driver.ErrUnreachable)) {
				t.Errorf("Counters, %s fails: err = %v, want a non-Unreachable error", cmd, err)
			}
			_, err = d.ChassisID(ctx)
			if cmd == "HGETALL" && (err == nil || errors.Is(err, driver.ErrUnreachable)) {
				t.Errorf("ChassisID, %s fails: err = %v, want a non-Unreachable error", cmd, err)
			}
		}
	})

	t.Run("timeout", func(t *testing.T) {
		s := startLeaf1(t)
		d := newDriver(t, sonic.Config{Addr: s.Addr(), Timeout: 50 * time.Millisecond})
		s.SetStall(true)
		_, err := d.Interfaces(ctx)
		if !errors.Is(err, driver.ErrUnreachable) {
			t.Errorf("err = %v, want ErrUnreachable", err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v wraps DeadlineExceeded, though the caller's context is live", err)
		}
	})

	t.Run("caller deadline", func(t *testing.T) {
		s := startLeaf1(t)
		d := newDriver(t, sonic.Config{Addr: s.Addr()})
		s.SetStall(true)
		cctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		if _, err := d.Interfaces(cctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want DeadlineExceeded", err)
		}
	})

	t.Run("recovers after switch restart", func(t *testing.T) {
		s := startLeaf1(t)
		d := newDriver(t, sonic.Config{Addr: s.Addr()})
		if _, err := d.Interfaces(ctx); err != nil {
			t.Fatal(err)
		}
		s.DropConnections()
		var err error
		for range 3 {
			if _, err = d.Interfaces(ctx); err == nil {
				break
			}
		}
		if err != nil {
			t.Errorf("no recovery: %v", err)
		}
	})
}

func TestConformance(t *testing.T) {
	drivertest.Run(t, drivertest.Target{
		New: func(t *testing.T) driver.Driver {
			s := startLeaf1(t)
			return newDriver(t, sonic.Config{Addr: s.Addr()})
		},
		Unreachable: func(t *testing.T) driver.Driver {
			s := startLeaf1(t)
			addr := s.Addr()
			s.Close()
			return newDriver(t, sonic.Config{Addr: addr})
		},
	})
}
