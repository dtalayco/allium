package sonic

// The write path (issue #46): Apply writes one Virtual Network plan's
// steps to the switch's CONFIG_DB, in order, and reports one result
// per step attempted. It stops at the first failure; M4 does not roll
// back. The keys and shapes are the ones the lab check proved
// (doc/poc-notes/m4-vlan-check.md, question 3), and the guard on
// add-member is that check's lesson: a member written onto a routed
// port half-applies — the key lands in CONFIG_DB and APPL_DB while
// orchagent never creates the bridge port — so a port that still
// carries an address fails the step instead.

import (
	"context"
	"fmt"
	"strconv"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

func vlanKey(vid int) string { return "VLAN|Vlan" + strconv.Itoa(vid) }
func memberKey(vid int, port model.InterfaceID) string {
	return "VLAN_MEMBER|Vlan" + strconv.Itoa(vid) + "|" + port.String()
}
func gatewayKey(vid int, prefix string) string {
	return "VLAN_INTERFACE|Vlan" + strconv.Itoa(vid) + "|" + prefix
}
func addressKey(port model.InterfaceID, prefix string) string {
	return "INTERFACE|" + port.String() + "|" + prefix
}

// Apply writes the steps in order, stopping at the first failure.
func (d *Driver) Apply(ctx context.Context, steps []vnet.Step) ([]driver.StepResult, error) {
	const op = "apply"
	callCtx, cancel, err := d.begin(ctx, op)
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
	var out []driver.StepResult
	for _, s := range steps {
		if s.Device != d.id {
			out = append(out, driver.StepResult{Step: s, Err: fmt.Errorf("sonic device %s: the step is for %s", d.id, s.Device)})
			break
		}
		if err := d.applyStep(callCtx, s); err != nil {
			out = append(out, driver.StepResult{Step: s, Err: fmt.Errorf("sonic device %s: %s: %w", d.id, s.Kind, err)})
			break
		}
		out = append(out, driver.StepResult{Step: s, OK: true})
	}
	return out, nil
}

func (d *Driver) applyStep(ctx context.Context, s vnet.Step) error {
	db := d.dbs.Config
	switch s.Kind {
	case vnet.StepRemoveAddress:
		_, err := d.client.Do(ctx, db, []string{"DEL", addressKey(s.Port, s.Prefix)})
		return err
	case vnet.StepRestoreAddress:
		_, err := d.client.Do(ctx, db, []string{"HSET", addressKey(s.Port, s.Prefix), "NULL", "NULL"})
		return err
	case vnet.StepCreateVLAN:
		_, err := d.client.Do(ctx, db, []string{"HSET", vlanKey(s.VLANID), "vlanid", strconv.Itoa(s.VLANID)})
		return err
	case vnet.StepAddMember:
		replies, err := d.client.Do(ctx, db, []string{"KEYS", "INTERFACE|" + s.Port.String() + "|*"})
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
		_, err := d.client.Do(ctx, db, []string{"HSET", gatewayKey(s.VLANID, s.Prefix), "NULL", "NULL"})
		return err
	case vnet.StepRemoveGateway:
		_, err := d.client.Do(ctx, db, []string{"DEL", gatewayKey(s.VLANID, s.Prefix)})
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
