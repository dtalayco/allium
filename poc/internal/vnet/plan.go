// Package vnet computes the plan: the ordered, per-Device list of
// changes that creates or deletes a Virtual Network (issue #45). The
// plan is data — the UI shows it before anything is applied, and the
// driver (#46) applies it step by step. The order is the one
// doc/poc-notes/m4-vlan-check.md proved: a member port's addresses
// come off before the port joins a VLAN, because the switch refuses a
// VLAN member on a routed port, and a raw write in that state
// half-applies.
package vnet

import (
	"fmt"
	"sort"

	"github.com/dtalayco/allium/poc/internal/model"
)

// StepKind names what one step does on the switch.
type StepKind string

// The step kinds, in the order a create plan emits them (take the
// ports' addresses, build the VLAN, add the members, give it the
// gateway) and a delete plan reverses them.
const (
	StepRemoveAddress  StepKind = "remove-address"
	StepCreateVLAN     StepKind = "create-vlan"
	StepAddMember      StepKind = "add-member"
	StepAddGateway     StepKind = "add-gateway"
	StepRemoveGateway  StepKind = "remove-gateway"
	StepRemoveMember   StepKind = "remove-member"
	StepDeleteVLAN     StepKind = "delete-vlan"
	StepRestoreAddress StepKind = "restore-address"
)

// Step is one change on one Device. Port is zero for steps that are
// not about a port; Prefix is zero for steps that carry no address.
type Step struct {
	Kind   StepKind          `json:"kind"`
	Device model.DeviceID    `json:"device"`
	VLANID int               `json:"vlan_id,omitempty"`
	Port   model.InterfaceID `json:"port,omitempty"`
	Prefix string            `json:"prefix,omitempty"`
}

// String renders the step as one line of the preview.
func (s Step) String() string {
	switch s.Kind {
	case StepRemoveAddress:
		return fmt.Sprintf("%s: remove address %s from %s", s.Device, s.Prefix, s.Port)
	case StepCreateVLAN:
		return fmt.Sprintf("%s: create VLAN %d", s.Device, s.VLANID)
	case StepAddMember:
		return fmt.Sprintf("%s: add %s untagged to VLAN %d", s.Device, s.Port, s.VLANID)
	case StepAddGateway:
		return fmt.Sprintf("%s: give Vlan%d the gateway %s", s.Device, s.VLANID, s.Prefix)
	case StepRemoveGateway:
		return fmt.Sprintf("%s: remove gateway %s from Vlan%d", s.Device, s.Prefix, s.VLANID)
	case StepRemoveMember:
		return fmt.Sprintf("%s: remove %s from VLAN %d", s.Device, s.Port, s.VLANID)
	case StepDeleteVLAN:
		return fmt.Sprintf("%s: delete VLAN %d", s.Device, s.VLANID)
	case StepRestoreAddress:
		return fmt.Sprintf("%s: put address %s back on %s", s.Device, s.Prefix, s.Port)
	}
	return fmt.Sprintf("%s: %s (unknown step)", s.Device, s.Kind)
}

// Plan is the ordered change list for one Virtual Network.
type Plan struct {
	VN     string         `json:"vn"`
	Device model.DeviceID `json:"device"`
	Steps  []Step         `json:"steps"`
}

// String renders every step, one per line, for the preview.
func (p Plan) String() string {
	out := ""
	for _, s := range p.Steps {
		out += s.String() + "\n"
	}
	return out
}

// takenSubnets is every subnet already in use: the addresses the
// switch holds on the ports we were given, plus every other
// network's gateway.
func takenSubnets(set []model.VirtualNetwork, current map[model.InterfaceID][]string) []string {
	var out []string
	for _, addrs := range current {
		out = append(out, addrs...)
	}
	for _, o := range set {
		if o.Gateway != "" {
			out = append(out, o.Gateway)
		}
	}
	return out
}

func sortedMembers(vn model.VirtualNetwork) []model.InterfaceID {
	m := append([]model.InterfaceID{}, vn.Members...)
	sort.Slice(m, func(i, j int) bool { return m[i].Compare(m[j]) < 0 })
	return m
}

// CreatePlan validates vn, allocates its VLAN ID when it asked for
// one, and returns the stored network (with the ID and the addresses
// the create will take) plus the ordered plan. current holds the
// addresses each port carries today: the steps that remove them are
// the plan's first moves, and they are what delete puts back.
func CreatePlan(vn model.VirtualNetwork, set []model.VirtualNetwork, topo *model.Topology, current map[model.InterfaceID][]string, hosts []model.DeviceID) (model.VirtualNetwork, Plan, error) {
	if err := model.ValidateVirtualNetwork(vn, set, topo, takenSubnets(set, current), hosts); err != nil {
		return vn, Plan{}, err
	}
	vid := vn.VLANID
	if vid == 0 {
		id, err := model.AllocateVLANID(vn.Device, set)
		if err != nil {
			return vn, Plan{}, err
		}
		vid = id
	}
	stored := vn
	stored.VLANID = vid
	stored.Taken = nil
	plan := Plan{VN: vn.Name, Device: vn.Device}
	// The addresses come off first: the switch refuses a VLAN member
	// on a routed port, and a raw write in that state half-applies
	// (m4-vlan-check.md, question 3).
	for _, m := range sortedMembers(vn) {
		addrs := append([]string{}, current[m]...)
		sort.Strings(addrs)
		for _, a := range addrs {
			stored.Taken = append(stored.Taken, model.InterfaceAddress{Iface: m, Prefix: a})
			plan.Steps = append(plan.Steps, Step{Kind: StepRemoveAddress, Device: vn.Device, VLANID: vid, Port: m, Prefix: a})
		}
	}
	plan.Steps = append(plan.Steps, Step{Kind: StepCreateVLAN, Device: vn.Device, VLANID: vid})
	for _, m := range sortedMembers(vn) {
		plan.Steps = append(plan.Steps, Step{Kind: StepAddMember, Device: vn.Device, VLANID: vid, Port: m})
	}
	if vn.Gateway != "" {
		plan.Steps = append(plan.Steps, Step{Kind: StepAddGateway, Device: vn.Device, VLANID: vid, Prefix: vn.Gateway})
	}
	return stored, plan, nil
}

// DeletePlan is the reverse: the gateway off, the members out, the
// VLAN gone, and the addresses the create took put back — the
// network's own record of what the ports held (model.VirtualNetwork's
// Taken), because nothing else knows it.
func DeletePlan(vn model.VirtualNetwork) Plan {
	plan := Plan{VN: vn.Name, Device: vn.Device}
	if vn.Gateway != "" {
		plan.Steps = append(plan.Steps, Step{Kind: StepRemoveGateway, Device: vn.Device, VLANID: vn.VLANID, Prefix: vn.Gateway})
	}
	for _, m := range sortedMembers(vn) {
		plan.Steps = append(plan.Steps, Step{Kind: StepRemoveMember, Device: vn.Device, VLANID: vn.VLANID, Port: m})
	}
	plan.Steps = append(plan.Steps, Step{Kind: StepDeleteVLAN, Device: vn.Device, VLANID: vn.VLANID})
	for _, t := range vn.Taken {
		plan.Steps = append(plan.Steps, Step{Kind: StepRestoreAddress, Device: vn.Device, VLANID: vn.VLANID, Port: t.Iface, Prefix: t.Prefix})
	}
	return plan
}
