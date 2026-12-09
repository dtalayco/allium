package fake

// The write path against the CONFIG_DB emulation: the order lands,
// the guard refuses a member on a routed port, a failure mid-plan
// stops the rest, and the delete puts the addresses back. These are
// in-package because they inspect the emulation the switch would
// hold (issue #46). The keys and the bare-key behavior are the ones
// doc/poc-notes/m4-vlan-check.md proved.

import (
	"context"
	"strings"
	"testing"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

const applyFixture = "testdata/spine-leaf-2x4.yaml"

func applyNetwork(t *testing.T) *Network {
	t.Helper()
	n, err := LoadFile(applyFixture)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func scenarioVNFor(t *testing.T) model.VirtualNetwork {
	t.Helper()
	return model.VirtualNetwork{
		Name:    "blue",
		Device:  "leaf1",
		VLANID:  100,
		Members: []model.InterfaceID{{Device: "leaf1", Name: "Ethernet8"}},
		Gateway: "10.1.100.1/24",
	}
}

// seedAddress puts 10.1.1.1/24 on leaf1's Ethernet8 in the
// emulation, as the lab's addressing does.
func seedAddress(t *testing.T, n *Network) {
	t.Helper()
	if err := n.SetAddresses(model.InterfaceID{Device: "leaf1", Name: "Ethernet8"}, "10.1.1.1/24"); err != nil {
		t.Fatal(err)
	}
}

// currentFrom reads the Device's addresses the way the API does:
// through the Driver, not around it.
func currentFrom(t *testing.T, d driver.Driver) map[model.InterfaceID][]string {
	t.Helper()
	addrs, err := d.Addresses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[model.InterfaceID][]string{}
	for name, ps := range addrs {
		out[model.InterfaceID{Device: "leaf1", Name: name}] = ps
	}
	return out
}

func TestApplyCreatePlanLandsTheConfigDB(t *testing.T) {
	n := applyNetwork(t)
	d, err := n.Driver("leaf1")
	if err != nil {
		t.Fatal(err)
	}
	seedAddress(t, n)
	vn := scenarioVNFor(t)
	_, plan, err := vnet.CreatePlan(vn, nil, n.Cabling(), currentFrom(t, d), nil)
	if err != nil {
		t.Fatal(err)
	}
	results, err := d.Apply(context.Background(), plan.Steps)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != len(plan.Steps) {
		t.Fatalf("got %d results for %d steps", len(results), len(plan.Steps))
	}
	for _, r := range results {
		if !r.OK || r.Err != nil {
			t.Fatalf("step %s: ok=%v err=%v", r.Step.Kind, r.OK, r.Err)
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	db := n.config["leaf1"]
	for _, key := range []string{
		"VLAN|Vlan100",
		"VLAN_MEMBER|Vlan100|Ethernet8",
		"VLAN_INTERFACE|Vlan100",
		"VLAN_INTERFACE|Vlan100|10.1.100.1/24",
	} {
		if _, ok := db[key]; !ok {
			t.Errorf("CONFIG_DB is missing %s", key)
		}
	}
	// The address and the bare router-interface key both go: the
	// bare key would keep the port a router port (the addendum).
	for _, key := range []string{"INTERFACE|Ethernet8|10.1.1.1/24", "INTERFACE|Ethernet8"} {
		if _, ok := db[key]; ok {
			t.Errorf("CONFIG_DB still holds %s, the create should have taken it", key)
		}
	}
	if got := db["VLAN_MEMBER|Vlan100|Ethernet8"]["tagging_mode"]; got != "untagged" {
		t.Errorf("member tagging_mode = %q, want untagged", got)
	}
}

func TestApplyRefusesAMemberOnARoutedPort(t *testing.T) {
	n := applyNetwork(t)
	d, err := n.Driver("leaf1")
	if err != nil {
		t.Fatal(err)
	}
	seedAddress(t, n)
	steps := []vnet.Step{
		{Kind: vnet.StepAddMember, Device: "leaf1", VLANID: 100, Port: model.InterfaceID{Device: "leaf1", Name: "Ethernet8"}},
		{Kind: vnet.StepCreateVLAN, Device: "leaf1", VLANID: 100},
	}
	results, err := d.Apply(context.Background(), steps)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want the plan stopped at the first failure", len(results))
	}
	if results[0].OK || results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "half-apply") {
		t.Fatalf("first step: ok=%v err=%v, want a refusal about half-applying", results[0].OK, results[0].Err)
	}
}

func TestApplyStopsAtAFailurePartway(t *testing.T) {
	n := applyNetwork(t)
	d, err := n.Driver("leaf1")
	if err != nil {
		t.Fatal(err)
	}
	n.ApplyHook = func(s vnet.Step) error {
		if s.Kind == vnet.StepAddMember {
			return context.DeadlineExceeded
		}
		return nil
	}
	vn := scenarioVNFor(t)
	_, plan, err := vnet.CreatePlan(vn, nil, n.Cabling(), currentAddresses(), nil)
	if err != nil {
		t.Fatal(err)
	}
	results, err := d.Apply(context.Background(), plan.Steps)
	if err != nil {
		t.Fatal(err)
	}
	// The address removal and the VLAN land; the member fails;
	// nothing after it is attempted.
	if len(results) != 3 {
		t.Fatalf("got %d results, want 3 (2 landed + the failure)", len(results))
	}
	for _, r := range results[:2] {
		if !r.OK {
			t.Errorf("step %s: ok=%v, want the steps before the failure to land", r.Step.Kind, r.OK)
		}
	}
	if results[2].OK || results[2].Err == nil {
		t.Errorf("failing step reported ok=%v err=%v", results[2].OK, results[2].Err)
	}
}

func TestApplyDeletePutsTheAddressesBack(t *testing.T) {
	n := applyNetwork(t)
	d, err := n.Driver("leaf1")
	if err != nil {
		t.Fatal(err)
	}
	seedAddress(t, n)
	vn := scenarioVNFor(t)
	stored, plan, err := vnet.CreatePlan(vn, nil, n.Cabling(), currentFrom(t, d), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(context.Background(), plan.Steps); err != nil {
		t.Fatal(err)
	}
	results, err := d.Apply(context.Background(), vnet.DeletePlan(stored).Steps)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.OK || r.Err != nil {
			t.Fatalf("delete step %s: ok=%v err=%v", r.Step.Kind, r.OK, r.Err)
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	db := n.config["leaf1"]
	// The address comes back, and with it the bare key, as the
	// switch held it (the addendum).
	if got := db[addressKey(model.InterfaceID{Device: "leaf1", Name: "Ethernet8"}, "10.1.1.1/24")]; got == nil {
		t.Error("the delete did not put 10.1.1.1/24 back on Ethernet8")
	}
	if _, ok := db[portKey(model.InterfaceID{Device: "leaf1", Name: "Ethernet8"})]; !ok {
		t.Error("the delete did not put the bare INTERFACE|Ethernet8 key back")
	}
	for _, key := range []string{
		"VLAN|Vlan100",
		"VLAN_MEMBER|Vlan100|Ethernet8",
		"VLAN_INTERFACE|Vlan100",
		"VLAN_INTERFACE|Vlan100|10.1.100.1/24",
	} {
		if _, ok := db[key]; ok {
			t.Errorf("CONFIG_DB still holds %s after the delete", key)
		}
	}
}

func TestVirtualNetworkStateReadsBackWhatApplyLanded(t *testing.T) {
	n := applyNetwork(t)
	d, err := n.Driver("leaf1")
	if err != nil {
		t.Fatal(err)
	}
	vn := scenarioVNFor(t)
	stored, plan, err := vnet.CreatePlan(vn, nil, n.Cabling(), currentAddresses(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(context.Background(), plan.Steps); err != nil {
		t.Fatal(err)
	}
	ob, err := d.VirtualNetworkState(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if !ob.VLANExists || ob.Gateway != "10.1.100.1/24" ||
		len(ob.Members) != 1 || ob.Members[0].Name != "Ethernet8" ||
		len(ob.Propagated) != 1 {
		t.Fatalf("read-back = %+v, want the VLAN, its member and gateway", ob)
	}
	if _, err := d.Apply(context.Background(), vnet.DeletePlan(stored).Steps); err != nil {
		t.Fatal(err)
	}
	ob, err = d.VirtualNetworkState(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if ob.VLANExists || len(ob.Members) != 0 || ob.Gateway != "" {
		t.Fatalf("after the delete the read-back = %+v, want nothing", ob)
	}
	if st, _ := vnet.Verify(stored, ob, nil); st != vnet.StatusPending {
		t.Fatalf("after the delete the status is %s, want pending", st)
	}
}

// currentAddresses is the plan input for tests that do not seed the
// emulation: the address Ethernet8 would carry in the lab.
func currentAddresses() map[model.InterfaceID][]string {
	return map[model.InterfaceID][]string{
		{Device: "leaf1", Name: "Ethernet8"}: {"10.1.1.1/24"},
	}
}
