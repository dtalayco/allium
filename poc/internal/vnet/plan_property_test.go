package vnet

// The plan package's side of the one thing that must not break
// (stage 5). The plan is the contract the applier writes, so these
// checks state the six kinds of property over the project's own
// functions — CreatePlan and DeletePlan — and enumerate the small
// input space: member subsets of one to three host-facing ports, the
// gateway present or absent, and the VLAN ID asked for (0 to
// allocate, the bottom and the top of the range, and the values
// validation refuses). The write path's side of the same contract
// lives in internal/driver/sonic/applier_property_test.go, which
// runs the real sonic driver against the in-memory Redis double.

import (
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/dtalayco/allium/poc/internal/model"
)

// planTopo builds a topology with leaf1 and the given interfaces and
// no fabric links at all, which is what makes them host-facing.
func planTopo(t *testing.T, ports ...string) *model.Topology {
	t.Helper()
	topo := model.NewTopology()
	if err := topo.AddDevice("leaf1"); err != nil {
		t.Fatal(err)
	}
	for _, p := range ports {
		if err := topo.AddInterface(model.InterfaceID{Device: "leaf1", Name: p}); err != nil {
			t.Fatal(err)
		}
	}
	return topo
}

func planVNet(members []model.InterfaceID, gw string, vid int) model.VirtualNetwork {
	return model.VirtualNetwork{
		Name: "prop", Device: "leaf1", VLANID: vid,
		Members: members, Gateway: gw,
	}
}

func m(ids ...string) []model.InterfaceID {
	out := make([]model.InterfaceID, len(ids))
	for i, name := range ids {
		out[i] = model.InterfaceID{Device: "leaf1", Name: name}
	}
	return out
}

// currentAddrs is what the ports hold today, two prefixes each: the
// plan's first moves take them and delete puts them back.
func currentAddrs(members []model.InterfaceID) map[model.InterfaceID][]string {
	cur := map[model.InterfaceID][]string{}
	for i, member := range members {
		cur[member] = []string{
			"10.9." + strconv.Itoa(i+1) + ".1/24",
			"fd00:0:9:" + strconv.Itoa(i+1) + "::1/64",
		}
	}
	return cur
}

// TestPropertyPlanState: what a plan may exist. Every step sits on
// the one Device, the kinds come in the order the switch enforces
// (the addresses off first, then the VLAN, then the members, then the
// gateway), each kind carries the fields its kind names, the stored
// network records one taken address per removed prefix, and the
// delete plan is the reverse with one restore per taken address.
func TestPropertyPlanState(t *testing.T) {
	topo := planTopo(t, "Ethernet8", "Ethernet12", "Ethernet0")
	hosts := []model.DeviceID{"host1", "host2"}
	subsets := [][]model.InterfaceID{
		m("Ethernet8"),
		m("Ethernet8", "Ethernet12"),
		m("Ethernet8", "Ethernet12", "Ethernet0"),
	}
	for _, members := range subsets {
		for _, gw := range []string{"", "10.1.100.1/24"} {
			for _, vid := range []int{0, 2, 4094} {
				caseName := "members" + strconv.Itoa(len(members)) + " gw" + gw + " vid" + strconv.Itoa(vid)
				cur := currentAddrs(members)
				stored, plan, err := CreatePlan(planVNet(members, gw, vid), nil, topo, cur, hosts)
				if err != nil {
					t.Fatalf("%s: %v", caseName, err)
				}
				if stored.VLANID < model.MinVLANID || stored.VLANID > model.MaxVLANID {
					t.Errorf("%s: stored VLAN %d outside %d..%d", caseName, stored.VLANID, model.MinVLANID, model.MaxVLANID)
				}
				// The kind order: removes, the VLAN, the members, the gateway.
				wantKinds := []StepKind{}
				for range members {
					wantKinds = append(wantKinds, StepRemoveAddress, StepRemoveAddress)
				}
				wantKinds = append(wantKinds, StepCreateVLAN)
				for range members {
					wantKinds = append(wantKinds, StepAddMember)
				}
				if gw != "" {
					wantKinds = append(wantKinds, StepAddGateway)
				}
				if len(plan.Steps) != len(wantKinds) {
					t.Fatalf("%s: %d steps, want %d", caseName, len(plan.Steps), len(wantKinds))
				}
				for i, s := range plan.Steps {
					if s.Device != "leaf1" {
						t.Errorf("%s: step %d on device %q, want leaf1", caseName, i, s.Device)
					}
					if s.Kind != wantKinds[i] {
						t.Errorf("%s: step %d kind %q, want %q", caseName, i, s.Kind, wantKinds[i])
					}
					switch s.Kind {
					case StepRemoveAddress:
						if s.Port == (model.InterfaceID{}) || !in(members, s.Port) {
							t.Errorf("%s: remove-address step %d port %+v", caseName, i, s.Port)
						}
						if _, _, err := net.ParseCIDR(s.Prefix); err != nil {
							t.Errorf("%s: remove-address step %d prefix %q", caseName, i, s.Prefix)
						}
					case StepCreateVLAN:
						if s.VLANID != stored.VLANID || s.Port != (model.InterfaceID{}) {
							t.Errorf("%s: create-vlan step %+v", caseName, s)
						}
					case StepAddMember:
						if !in(members, s.Port) || s.VLANID != stored.VLANID {
							t.Errorf("%s: add-member step %+v", caseName, s)
						}
					case StepAddGateway:
						if s.Prefix != gw || s.VLANID != stored.VLANID {
							t.Errorf("%s: add-gateway step %+v", caseName, s)
						}
					default:
						t.Errorf("%s: create plan carries a delete step %q", caseName, s.Kind)
					}
				}
				// One taken record per prefix the create takes.
				if len(stored.Taken) != 2*len(members) {
					t.Errorf("%s: %d taken addresses, want %d", caseName, len(stored.Taken), 2*len(members))
				}
				// The delete is the reverse: one restore per taken address,
				// the gateway off first, the VLAN gone, no create step.
				dp := DeletePlan(stored)
				restores, deleteVLAN, removeGateway := 0, 0, 0
				for _, s := range dp.Steps {
					if s.Device != "leaf1" {
						t.Errorf("%s: delete step on device %q", caseName, s.Device)
					}
					switch s.Kind {
					case StepRestoreAddress:
						restores++
						if _, _, err := net.ParseCIDR(s.Prefix); err != nil {
							t.Errorf("%s: restore step prefix %q", caseName, s.Prefix)
						}
					case StepDeleteVLAN:
						deleteVLAN++
					case StepRemoveGateway:
						removeGateway++
						if s.Prefix != gw {
							t.Errorf("%s: remove-gateway prefix %q, want %q", caseName, s.Prefix, gw)
						}
					case StepCreateVLAN, StepAddMember, StepAddGateway:
						t.Errorf("%s: delete carries a create step %q", caseName, s.Kind)
					}
				}
				if restores != len(stored.Taken) {
					t.Errorf("%s: %d restores, want %d", caseName, restores, len(stored.Taken))
				}
				if deleteVLAN != 1 {
					t.Errorf("%s: %d delete-vlan steps", caseName, deleteVLAN)
				}
				if want := 0; gw == "" && removeGateway != want {
					t.Errorf("%s: %d remove-gateway steps with no gateway", caseName, removeGateway)
				}
				if gw != "" && removeGateway != 1 {
					t.Errorf("%s: %d remove-gateway steps with a gateway", caseName, removeGateway)
				}
			}
		}
	}
}

func namedVN(name string) model.VirtualNetwork {
	return model.VirtualNetwork{Name: name, Device: "leaf1", VLANID: 2, Members: m("Ethernet8")}
}

func in(list []model.InterfaceID, id model.InterfaceID) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

// TestPropertyPlanPrecondition: when a plan may exist. Every
// refusal below returns an error and no plan — a refusal that still
// handed back steps would write the switch against its own rules —
// and the one call the refusals mutate is accepted, so the checks
// below are not passing on a function that never says yes.
func TestPropertyPlanPrecondition(t *testing.T) {
	topo := planTopo(t, "Ethernet8", "Ethernet12")
	// A fabric Link on Ethernet12 makes it not host-facing.
	spine := model.InterfaceID{Device: "spine1", Name: "Ethernet0"}
	if err := topo.AddDevice("spine1"); err != nil {
		t.Fatal(err)
	}
	if err := topo.AddInterface(spine); err != nil {
		t.Fatal(err)
	}
	link, err := model.NewLink(model.InterfaceID{Device: "leaf1", Name: "Ethernet12"}, spine)
	if err != nil {
		t.Fatal(err)
	}
	if err := topo.AddLink(link); err != nil {
		t.Fatal(err)
	}
	one := m("Ethernet8")
	port8 := model.InterfaceID{Device: "leaf1", Name: "Ethernet8"}
	taken := map[model.InterfaceID][]string{port8: {"10.1.1.1/24"}}
	unnamed := planVNet(one, "", 0)
	unnamed.Name = ""

	refusals := []struct {
		name string
		vn   model.VirtualNetwork
		set  []model.VirtualNetwork
		topo *model.Topology
	}{
		{"empty name", unnamed, nil, topo},
		{"empty device", model.VirtualNetwork{Name: "prop", Members: one}, nil, topo},
		{"no members", planVNet(nil, "", 0), nil, topo},
		{"VLAN 1, which this image cannot manage", planVNet(one, "", 1), nil, topo},
		{"VLAN past the top of the range", planVNet(one, "", 4095), nil, topo},
		{"member on another Device", model.VirtualNetwork{Name: "prop", Device: "leaf1", VLANID: 2, Members: append(one, model.InterfaceID{Device: "leaf2", Name: "Ethernet8"}), Gateway: ""}, nil, topo},
		{"member not in the Intended topology", model.VirtualNetwork{Name: "prop", Device: "leaf1", VLANID: 2, Members: m("Ethernet4"), Gateway: ""}, nil, topo},
		{"member on a fabric Link, not host-facing", planVNet(m("Ethernet12"), "", 0), nil, topo},
		{"VLAN already taken on the Device", planVNet(one, "", 7), []model.VirtualNetwork{{Name: "other", Device: "leaf1", VLANID: 7, Members: m("Ethernet0")}}, topo},
		{"gateway outside the advertised pool", planVNet(one, "192.168.1.1/24", 0), nil, topo},
		{"gateway overlapping an in-use subnet", planVNet(one, "10.1.1.5/24", 0), nil, topo},
		{"member another network holds", planVNet(one, "", 2), []model.VirtualNetwork{{Name: "other", Device: "leaf1", VLANID: 7, Members: m("Ethernet8")}}, topo},
		{"member listed twice", planVNet([]model.InterfaceID{port8, port8}, "", 0), nil, topo},
		{"name over the limit", namedVN(strings.Repeat("x", model.MaxNameLen+1)), nil, topo},
		{"name with a slash", namedVN("a/b"), nil, topo},
	}
	for _, r := range refusals {
		// takenSubnets derives the in-use subnets from current; pass the
		// same addresses the refusal names so the check is honest.
		_, plan, err := CreatePlan(r.vn, r.set, r.topo, taken, []model.DeviceID{"host1"})
		if err == nil {
			t.Errorf("%s: accepted, want a refusal", r.name)
			continue
		}
		if len(plan.Steps) != 0 {
			t.Errorf("%s: refusal still produced %d steps", r.name, len(plan.Steps))
		}
	}
	// The positive control: the same call with one host-facing member,
	// a free VLAN and no gateway is accepted.
	_, plan, err := CreatePlan(planVNet(one, "", 0), nil, topo, taken, []model.DeviceID{"host1"})
	if err != nil {
		t.Fatalf("positive control refused: %v", err)
	}
	if len(plan.Steps) == 0 {
		t.Fatal("positive control produced no plan")
	}
}
