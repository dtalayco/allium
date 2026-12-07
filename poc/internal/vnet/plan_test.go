package vnet

// The plan: the order is the thing (doc/poc-notes/m4-vlan-check.md),
// so the tests assert step order exactly, plus what the create takes
// and what the delete puts back.

import (
	"strings"
	"testing"

	"github.com/dtalayco/allium/poc/internal/model"
)

func fixture(t *testing.T) (*model.Topology, map[model.InterfaceID][]string) {
	t.Helper()
	topo := model.NewTopology()
	for _, d := range []model.DeviceID{"leaf1", "spine1"} {
		if err := topo.AddDevice(d); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []model.InterfaceID{
		{Device: "leaf1", Name: "Ethernet0"}, {Device: "leaf1", Name: "Ethernet8"},
		{Device: "leaf1", Name: "Ethernet12"}, {Device: "spine1", Name: "Ethernet0"},
	} {
		if err := topo.AddInterface(p); err != nil {
			t.Fatal(err)
		}
	}
	l, err := model.NewLink(model.InterfaceID{Device: "leaf1", Name: "Ethernet0"}, model.InterfaceID{Device: "spine1", Name: "Ethernet0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := topo.AddLink(l); err != nil {
		t.Fatal(err)
	}
	current := map[model.InterfaceID][]string{
		{Device: "leaf1", Name: "Ethernet8"}:  {"10.1.1.1/24"},
		{Device: "leaf1", Name: "Ethernet12"}: {"10.1.2.1/24"},
	}
	return topo, current
}

func scenarioVN() model.VirtualNetwork {
	return model.VirtualNetwork{
		Name:    "blue",
		Device:  "leaf1",
		VLANID:  100,
		Members: []model.InterfaceID{{Device: "leaf1", Name: "Ethernet8"}, {Device: "leaf1", Name: "Ethernet12"}},
		Gateway: "10.1.100.1/24",
	}
}

func TestCreatePlanOrder(t *testing.T) {
	topo, current := fixture(t)
	vn := scenarioVN()
	stored, plan, err := CreatePlan(vn, nil, topo, current, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The addresses come off first (the switch refuses a member on a
	// routed port), then the VLAN, then the members, then the gateway.
	// Members are canonical-ordered, so Ethernet12 precedes Ethernet8.
	want := []StepKind{StepRemoveAddress, StepRemoveAddress, StepCreateVLAN, StepAddMember, StepAddMember, StepAddGateway}
	if len(plan.Steps) != len(want) {
		t.Fatalf("got %d steps, want %d:\n%s", len(plan.Steps), len(want), plan)
	}
	for i, k := range want {
		if plan.Steps[i].Kind != k {
			t.Fatalf("step %d: got %s, want %s:\n%s", i, plan.Steps[i].Kind, k, plan)
		}
	}
	if stored.VLANID != 100 {
		t.Fatalf("stored VLAN %d, want the given 100", stored.VLANID)
	}
	if len(stored.Taken) != 2 {
		t.Fatalf("stored takes %d addresses, want 2", len(stored.Taken))
	}
	if plan.Steps[0].Port.Name != "Ethernet12" || plan.Steps[1].Port.Name != "Ethernet8" {
		t.Fatalf("address steps out of canonical order: %s then %s", plan.Steps[0].Port, plan.Steps[1].Port)
	}
}

func TestCreatePlanAllocates(t *testing.T) {
	topo, current := fixture(t)
	vn := scenarioVN()
	vn.VLANID = 0
	stored, plan, err := CreatePlan(vn, nil, topo, current, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stored.VLANID != model.MinVLANID {
		t.Fatalf("allocated VLAN %d, want %d (nothing taken yet)", stored.VLANID, model.MinVLANID)
	}
	if plan.Steps[2].Kind != StepCreateVLAN || plan.Steps[2].VLANID != model.MinVLANID {
		t.Fatalf("create step carries VLAN %d, want %d", plan.Steps[2].VLANID, model.MinVLANID)
	}
	// With VLAN 2 taken on leaf1, the next free is 3.
	taken := []model.VirtualNetwork{{Name: "red", Device: "leaf1", VLANID: 2}}
	stored2, _, err := CreatePlan(vn, taken, topo, current, nil)
	if err != nil || stored2.VLANID != model.MinVLANID+1 {
		t.Fatalf("with 2 taken: got %d, %v; want 3", stored2.VLANID, err)
	}
}

func TestCreatePlanSkipsQuietPorts(t *testing.T) {
	topo, _ := fixture(t)
	vn := scenarioVN()
	stored, plan, err := CreatePlan(vn, nil, topo, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Taken) != 0 {
		t.Fatalf("took %d addresses from ports that hold none", len(stored.Taken))
	}
	if plan.Steps[0].Kind != StepCreateVLAN {
		t.Fatalf("first step is %s, want create-vlan when no port holds an address", plan.Steps[0].Kind)
	}
}

func TestCreatePlanRefusesBadInput(t *testing.T) {
	topo, current := fixture(t)
	vn := scenarioVN()
	vn.Members = []model.InterfaceID{{Device: "leaf1", Name: "Ethernet0"}}
	if _, _, err := CreatePlan(vn, nil, topo, current, nil); err == nil {
		t.Fatal("a member on a fabric Link should refuse the plan")
	}
}

func TestDeletePlanIsTheReverse(t *testing.T) {
	topo, current := fixture(t)
	stored, _, err := CreatePlan(scenarioVN(), nil, topo, current, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan := DeletePlan(stored)
	want := []StepKind{StepRemoveGateway, StepRemoveMember, StepRemoveMember, StepDeleteVLAN, StepRestoreAddress, StepRestoreAddress}
	if len(plan.Steps) != len(want) {
		t.Fatalf("got %d steps, want %d:\n%s", len(plan.Steps), len(want), plan)
	}
	for i, k := range want {
		if plan.Steps[i].Kind != k {
			t.Fatalf("step %d: got %s, want %s:\n%s", i, plan.Steps[i].Kind, k, plan)
		}
	}
	// What the delete puts back is exactly what the create took.
	for i, tk := range stored.Taken {
		s := plan.Steps[len(want)-len(stored.Taken)+i]
		if s.Port != tk.Iface || s.Prefix != tk.Prefix {
			t.Fatalf("restore step %d: %s %s, want %s %s", i, s.Port, s.Prefix, tk.Iface, tk.Prefix)
		}
	}
}

func TestPlanIsShowable(t *testing.T) {
	topo, current := fixture(t)
	_, plan, err := CreatePlan(scenarioVN(), nil, topo, current, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := plan.String()
	for _, frag := range []string{"remove address 10.1.1.1/24", "create VLAN 100", "untagged to VLAN 100", "gateway 10.1.100.1/24"} {
		if !strings.Contains(s, frag) {
			t.Fatalf("preview missing %q:\n%s", frag, s)
		}
	}
}
