package api

// A verification pass during an apply must not report the plan
// landing as drift (review round 2, F1): the apply is writing the
// switch one step at a time, and "drifted means changed by hand" is
// the milestone's promise. This is an in-package test because
// verifyVNet is unexported.

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// driftDriver answers VirtualNetworkState with a state that differs
// from any intent the test builds; every other method is unimplemented
// (verifyVNet only reads VirtualNetworkState).
type driftDriver struct {
	driver.Driver
}

func (driftDriver) Device() model.DeviceID { return "leaf1" }

func (driftDriver) VirtualNetworkState(context.Context, int) (vnet.Observed, error) {
	return vnet.Observed{VLANExists: true}, nil
}

func TestVerifySkipsAnApplyingEntry(t *testing.T) {
	store := vnet.NewStore()
	intent := model.VirtualNetwork{
		Name:    "blue",
		Device:  "leaf1",
		VLANID:  2,
		Members: []model.InterfaceID{{Device: "leaf1", Name: "Ethernet8"}},
	}
	// The applying entry: an apply is mid-plan, so the store holds
	// no results yet and the last verified status is pending.
	store.Put(vnet.Entry{VN: intent, Status: vnet.StatusPending, Applying: true, UpdatedAt: time.Now()})
	// The control: the same entry, not applying.
	store.Put(vnet.Entry{VN: model.VirtualNetwork{Name: "red", Device: "leaf1", VLANID: 3, Members: intent.Members}, Status: vnet.StatusPending, UpdatedAt: time.Now()})

	s := &Server{
		vnet: store,
		cfg: Config{Drivers: func(id model.DeviceID) (driver.Driver, bool) {
			if id == "leaf1" {
				return driftDriver{}, true
			}
			return nil, false
		}},
		log: slog.New(slog.DiscardHandler),
		hub: newHub(),
	}
	s.verifyVNet(context.Background())

	if e, _ := store.Get("blue"); e.Status != vnet.StatusPending {
		t.Errorf("an applying entry verified to %q, want it to hold pending: a partial state mid-apply is the plan landing, not drift", e.Status)
	}
	e, ok := store.Get("red")
	if !ok {
		t.Fatal("the control entry vanished")
	}
	if e.Status != vnet.StatusDrifted {
		t.Errorf("control verified to %q, want drifted: the stub's state differs from the intent, so without an apply in flight the pass must report it", e.Status)
	}
}
