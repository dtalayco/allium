package vnet

// The Store's apply bookkeeping: BeginApply refuses when there is
// nothing pending or an apply already runs; FinishApply consumes the
// plan, removes the entry on a whole delete, and keeps the plan for a
// retry when the apply never reached the switch (issue #48).

import (
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
)

func TestStoreBeginFinishApply(t *testing.T) {
	s := NewStore()
	s.Put(Entry{VN: model.VirtualNetwork{Name: "blue"}, Status: StatusPending})
	if _, ok := s.BeginApply("blue"); ok {
		t.Fatal("BeginApply with no pending plan succeeded")
	}
	plan := Plan{VN: "blue", Steps: []Step{{Kind: StepCreateVLAN, Device: "leaf1", VLANID: 100}}}
	e, _ := s.Get("blue")
	e.Pending = &plan
	s.Put(e)
	got, ok := s.BeginApply("blue")
	if !ok || got.Pending == nil || !got.Applying {
		t.Fatalf("BeginApply = %+v, %v", got, ok)
	}
	if _, ok := s.BeginApply("blue"); ok {
		t.Fatal("a second BeginApply succeeded while applying")
	}
	s.FinishApply("blue", []StepResult{{Step: plan.Steps[0], OK: true}}, false, "")
	e, _ = s.Get("blue")
	if e.Applying || e.Pending != nil || len(e.Results) != 1 {
		t.Errorf("after FinishApply: %+v, want the plan consumed and the results kept", e)
	}
}

func TestStoreFinishApplyRetryAndRemove(t *testing.T) {
	s := NewStore()
	plan := Plan{VN: "blue", Steps: []Step{{Kind: StepDeleteVLAN, Device: "leaf1"}}}
	s.Put(Entry{VN: model.VirtualNetwork{Name: "blue"}, Pending: &plan, PendingDelete: true})
	s.BeginApply("blue")
	s.FinishApply("blue", nil, false, "device unreachable")
	e, _ := s.Get("blue")
	if e.Pending == nil || e.ApplyErr == "" || e.Applying {
		t.Errorf("after an attempt that never reached the switch: %+v, want the plan pending and the error recorded", e)
	}
	s.BeginApply("blue")
	s.FinishApply("blue", []StepResult{{Step: plan.Steps[0], OK: true}}, true, "")
	if _, ok := s.Get("blue"); ok {
		t.Error("the entry survived a whole delete")
	}
}

func TestStoreUpdateVerifyKeepsUpdatedAt(t *testing.T) {
	s := NewStore()
	s.Put(Entry{VN: model.VirtualNetwork{Name: "blue"}, UpdatedAt: time.Unix(100, 0)})
	s.UpdateVerify("blue", StatusApplied, nil, "")
	got, _ := s.Get("blue")
	if got.Status != StatusApplied || !got.UpdatedAt.Equal(time.Unix(100, 0)) {
		t.Errorf("after UpdateVerify: %+v, want the status set and UpdatedAt unmoved", got)
	}
}

func TestStoreListSorted(t *testing.T) {
	s := NewStore()
	s.Put(Entry{VN: model.VirtualNetwork{Name: "green"}})
	s.Put(Entry{VN: model.VirtualNetwork{Name: "blue"}})
	got := s.List()
	if len(got) != 2 || got[0].VN.Name != "blue" || got[1].VN.Name != "green" {
		t.Errorf("List = %v, want blue then green", got)
	}
}

func TestStoreCreateRefusesClashes(t *testing.T) {
	// Create checks the name and the VLAN under one lock (review
	// round 1, F9): two racing creates cannot both land.
	s := NewStore()
	if err := s.Create(Entry{VN: model.VirtualNetwork{Name: "blue", Device: "leaf1", VLANID: 2}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Create(Entry{VN: model.VirtualNetwork{Name: "blue", Device: "leaf1", VLANID: 3}}); err == nil {
		t.Error("a second create under the same name was accepted")
	}
	if err := s.Create(Entry{VN: model.VirtualNetwork{Name: "red", Device: "leaf1", VLANID: 2}}); err == nil {
		t.Error("a VLAN already taken on the Device was accepted")
	}
	if err := s.Create(Entry{VN: model.VirtualNetwork{Name: "red", Device: "leaf2", VLANID: 2}}); err != nil {
		t.Errorf("leaf2's VLAN 2 is another Device's: %v", err)
	}
}
