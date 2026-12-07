package sonic_test

// The write path against the live lab (issue #46's integration
// test): apply a Virtual Network plan to leaf1's host-facing ports,
// check the CONFIG_DB keys the lab check proved (doc/poc-notes/
// m4-vlan-check.md and its addendum), wait for the switch's running
// config to take the members up, then delete it and check the
// addresses came back. Skipped unless the lab is up (make lab-test
// sets the environment). The cleanup restores the lab even if an
// assertion fails midway; the delete is idempotent, so running it
// twice is harmless.

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/labtest"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/redis"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

func TestLabApplyVirtualNetwork(t *testing.T) {
	lab := labtest.Lab(t)
	var cfg sonic.Config
	for _, c := range labtest.Switches(t) {
		if c.Device == "leaf1" {
			cfg = c
		}
	}
	if cfg.Device == "" {
		t.Fatal("leaf1 is not in the lab's switches")
	}
	dev, ok := lab.Topology.Device("leaf1")
	if !ok {
		t.Fatal("leaf1 is not in topology.yml")
	}
	hostSet := map[model.DeviceID]bool{}
	for _, h := range lab.Hosts {
		hostSet[h] = true
	}
	var members []model.InterfaceID
	for _, name := range dev.Interfaces {
		i := model.InterfaceID{Device: "leaf1", Name: name}
		// Host-facing: no Link at all, or a Link to a Host.
		peer, linked := lab.Topology.Peer(i)
		if !linked || hostSet[peer.Device] {
			members = append(members, i)
		}
	}
	if len(members) == 0 {
		t.Fatal("leaf1 has no host-facing port in topology.yml")
	}

	d := newDriver(t, cfg)
	rc := redis.New(cfg.Addr)
	t.Cleanup(func() { _ = rc.Close() })
	ctx := context.Background()

	// The addresses the ports hold today, read from CONFIG_DB so the
	// test does not hard-code the lab's addressing. The keys carry no
	// device: one Redis is one switch.
	current := map[model.InterfaceID][]string{}
	for _, m := range members {
		replies, err := rc.Do(ctx, 4, []string{"KEYS", "INTERFACE|" + m.Name + "|*"})
		if err != nil {
			t.Fatal(err)
		}
		if arr, ok := replies[0].([]any); ok {
			for _, k := range arr {
				if s, ok := k.(string); ok {
					current[m] = append(current[m], s[len("INTERFACE|"+m.Name+"|"):])
				}
			}
		}
	}

	vn := model.VirtualNetwork{
		Name:    "labcheck",
		Device:  "leaf1",
		VLANID:  100,
		Members: members,
		Gateway: "10.1.100.1/24",
	}
	stored, plan, err := vnet.CreatePlan(vn, nil, lab.Topology, current, lab.Hosts)
	if err != nil {
		t.Fatal(err)
	}
	results, err := d.Apply(ctx, plan.Steps)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.OK || r.Err != nil {
			t.Fatalf("create step %s: ok=%v err=%v", r.Step.Kind, r.OK, r.Err)
		}
	}
	// The cleanup puts the lab back, whatever happens next.
	t.Cleanup(func() {
		if _, err := d.Apply(context.Background(), vnet.DeletePlan(stored).Steps); err != nil {
			t.Errorf("cleanup delete: %v", err)
		}
	})

	// The CONFIG_DB holds the keys the lab check proved — the VLAN,
	// the bare gateway key that configures the address, the prefixed
	// gateway key, and each member untagged.
	for _, key := range []string{
		"VLAN|Vlan100",
		"VLAN_INTERFACE|Vlan100",
		"VLAN_INTERFACE|Vlan100|10.1.100.1/24",
	} {
		if !exists(t, rc, key) {
			t.Errorf("CONFIG_DB is missing %s", key)
		}
	}
	for _, m := range members {
		key := "VLAN_MEMBER|Vlan100|" + m.Name
		if !exists(t, rc, key) {
			t.Errorf("CONFIG_DB is missing %s", key)
			continue
		}
		replies, err := rc.Do(ctx, 4, []string{"HGET", key, "tagging_mode"})
		if err != nil {
			t.Fatal(err)
		}
		if len(replies) == 0 || replies[0] != "untagged" {
			t.Errorf("%s tagging_mode = %v, want untagged", key, replies[0])
		}
	}
	// The member ports' addresses are gone, and with them the bare
	// router-interface keys: either would keep the ports routed.
	for _, m := range members {
		replies, err := rc.Do(ctx, 4, []string{"KEYS", "INTERFACE|" + m.Name + "|*"})
		if err != nil {
			t.Fatal(err)
		}
		if arr, ok := replies[0].([]any); ok && len(arr) > 0 {
			t.Errorf("%s still carries %v after the create", m, arr)
		}
		if exists(t, rc, "INTERFACE|"+m.Name) {
			t.Errorf("%s still has the bare INTERFACE key after the create", m)
		}
	}

	// The running config takes the members up: vlanmgrd propagates
	// them and orchagent creates the bridge ports. Poll until every
	// member is in APPL_DB.
	deadline := time.Now().Add(20 * time.Second)
	var ob vnet.Observed
	for {
		ob, err = d.VirtualNetworkState(ctx, 100)
		if err != nil {
			t.Fatal(err)
		}
		all := len(ob.Propagated) == len(members)
		for _, m := range members {
			if !slices.Contains(ob.Propagated, m) {
				all = false
			}
		}
		if all {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("members not propagated after 20 s: %+v", ob)
		}
		time.Sleep(500 * time.Millisecond)
	}

	// Let the kernel bridge settle before deleting: a member deleted
	// before the bridge shows it throws in the image's vlanmgrd and
	// jams member handling until it restarts (m4-vlan-check.md, the
	// addendum). The driver's one-second pacing keeps the create
	// clean; this is the extra safety on the delete side.
	time.Sleep(3 * time.Second)

	// Delete: the reverse plan lands, and the addresses — with the
	// bare keys — come back.
	results, err = d.Apply(ctx, vnet.DeletePlan(stored).Steps)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.OK || r.Err != nil {
			t.Fatalf("delete step %s: ok=%v err=%v", r.Step.Kind, r.OK, r.Err)
		}
	}
	for _, key := range []string{
		"VLAN|Vlan100",
		"VLAN_INTERFACE|Vlan100",
		"VLAN_INTERFACE|Vlan100|10.1.100.1/24",
	} {
		if exists(t, rc, key) {
			t.Errorf("CONFIG_DB still holds %s after the delete", key)
		}
	}
	for _, m := range members {
		if exists(t, rc, "VLAN_MEMBER|Vlan100|"+m.Name) {
			t.Errorf("CONFIG_DB still holds the member %s after the delete", m)
		}
		replies, err := rc.Do(ctx, 4, []string{"KEYS", "INTERFACE|" + m.Name + "|*"})
		if err != nil {
			t.Fatal(err)
		}
		arr, _ := replies[0].([]any)
		if len(arr) == 0 {
			t.Errorf("%s has no address back after the delete", m)
		}
		if !exists(t, rc, "INTERFACE|"+m.Name) {
			t.Errorf("%s has no bare INTERFACE key back after the delete", m)
		}
	}

	// The deletion propagates: the APPL_DB member rows go with the
	// CONFIG_DB keys, and the kernel bridge follows.
	for _, m := range members {
		deadline = time.Now().Add(10 * time.Second)
		for {
			replies, err := rc.Do(ctx, 0, []string{"EXISTS", "VLAN_MEMBER_TABLE:Vlan100:" + m.Name})
			if err != nil {
				t.Fatal(err)
			}
			n, _ := replies[0].(int64)
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("%s is still in APPL_DB after the delete — the image's vlanmgrd may have jammed (m4-vlan-check.md, the addendum)", m)
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
}

// exists reports whether a CONFIG_DB key is there.
func exists(t *testing.T, rc *redis.Client, key string) bool {
	t.Helper()
	replies, err := rc.Do(context.Background(), 4, []string{"EXISTS", key})
	if err != nil {
		t.Fatal(err)
	}
	n, ok := replies[0].(int64)
	return ok && n == 1
}
