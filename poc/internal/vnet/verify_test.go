package vnet

// The five statuses, each with the situation that earns it (issue
// #47): never applied, whole match, hand-changed after a whole
// apply, a stopped apply's prefix, and a stopped apply's leftover.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/dtalayco/allium/poc/internal/model"
)

func vn100() model.VirtualNetwork {
	return model.VirtualNetwork{
		Name:    "blue",
		Device:  "leaf1",
		VLANID:  100,
		Members: []model.InterfaceID{{Device: "leaf1", Name: "Ethernet8"}},
		Gateway: "10.1.100.1/24",
	}
}

func wholeObserved() Observed {
	return Observed{
		VLANExists: true,
		Members:    []model.InterfaceID{{Device: "leaf1", Name: "Ethernet8"}},
		Gateway:    "10.1.100.1/24",
		Propagated: []model.InterfaceID{{Device: "leaf1", Name: "Ethernet8"}},
	}
}

func allOK(steps ...Step) []StepResult {
	var out []StepResult
	for _, s := range steps {
		out = append(out, StepResult{Step: s, OK: true})
	}
	return out
}

func TestVerifyPending(t *testing.T) {
	st, d := Verify(vn100(), Observed{}, nil)
	if st != StatusPending || len(d) != 0 {
		t.Fatalf("got %s with %d diffs, want pending with none", st, len(d))
	}
}

func TestVerifyApplied(t *testing.T) {
	last := allOK(
		Step{Kind: StepRemoveAddress}, Step{Kind: StepCreateVLAN},
		Step{Kind: StepAddMember}, Step{Kind: StepAddGateway},
	)
	st, d := Verify(vn100(), wholeObserved(), last)
	if st != StatusApplied || len(d) != 0 {
		t.Fatalf("got %s with %d diffs, want applied with none", st, len(d))
	}
}

func TestVerifyDriftedAfterAWholeApply(t *testing.T) {
	last := allOK(Step{Kind: StepCreateVLAN}, Step{Kind: StepAddMember}, Step{Kind: StepAddGateway})
	ob := wholeObserved()
	ob.Members = nil // a hand change removed the member
	ob.Propagated = nil
	st, d := Verify(vn100(), ob, last)
	if st != StatusDrifted {
		t.Fatalf("got %s, want drifted", st)
	}
	found := false
	for _, x := range d {
		if x.Kind == "member" {
			found = true
		}
	}
	if !found {
		t.Fatalf("diffs do not name the missing member: %v", d)
	}
}

func TestVerifyPartiallyApplied(t *testing.T) {
	// The apply stopped at the member: the VLAN landed, the member
	// did not, and that prefix is exactly what the switch holds.
	last := append(allOK(Step{Kind: StepRemoveAddress}, Step{Kind: StepCreateVLAN}),
		StepResult{Step: Step{Kind: StepAddMember}, Err: context.DeadlineExceeded})
	ob := Observed{VLANExists: true}
	st, d := Verify(vn100(), ob, last)
	if st != StatusPartiallyApplied {
		t.Fatalf("got %s, want partially-applied", st)
	}
	if len(d) == 0 {
		t.Fatal("partially-applied should carry the missing pieces as diffs")
	}
}

func TestVerifyPartiallyAppliedDelete(t *testing.T) {
	// The delete stopped at its second remove-member (review round
	// 1, F6): the gateway and the first member came off; the VLAN
	// and the second member stand. The prefix is the intent minus
	// the landed removals — partially applied, not failed. Before
	// the replay fix this read failed, because the prefix was
	// computed from create-kind steps alone.
	vn := model.VirtualNetwork{
		Name:    "blue",
		Device:  "leaf1",
		VLANID:  100,
		Members: []model.InterfaceID{{Device: "leaf1", Name: "Ethernet8"}, {Device: "leaf1", Name: "Ethernet12"}},
		Gateway: "10.1.100.1/24",
	}
	e8 := model.InterfaceID{Device: "leaf1", Name: "Ethernet8"}
	e12 := model.InterfaceID{Device: "leaf1", Name: "Ethernet12"}
	last := append(allOK(
		Step{Kind: StepRemoveGateway, VLANID: 100, Prefix: "10.1.100.1/24"},
		Step{Kind: StepRemoveMember, VLANID: 100, Port: e8},
	), StepResult{Step: Step{Kind: StepRemoveMember, VLANID: 100, Port: e12}, Err: context.DeadlineExceeded})
	ob := Observed{
		VLANExists: true,
		Members:    []model.InterfaceID{e12},
		Gateway:    "",
		Propagated: []model.InterfaceID{e12},
	}
	st, d := Verify(vn, ob, last)
	if st != StatusPartiallyApplied {
		t.Fatalf("got %s, want partially-applied", st)
	}
	if len(d) == 0 {
		t.Fatal("partially-applied should carry the missing pieces as diffs")
	}
}

func TestVerifyFailedLeftover(t *testing.T) {
	// The apply stopped at the member, but the switch holds a member
	// that is not in the prefix and not the whole: a failed leftover.
	last := append(allOK(Step{Kind: StepRemoveAddress}, Step{Kind: StepCreateVLAN}),
		StepResult{Step: Step{Kind: StepAddMember}, Err: context.DeadlineExceeded})
	ob := wholeObserved()
	ob.Gateway = "" // the gateway never landed, but the member did
	st, d := Verify(vn100(), ob, last)
	if st != StatusFailed {
		t.Fatalf("got %s, want failed", st)
	}
	if len(d) == 0 {
		t.Fatal("failed should carry the differences")
	}
}

func TestVerifyObservedWithoutHistory(t *testing.T) {
	// The controller restarted and lost the apply history: a whole
	// match is applied, anything else is drifted.
	st, _ := Verify(vn100(), wholeObserved(), nil)
	if st != StatusApplied {
		t.Fatalf("got %s, want applied for a whole match without history", st)
	}
	st, _ = Verify(vn100(), Observed{VLANExists: true}, nil)
	if st != StatusDrifted {
		t.Fatalf("got %s, want drifted for a partial match without history", st)
	}
}

// The API promises lowercase keys (poc/docs/api.md documents
// {"kind": ..., "detail": ...}); Go's default marshaling would
// capitalize them. Pin the wire shape so the docs and the JSON
// cannot drift apart.
func TestDiffJSONShape(t *testing.T) {
	b, err := json.Marshal(Diff{Kind: "member", Detail: "member leaf1:Ethernet12 is missing"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"kind":"member","detail":"member leaf1:Ethernet12 is missing"}`
	if string(b) != want {
		t.Errorf("diff JSON = %s, want %s", b, want)
	}
}
