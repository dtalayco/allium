package sonic_test

// The write path against the live lab (issue #46's integration
// test): apply a Virtual Network plan to leaf1's host-facing ports,
// read the CONFIG_DB back, then delete it and read the addresses
// back. Skipped unless the lab is up (make lab-test sets the
// environment). The cleanup restores the lab even if an assertion
// fails midway.

import (
	"context"
	"testing"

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
	// test does not hard-code the lab's addressing.
	current := map[model.InterfaceID][]string{}
	for _, m := range members {
		replies, err := rc.Do(ctx, 4, []string{"KEYS", "INTERFACE|" + m.String() + "|*"})
		if err != nil {
			t.Fatal(err)
		}
		if arr, ok := replies[0].([]any); ok {
			for _, k := range arr {
				if s, ok := k.(string); ok {
					prefix := s[len("INTERFACE|"+m.String()+"|"):]
					current[m] = append(current[m], prefix)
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

	// Read the CONFIG_DB back: the VLAN, the members, the gateway.
	for _, key := range []string{
		"VLAN|Vlan100",
		"VLAN_INTERFACE|Vlan100|10.1.100.1/24",
	} {
		replies, err := rc.Do(ctx, 4, []string{"EXISTS", key})
		if err != nil {
			t.Fatal(err)
		}
		if n, ok := replies[0].(int64); !ok || n != 1 {
			t.Errorf("CONFIG_DB is missing %s", key)
		}
	}
	for _, m := range members {
		key := "VLAN_MEMBER|Vlan100|" + m.String()
		replies, err := rc.Do(ctx, 4, []string{"EXISTS", key})
		if err != nil {
			t.Fatal(err)
		}
		if n, ok := replies[0].(int64); !ok || n != 1 {
			t.Errorf("CONFIG_DB is missing %s", key)
		}
	}
	// And the member ports' addresses are gone.
	for _, m := range members {
		replies, err := rc.Do(ctx, 4, []string{"KEYS", "INTERFACE|" + m.String() + "|*"})
		if err != nil {
			t.Fatal(err)
		}
		if arr, ok := replies[0].([]any); ok && len(arr) > 0 {
			t.Errorf("%s still carries %v after the create", m, arr)
		}
	}
}
