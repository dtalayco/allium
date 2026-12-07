package sonic

// The write path (issue #46): Apply writes one Virtual Network plan's
// steps to the switch's CONFIG_DB, in order, and reports one result
// per step attempted. It stops at the first failure; M4 does not roll
// back. The keys and shapes are the ones the lab check proved
// (doc/poc-notes/m4-vlan-check.md, question 3 and its addendum):
// they carry no device — one Redis is one switch — and the bare keys
// the CLI maintained matter:
//
//   - INTERFACE|<port> (bare) makes the port a router port even with
//     no address on it, so a member written while it stands
//     half-applies: the guard on add-member refuses, and
//     remove-address deletes the bare key with the port's last
//     address, the CLI's end state.
//   - VLAN_INTERFACE|Vlan<vid> (bare) is what configures the gateway:
//     the prefixed key alone never lands. add-gateway writes both,
//     remove-gateway deletes both.
//
// And never "config vlan del": that command crashes in this image
// after deleting the key (m4-vlan-check.md, question 4).

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// stepInterval is the pause between two plan steps. The image's
// vlanmgrd loses member events that arrive in the same breath as the
// VLAN's own — the member handler runs before the VLAN is registered
// and skips it silently — and a delete of state that never landed
// throws and jams member handling until vlanmgrd restarts
// (doc/poc-notes/m4-vlan-check.md, the addendum). A second apart,
// the whole lifecycle is clean; proven on leaf1 both ways.
const stepInterval = time.Second

func vlanKey(vid int) string { return "VLAN|Vlan" + strconv.Itoa(vid) }
func memberKey(vid int, port model.InterfaceID) string {
	return "VLAN_MEMBER|Vlan" + strconv.Itoa(vid) + "|" + port.Name
}
func gatewayKey(vid int, prefix string) string {
	return "VLAN_INTERFACE|Vlan" + strconv.Itoa(vid) + "|" + prefix
}
func gatewayBareKey(vid int) string { return "VLAN_INTERFACE|Vlan" + strconv.Itoa(vid) }
func addressKey(port model.InterfaceID, prefix string) string {
	return "INTERFACE|" + port.Name + "|" + prefix
}

// portKey is the bare INTERFACE key: the port's router-interface
// entry, with no address in it.
func portKey(port model.InterfaceID) string { return "INTERFACE|" + port.Name }

// Apply writes the steps in order, stopping at the first failure.
func (d *Driver) Apply(ctx context.Context, steps []vnet.Step) ([]vnet.StepResult, error) {
	const op = "apply"
	// The apply is paced (stepInterval), so its budget is the
	// per-call timeout plus a second per step.
	callCtx, cancel, err := d.beginTimeout(ctx, op, d.timeout+time.Duration(len(steps))*stepInterval)
	if err != nil {
		return nil, err
	}
	defer cancel()
	// One round trip before the first write: an unreachable switch is
	// reported the way every other method reports it, even for a plan
	// with no steps.
	if _, err := d.client.Do(callCtx, d.dbs.Config, []string{"PING"}); err != nil {
		return nil, d.fail(ctx, callCtx, op, err)
	}
	var out []vnet.StepResult
	for i, s := range steps {
		if s.Device != d.id {
			out = append(out, vnet.StepResult{Step: s, Err: fmt.Errorf("sonic device %s: the step is for %s", d.id, s.Device)})
			break
		}
		if err := d.applyStep(callCtx, s); err != nil {
			out = append(out, vnet.StepResult{Step: s, Err: fmt.Errorf("sonic device %s: %s: %w", d.id, s.Kind, err)})
			break
		}
		out = append(out, vnet.StepResult{Step: s, OK: true})
		// Pace the writes (stepInterval): the switch's VLAN handling
		// drops events that arrive too close together.
		if i < len(steps)-1 {
			select {
			case <-callCtx.Done():
				return out, callCtx.Err()
			case <-time.After(stepInterval):
			}
		}
	}
	return out, nil
}

func (d *Driver) applyStep(ctx context.Context, s vnet.Step) error {
	db := d.dbs.Config
	switch s.Kind {
	case vnet.StepRemoveAddress:
		if _, err := d.client.Do(ctx, db, []string{"DEL", addressKey(s.Port, s.Prefix)}); err != nil {
			return err
		}
		// The bare INTERFACE key makes the port a router port even
		// with no address on it (the addendum): when this was the
		// port's last address, the bare key goes too — the CLI's end
		// state.
		replies, err := d.client.Do(ctx, db, []string{"KEYS", "INTERFACE|" + s.Port.Name + "|*"})
		if err != nil {
			return err
		}
		if keysNonEmpty(replies) {
			return nil
		}
		_, err = d.client.Do(ctx, db, []string{"DEL", portKey(s.Port)})
		return err
	case vnet.StepRestoreAddress:
		// Symmetric with remove: the bare key comes back with the
		// address (the addendum).
		if _, err := d.client.Do(ctx, db, []string{"HSET", portKey(s.Port), "NULL", "NULL"}); err != nil {
			return err
		}
		_, err := d.client.Do(ctx, db, []string{"HSET", addressKey(s.Port, s.Prefix), "NULL", "NULL"})
		return err
	case vnet.StepCreateVLAN:
		_, err := d.client.Do(ctx, db, []string{"HSET", vlanKey(s.VLANID), "vlanid", strconv.Itoa(s.VLANID)})
		return err
	case vnet.StepAddMember:
		// The guard, twice over: an address on the port, or the bare
		// router-interface key, and a member written here half-applies.
		exists, err := d.client.Do(ctx, db, []string{"EXISTS", portKey(s.Port)})
		if err != nil {
			return err
		}
		if replyInt(exists) == 1 {
			return fmt.Errorf("%s is still a router interface, a VLAN member on it would half-apply", s.Port)
		}
		replies, err := d.client.Do(ctx, db, []string{"KEYS", "INTERFACE|" + s.Port.Name + "|*"})
		if err != nil {
			return err
		}
		if keysNonEmpty(replies) {
			return fmt.Errorf("%s still carries an address, a VLAN member on it would half-apply", s.Port)
		}
		_, err = d.client.Do(ctx, db, []string{"HSET", memberKey(s.VLANID, s.Port), "tagging_mode", "untagged"})
		return err
	case vnet.StepRemoveMember:
		_, err := d.client.Do(ctx, db, []string{"DEL", memberKey(s.VLANID, s.Port)})
		return err
	case vnet.StepAddGateway:
		// The bare key is what configures the gateway; the prefixed
		// key alone never lands (the addendum).
		if _, err := d.client.Do(ctx, db, []string{"HSET", gatewayBareKey(s.VLANID), "NULL", "NULL"}); err != nil {
			return err
		}
		_, err := d.client.Do(ctx, db, []string{"HSET", gatewayKey(s.VLANID, s.Prefix), "NULL", "NULL"})
		return err
	case vnet.StepRemoveGateway:
		if _, err := d.client.Do(ctx, db, []string{"DEL", gatewayKey(s.VLANID, s.Prefix)}); err != nil {
			return err
		}
		_, err := d.client.Do(ctx, db, []string{"DEL", gatewayBareKey(s.VLANID)})
		return err
	case vnet.StepDeleteVLAN:
		// Not "config vlan del": that command crashes in this image
		// after deleting the key (m4-vlan-check.md, question 4). The
		// key goes directly.
		_, err := d.client.Do(ctx, db, []string{"DEL", vlanKey(s.VLANID)})
		return err
	default:
		return fmt.Errorf("unknown step %q", s.Kind)
	}
}

// keysNonEmpty reports whether a KEYS reply holds any key.
func keysNonEmpty(replies []any) bool {
	if len(replies) == 0 {
		return false
	}
	switch v := replies[0].(type) {
	case []any:
		return len(v) > 0
	case []string:
		return len(v) > 0
	default:
		return false
	}
}
