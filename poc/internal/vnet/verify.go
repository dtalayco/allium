package vnet

// Verification and drift (issue #47): after applying, and on every
// poll, compare each Virtual Network's Intended State with what the
// switch reports, and say which of the five statuses it is in — with
// the differences. M4 reports drift; it does not repair it.

import (
	"fmt"
	"slices"

	"github.com/dtalayco/allium/poc/internal/model"
)

// Observed is what a Device reports about one VLAN: the CONFIG_DB
// keys it holds and the members its running config (APPL_DB) has
// taken up. Propagated is the switch saying it accepted the member,
// not merely that a key sits in the config.
type Observed struct {
	VLANExists bool
	Members    []model.InterfaceID // untagged members per CONFIG_DB
	Gateway    string              // "" when the VLAN holds no gateway
	Propagated []model.InterfaceID // members the running config holds
}

// Status is where a Virtual Network stands.
type Status string

const (
	// StatusPending: never applied; the switch holds nothing.
	StatusPending Status = "pending"
	// StatusApplied: the switch holds exactly the intent, and the
	// running config has taken every member up.
	StatusApplied Status = "applied"
	// StatusPartiallyApplied: the last apply stopped partway and the
	// switch holds exactly the prefix of the plan that landed.
	StatusPartiallyApplied Status = "partially-applied"
	// StatusDrifted: the last apply landed whole, but the switch now
	// differs from the intent — someone changed it by hand.
	StatusDrifted Status = "drifted"
	// StatusFailed: the last apply failed and the switch is in
	// neither the whole nor the prefix state.
	StatusFailed Status = "failed"
)

// Diff is one way the observed state differs from the intent. The
// tags pin the wire shape the API documents (poc/docs/api.md):
// lowercase kind and detail; Go would otherwise capitalize them.
type Diff struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

// Verify reads the intent against what the switch reports, given the
// last apply's results (nil when the network was never applied). The
// statuses: pending (nothing applied, nothing held), applied (whole
// match), drifted (whole apply landed, then changed by hand),
// partially-applied (a stopped apply whose prefix is what the switch
// holds), failed (a stopped apply whose leftover is neither the whole
// nor the prefix).
func Verify(vn model.VirtualNetwork, observed Observed, last []StepResult) (Status, []Diff) {
	wantMembers := sortIface(vn.Members)
	haveMembers := sortIface(observed.Members)
	full := observed.VLANExists &&
		slices.Equal(haveMembers, wantMembers) &&
		observed.Gateway == vn.Gateway &&
		slices.Equal(sortIface(observed.Propagated), wantMembers)

	if len(last) == 0 {
		if !observed.VLANExists && len(observed.Members) == 0 && observed.Gateway == "" {
			return StatusPending, nil
		}
		if full {
			return StatusApplied, nil
		}
		return StatusDrifted, diffs(vn, observed)
	}

	failed := -1
	for i, r := range last {
		if !r.OK {
			failed = i
			break
		}
	}
	if failed < 0 {
		if full {
			return StatusApplied, nil
		}
		return StatusDrifted, diffs(vn, observed)
	}
	// The apply stopped at `failed`: the prefix's VLAN-side effects
	// are what the switch should hold.
	prefixVLAN := false
	prefixMembers := []model.InterfaceID{}
	prefixGateway := ""
	for _, r := range last[:failed] {
		switch r.Step.Kind {
		case StepCreateVLAN:
			prefixVLAN = true
		case StepAddMember:
			prefixMembers = append(prefixMembers, r.Step.Port)
		case StepAddGateway:
			prefixGateway = r.Step.Prefix
		}
	}
	prefix := observed.VLANExists == prefixVLAN &&
		slices.Equal(sortIface(observed.Members), sortIface(prefixMembers)) &&
		observed.Gateway == prefixGateway
	if prefix {
		return StatusPartiallyApplied, diffs(vn, observed)
	}
	return StatusFailed, diffs(vn, observed)
}

// diffs lists every way the observed state differs from the intent.
func diffs(vn model.VirtualNetwork, observed Observed) []Diff {
	var out []Diff
	if !observed.VLANExists {
		out = append(out, Diff{Kind: "vlan", Detail: fmt.Sprintf("VLAN %d is missing", vn.VLANID)})
	}
	for _, m := range vn.Members {
		if !slices.Contains(observed.Members, m) {
			out = append(out, Diff{Kind: "member", Detail: fmt.Sprintf("member %s is missing", m)})
		}
		if !slices.Contains(observed.Propagated, m) {
			out = append(out, Diff{Kind: "propagation", Detail: fmt.Sprintf("member %s is not in the running config", m)})
		}
	}
	for _, m := range observed.Members {
		if !slices.Contains(vn.Members, m) {
			out = append(out, Diff{Kind: "member", Detail: fmt.Sprintf("member %s is not in the intent", m)})
		}
	}
	if vn.Gateway != observed.Gateway {
		out = append(out, Diff{Kind: "gateway", Detail: fmt.Sprintf("gateway is %q, the intent says %q", observed.Gateway, vn.Gateway)})
	}
	return out
}

// sortIface orders Interfaces the way the Driver contract does.
func sortIface(is []model.InterfaceID) []model.InterfaceID {
	return slices.SortedFunc(slices.Values(is), model.InterfaceID.Compare)
}
