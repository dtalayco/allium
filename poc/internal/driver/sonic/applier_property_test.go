package sonic_test

// The write path's side of the one thing that must not break
// (stage 5): the applier writes exactly the planned steps, in the
// planned order, and on the first failure stops and reports which
// steps landed — no write the plan does not contain, no silent
// success, and the reported state equals what the switch actually
// holds. These checks run the project's own sonic Driver against the
// in-memory Redis double (internal/redis/redistest), so the real
// write path is the code under test, and failure is injected the way
// a stuck switch injects it: a Redis command that answers with an
// error. The plan package's side of the same contract lives in
// internal/vnet/plan_property_test.go.

import (
	"context"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/redis"
	"github.com/dtalayco/allium/poc/internal/redis/redistest"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// propPorts are leaf1's host-facing ports in the property model, and
// propCurrent is the addressing they hold today, as CONFIG_DB holds
// it: the bare router key plus one hash per prefix.
var (
	propPorts = []model.InterfaceID{
		{Device: "leaf1", Name: "Ethernet8"},
		{Device: "leaf1", Name: "Ethernet12"},
	}
	propCurrent = map[model.InterfaceID][]string{
		{Device: "leaf1", Name: "Ethernet8"}:  {"10.1.1.1/24", "fd00:0:1:1::1/64"},
		{Device: "leaf1", Name: "Ethernet12"}: {"10.1.2.1/24", "fd00:0:1:2::1/64"},
	}
)

// propSeed starts the double holding the lab addressing for the two
// ports: db 4 (CONFIG_DB) with the bare key and the prefixed keys.
func propSeed(t *testing.T) *redistest.Server {
	t.Helper()
	cfg := map[string]map[string]string{}
	for _, p := range propPorts {
		cfg["INTERFACE|"+p.Name] = map[string]string{"NULL": "NULL"}
		for _, a := range propCurrent[p] {
			cfg["INTERFACE|"+p.Name+"|"+a] = map[string]string{"NULL": "NULL"}
		}
	}
	s, err := redistest.Start(redistest.Data{4: cfg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// propClient is the redis client the checks read the double back
// with — the same client shape the driver uses.
func propClient(t *testing.T, s *redistest.Server) *redis.Client {
	t.Helper()
	rc := redis.New(s.Addr())
	t.Cleanup(func() { _ = rc.Close() })
	return rc
}

// propKeys lists the CONFIG_DB keys the double holds, sorted: the
// checks compare whole key sets, never singles.
func propKeys(t *testing.T, rc *redis.Client) []string {
	t.Helper()
	ctx := context.Background()
	out := []string{}
	for _, pattern := range []string{"INTERFACE|*", "VLAN*"} {
		replies, err := rc.Do(ctx, 4, []string{"KEYS", pattern})
		if err != nil {
			t.Fatal(err)
		}
		arr, _ := replies[0].([]any)
		for _, k := range arr {
			str, _ := k.(string)
			out = append(out, str)
		}
	}
	sort.Strings(out)
	return out
}

// propPlan is the create plan the property model applies.
func propPlan(t *testing.T, members []model.InterfaceID, gw string) (model.VirtualNetwork, vnet.Plan) {
	t.Helper()
	topo := model.NewTopology()
	if err := topo.AddDevice("leaf1"); err != nil {
		t.Fatal(err)
	}
	for _, p := range propPorts {
		if err := topo.AddInterface(p); err != nil {
			t.Fatal(err)
		}
	}
	vn := model.VirtualNetwork{
		Name: "prop", Device: "leaf1", VLANID: 0,
		Members: members, Gateway: gw,
	}
	stored, plan, err := vnet.CreatePlan(vn, nil, topo, propCurrent, []model.DeviceID{"host1", "host2"})
	if err != nil {
		t.Fatal(err)
	}
	return stored, plan
}

func propDriver(t *testing.T, s *redistest.Server) *sonic.Driver {
	t.Helper()
	return newDriver(t, sonic.Config{Device: "leaf1", Addr: s.Addr()})
}

func propExists(t *testing.T, rc *redis.Client, key string) bool {
	t.Helper()
	replies, err := rc.Do(context.Background(), 4, []string{"EXISTS", key})
	if err != nil {
		t.Fatal(err)
	}
	n, _ := replies[0].(int64)
	return n == 1
}

// TestPropertySystemTransition: how the state may change. A whole
// apply lands every step; a failure at the first step leaves the
// ports addressed and no VLAN; a failure at the VLAN step leaves the
// prefix landed and no VLAN. In every case the reported results are
// the plan's prefix plus the failed step, never more.
func TestPropertySystemTransition(t *testing.T) {
	ctx := context.Background()
	stored, plan := propPlan(t, propPorts, "")
	cases := []struct {
		name     string
		failCmd  string
		wantLen  int
		wantFail bool
	}{
		{"whole apply", "", len(plan.Steps), false},
		{"first step fails", "DEL", 1, true},
		{"the VLAN step fails", "HSET", 5, true},
	}
	for _, c := range cases {
		s := propSeed(t)
		if c.failCmd != "" {
			s.FailCommand(c.failCmd)
		}
		d := propDriver(t, s)
		rc := propClient(t, s)
		results, _ := d.Apply(ctx, plan.Steps)
		// A stopped apply reports its failure in the results, not in
		// the error: the last result is the failed step, the ones
		// before it applied.
		if len(results) != c.wantLen {
			t.Errorf("%s: %d results, want %d", c.name, len(results), c.wantLen)
			continue
		}
		if c.wantFail {
			last := results[len(results)-1]
			if last.OK || last.Err == nil {
				t.Errorf("%s: last result %+v is not the failed step", c.name, last)
			}
			for _, r := range results[:len(results)-1] {
				if !r.OK {
					t.Errorf("%s: step %q failed before the injected one", c.name, r.Step.Kind)
				}
			}
		} else {
			for _, r := range results {
				if !r.OK {
					t.Errorf("%s: step %q failed: %v", c.name, r.Step.Kind, r.Err)
				}
			}
		}
		switch c.failCmd {
		case "":
			vid := strconv.Itoa(stored.VLANID)
			for _, p := range propPorts {
				if !propExists(t, rc, "VLAN|Vlan"+vid) {
					t.Errorf("%s: VLAN key missing", c.name)
				}
				if !propExists(t, rc, "VLAN_MEMBER|Vlan"+vid+"|"+p.Name) {
					t.Errorf("%s: member key missing", c.name)
				}
			}
		case "DEL":
			// The first remove-address failed: the ports keep addressing.
			if got := propKeys(t, rc); len(got) != 6 {
				t.Errorf("%s: %d keys after a failed first step, want 6: %v", c.name, len(got), got)
			}
		case "HSET":
			// The prefix landed: the members' addresses are gone and no
			// VLAN key stands.
			for _, k := range propKeys(t, rc) {
				if len(k) > 9 && k[:9] == "INTERFACE|" {
					t.Errorf("%s: %s still held after the prefix landed", c.name, k)
				}
				if len(k) >= 4 && k[:4] == "VLAN" {
					t.Errorf("%s: %s stands after the VLAN step failed", c.name, k)
				}
			}
		}
	}
}

// TestPropertySystemPostcondition: what is true after a step. After
// a whole create the switch holds exactly the VLAN, the bare and the
// prefixed gateway keys and each member untagged, and the members'
// INTERFACE keys are gone; after the delete apply the key set is the
// baseline again, addresses and bare keys included.
func TestPropertySystemPostcondition(t *testing.T) {
	ctx := context.Background()
	s := propSeed(t)
	d := propDriver(t, s)
	rc := propClient(t, s)
	stored, plan := propPlan(t, propPorts, "10.1.100.1/24")
	if _, err := d.Apply(ctx, plan.Steps); err != nil {
		t.Fatal(err)
	}
	vid := strconv.Itoa(stored.VLANID)
	want := []string{
		"VLAN|Vlan" + vid,
		"VLAN_INTERFACE|Vlan" + vid,
		"VLAN_INTERFACE|Vlan" + vid + "|10.1.100.1/24",
		"VLAN_MEMBER|Vlan" + vid + "|Ethernet12",
		"VLAN_MEMBER|Vlan" + vid + "|Ethernet8",
	}
	sort.Strings(want)
	got := propKeys(t, rc)
	if len(got) != len(want) {
		t.Fatalf("after the create: %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("after the create: %v, want %v", got, want)
		}
	}
	for _, p := range propPorts {
		replies, err := rc.Do(ctx, 4, []string{"HGET", "VLAN_MEMBER|Vlan" + vid + "|" + p.Name, "tagging_mode"})
		if err != nil {
			t.Fatal(err)
		}
		if len(replies) == 0 || replies[0] != "untagged" {
			t.Errorf("member %s tagging_mode = %v, want untagged", p, replies[0])
		}
	}
	// The delete puts the lab back, key for key.
	del := vnet.DeletePlan(stored)
	if _, err := d.Apply(ctx, del.Steps); err != nil {
		t.Fatal(err)
	}
	baseline := []string{}
	for _, p := range propPorts {
		baseline = append(baseline, "INTERFACE|"+p.Name)
		for _, a := range propCurrent[p] {
			baseline = append(baseline, "INTERFACE|"+p.Name+"|"+a)
		}
	}
	sort.Strings(baseline)
	if got := propKeys(t, rc); !sameKeys(got, baseline) {
		t.Errorf("after the delete: %v, want the baseline %v", got, baseline)
	}
}

func sameKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestPropertySystemInvariant: what always holds. Across the
// enumerated runs — one or two members, gateway present or absent —
// the reported results keep the plan's order, the CONFIG_DB key set
// after the apply equals the baseline plus exactly the keys the
// plan's steps name, and a port that is not a member keeps its keys.
func TestPropertySystemInvariant(t *testing.T) {
	ctx := context.Background()
	for _, members := range [][]model.InterfaceID{
		propPorts[:1],
		propPorts,
	} {
		for _, gw := range []string{"", "10.1.100.1/24"} {
			name := "members" + strconv.Itoa(len(members)) + " gw" + gw
			s := propSeed(t)
			d := propDriver(t, s)
			rc := propClient(t, s)
			stored, plan := propPlan(t, members, gw)
			results, err := d.Apply(ctx, plan.Steps)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			// The results keep the plan's order, step for step.
			if len(results) != len(plan.Steps) {
				t.Fatalf("%s: %d results, want %d", name, len(results), len(plan.Steps))
			}
			for i, r := range results {
				if r.Step.Kind != plan.Steps[i].Kind || r.Step.Port != plan.Steps[i].Port {
					t.Errorf("%s: result %d is %q %v, want %q %v", name, i, r.Step.Kind, r.Step.Port, plan.Steps[i].Kind, plan.Steps[i].Port)
				}
			}
			// The key set equals baseline plus the implied keys, minus
			// the implied keys: nothing the plan does not name.
			want := impliedKeys(plan, stored)
			if got := propKeys(t, rc); !sameKeys(got, want) {
				t.Errorf("%s: keys after the apply %v, want %v", name, got, want)
			}
			// A port that is not a member keeps its keys.
			for _, p := range propPorts {
				if inProps(members, p) {
					continue
				}
				for _, a := range propCurrent[p] {
					if !propExists(t, rc, "INTERFACE|"+p.Name+"|"+a) {
						t.Errorf("%s: non-member %s lost %s", name, p, a)
					}
				}
				if !propExists(t, rc, "INTERFACE|"+p.Name) {
					t.Errorf("%s: non-member %s lost its bare key", name, p)
				}
			}
		}
	}
}

// impliedKeys is the CONFIG_DB key set the plan's steps imply over
// the baseline: the members' INTERFACE keys off (a member port leaves
// with its addresses and its bare key), the VLAN, the members
// untagged, the gateway's two keys.
func impliedKeys(plan vnet.Plan, stored model.VirtualNetwork) []string {
	added := []string{}
	vid := strconv.Itoa(stored.VLANID)
	member := map[string]bool{}
	for _, s := range plan.Steps {
		switch s.Kind {
		case vnet.StepCreateVLAN:
			added = append(added, "VLAN|Vlan"+vid)
		case vnet.StepAddMember:
			member[s.Port.Name] = true
			added = append(added, "VLAN_MEMBER|Vlan"+vid+"|"+s.Port.Name)
		case vnet.StepAddGateway:
			added = append(added, "VLAN_INTERFACE|Vlan"+vid, "VLAN_INTERFACE|Vlan"+vid+"|"+s.Prefix)
		default:
			// The removals name keys the baseline holds; the member
			// exclusion below is what takes them off.
		}
	}
	base := []string{}
	for _, p := range propPorts {
		if member[p.Name] {
			continue
		}
		base = append(base, "INTERFACE|"+p.Name)
		for _, a := range propCurrent[p] {
			base = append(base, "INTERFACE|"+p.Name+"|"+a)
		}
	}
	base = append(base, added...)
	sort.Strings(base)
	return base
}

func inProps(list []model.InterfaceID, id model.InterfaceID) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

// TestPropertySystemLiveness: every planned step gets a result, in
// the plan's order: a whole apply yields one result per step, and a
// failure injected at the step whose command is failing yields
// exactly that prefix of results, the last one the failed step.
func TestPropertySystemLiveness(t *testing.T) {
	ctx := context.Background()
	_, plan := propPlan(t, propPorts, "")
	cases := []struct {
		failCmd string
		wantLen int
	}{
		{"", len(plan.Steps)},
		{"DEL", 1},
		{"HSET", 5},
	}
	for _, c := range cases {
		s := propSeed(t)
		if c.failCmd != "" {
			s.FailCommand(c.failCmd)
		}
		d := propDriver(t, s)
		results, _ := d.Apply(ctx, plan.Steps)
		if len(results) != c.wantLen {
			t.Errorf("failCmd %q: %d results, want %d", c.failCmd, len(results), c.wantLen)
			continue
		}
		for i, r := range results {
			if r.Step.Kind != plan.Steps[i].Kind {
				t.Errorf("failCmd %q: result %d is %q, want %q", c.failCmd, i, r.Step.Kind, plan.Steps[i].Kind)
			}
		}
	}
	// A cancel mid-plan (review round 1, F1 — the operator closes the
	// tab during the paced apply): the steps that landed are the
	// results and the next step is the failed one, with no top-level
	// error. The record says exactly where the writes stopped, and no
	// landed step goes unreported.
	{
		s := propSeed(t)
		d := propDriver(t, s)
		cctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(50 * time.Millisecond); cancel() }()
		results, err := d.Apply(cctx, plan.Steps)
		cancel()
		if err != nil {
			t.Errorf("a cancelled apply reported a top-level error %v, want the stop in the results", err)
		}
		if len(results) != 2 {
			t.Fatalf("a cancelled apply returned %d results, want the landed step plus the failed one", len(results))
		}
		if !results[0].OK {
			t.Errorf("result 0 %+v failed before the cancel", results[0])
		}
		if results[1].OK || results[1].Err == nil {
			t.Errorf("result 1 %+v is not the failed step", results[1])
		}
		if results[1].Step.Kind != plan.Steps[1].Kind {
			t.Errorf("result 1 is %q, want the plan's step 1 %q", results[1].Step.Kind, plan.Steps[1].Kind)
		}
	}
}

// TestPropertySystemSystem: the whole chain in the product's order —
// create, apply, the switch propagates, verification says applied
// with no differences; then the delete plan, and the lab is the lab
// again, key for key, with no VLAN left in either database.
func TestPropertySystemSystem(t *testing.T) {
	ctx := context.Background()
	s := propSeed(t)
	d := propDriver(t, s)
	rc := propClient(t, s)
	stored, plan := propPlan(t, propPorts, "10.1.100.1/24")
	results, err := d.Apply(ctx, plan.Steps)
	if err != nil {
		t.Fatal(err)
	}
	// The switch's running config takes the members up: the double
	// stands in for vlanmgrd and orchagent with APPL_DB rows.
	vid := strconv.Itoa(stored.VLANID)
	s.SetHash(0, "VLAN_TABLE:Vlan"+vid, map[string]string{"vlanid": vid})
	for _, p := range propPorts {
		s.SetHash(0, "VLAN_MEMBER_TABLE:Vlan"+vid+":"+p.Name, map[string]string{"tagging_mode": "untagged"})
	}
	ob, err := d.VirtualNetworkState(ctx, stored.VLANID)
	if err != nil {
		t.Fatal(err)
	}
	st, diffs := vnet.Verify(stored, ob, results)
	if st != vnet.StatusApplied {
		t.Errorf("status %q after a whole apply, want applied: %+v", st, diffs)
	}
	if len(diffs) != 0 {
		t.Errorf("applied with %d differences: %+v", len(diffs), diffs)
	}
	// The delete: the lab is the lab again.
	del := vnet.DeletePlan(stored)
	if _, err := d.Apply(ctx, del.Steps); err != nil {
		t.Fatal(err)
	}
	baseline := []string{}
	for _, p := range propPorts {
		baseline = append(baseline, "INTERFACE|"+p.Name)
		for _, a := range propCurrent[p] {
			baseline = append(baseline, "INTERFACE|"+p.Name+"|"+a)
		}
	}
	sort.Strings(baseline)
	if got := propKeys(t, rc); !sameKeys(got, baseline) {
		t.Errorf("after the delete: %v, want the baseline %v", got, baseline)
	}
	ob2, err := d.VirtualNetworkState(ctx, stored.VLANID)
	if err != nil {
		t.Fatal(err)
	}
	if ob2.VLANExists {
		t.Error("the VLAN still exists in CONFIG_DB after the delete")
	}
}
