package model_test

import (
	"slices"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
)

func TestOperational(t *testing.T) {
	op := model.NewOperational()
	x := ifc("leaf1", "Ethernet0")
	y := ifc("spine1", "Ethernet0")
	l := mustLink(t, x, y)

	if _, ok := op.Interface(x); ok {
		t.Fatal("empty Operational has state for x")
	}
	if op.LinkOperUp(l) {
		t.Error("LinkOperUp with no state = true, want false")
	}

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	up := model.InterfaceState{
		Admin:    model.AdminUp,
		Oper:     model.OperUp,
		SpeedBps: 100_000_000_000,
		Counters: model.Counters{InOctets: 1000, OutOctets: 2000, Time: now},
	}
	op.Set(y, up)
	op.Set(x, up)
	if got, ok := op.Interface(x); !ok || got != up {
		t.Errorf("Interface(x) = %+v, %v; want %+v", got, ok, up)
	}
	if !slices.Equal(op.Interfaces(), []model.InterfaceID{x, y}) {
		t.Errorf("Interfaces() = %v, want [%s %s]", op.Interfaces(), x, y)
	}
	if !op.LinkOperUp(l) {
		t.Error("LinkOperUp with both ends up = false")
	}

	down := up
	down.Oper = model.OperDown
	op.Set(y, down)
	if op.LinkOperUp(l) {
		t.Error("LinkOperUp with one end down = true")
	}

	op.Delete(y)
	if _, ok := op.Interface(y); ok {
		t.Error("Interface(y) found after Delete")
	}
	if op.LinkOperUp(l) {
		t.Error("LinkOperUp with one end unknown = true")
	}
}

func TestZeroStatesAreUnknown(t *testing.T) {
	var s model.InterfaceState
	if s.Admin != model.AdminUnknown || s.Oper != model.OperUnknown {
		t.Errorf("zero InterfaceState = %+v, want unknown admin and oper", s)
	}
}

func TestNewState(t *testing.T) {
	s := model.NewState()
	if s.Intended == nil || s.Discovered == nil || s.Operational == nil {
		t.Fatalf("NewState() has a nil layer: %+v", s)
	}
	if s.Intended == s.Discovered {
		t.Error("Intended and Discovered share a Topology")
	}
	// Layers are independent.
	l := mustLink(t, ifc("a", "e0"), ifc("b", "e0"))
	if err := s.Intended.AddLink(l); err != nil {
		t.Fatalf("AddLink: %v", err)
	}
	if s.Discovered.HasLink(l) {
		t.Error("Link added to Intended appears in Discovered")
	}
}
