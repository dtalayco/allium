package model_test

import (
	"slices"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
)

func mustSet(t *testing.T, op *model.Operational, i model.InterfaceID, s model.InterfaceState) {
	t.Helper()
	if err := op.Set(i, s); err != nil {
		t.Fatalf("Set(%s): %v", i, err)
	}
}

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
	mustSet(t, op, y, up)
	mustSet(t, op, x, up)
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
	mustSet(t, op, y, down)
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

func TestZeroOperationalIsUsable(t *testing.T) {
	var zero model.Operational
	op := &zero
	x := ifc("a", "e0")
	if _, ok := op.Interface(x); ok {
		t.Error("zero Operational has state")
	}
	op.Delete(x) // no-op, must not panic
	mustSet(t, op, x, model.InterfaceState{Oper: model.OperUp})
	if s, ok := op.Interface(x); !ok || s.Oper != model.OperUp {
		t.Errorf("Interface(x) = %+v, %v; want oper up", s, ok)
	}
}

func TestSetInvalidInterface(t *testing.T) {
	op := model.NewOperational()
	if err := op.Set(ifc("a", ""), model.InterfaceState{}); err == nil {
		t.Error("Set with empty Interface name succeeded")
	}
}

func TestZeroStateHasNoPanics(t *testing.T) {
	var s model.State
	l := mustLink(t, ifc("a", "e0"), ifc("b", "e0"))

	// Reads on nil layers behave as empty.
	if len(s.Discovered.Devices()) != 0 || len(s.Discovered.Links()) != 0 {
		t.Error("nil Topology is not empty")
	}
	if s.Intended.HasLink(l) || s.Intended.HasDevice("a") || s.Intended.HasInterface(l.A()) {
		t.Error("nil Topology has contents")
	}
	if _, ok := s.Intended.Device("a"); ok {
		t.Error("nil Topology has Device a")
	}
	if _, ok := s.Intended.Peer(l.A()); ok {
		t.Error("nil Topology has a peer")
	}
	if len(s.Intended.LinksOf("a")) != 0 {
		t.Error("nil Topology has Links")
	}
	if len(s.Operational.Interfaces()) != 0 || s.Operational.LinkOperUp(l) {
		t.Error("nil Operational is not empty")
	}
	if _, ok := s.Operational.Interface(l.A()); ok {
		t.Error("nil Operational has state")
	}
	s.Operational.Delete(l.A())

	// Writes on nil layers return errors.
	if err := s.Discovered.AddDevice("a"); err == nil {
		t.Error("AddDevice on nil Topology succeeded")
	}
	if err := s.Discovered.AddInterface(l.A()); err == nil {
		t.Error("AddInterface on nil Topology succeeded")
	}
	if err := s.Discovered.AddLink(l); err == nil {
		t.Error("AddLink on nil Topology succeeded")
	}
	if err := s.Operational.Set(l.A(), model.InterfaceState{}); err == nil {
		t.Error("Set on nil Operational succeeded")
	}
}
