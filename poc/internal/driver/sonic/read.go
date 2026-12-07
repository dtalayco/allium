package sonic

// The read side of the write path (issue #47): what the switch
// reports about one VLAN, from CONFIG_DB (what it holds) and
// APPL_DB (what its running config has taken up).

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// Addresses returns the routed addresses the switch holds, keyed by
// Interface name: CONFIG_DB's "INTERFACE|<port>|<prefix>" keys. A
// bare "INTERFACE|<port>" key carries no address and is skipped; a
// port with no address is absent from the result.
func (d *Driver) Addresses(ctx context.Context) (map[string][]string, error) {
	const op = "addresses"
	callCtx, cancel, err := d.begin(ctx, op)
	if err != nil {
		return nil, err
	}
	defer cancel()

	keys, err := d.client.Do(callCtx, d.dbs.Config, []string{"KEYS", "INTERFACE|*"})
	if err != nil {
		return nil, d.fail(ctx, callCtx, op, err)
	}
	out := map[string][]string{}
	for _, k := range replyStrings(keys) {
		ks, ok := k.(string)
		if !ok {
			continue
		}
		// "INTERFACE|<port>|<prefix>": the bare "INTERFACE|<port>"
		// key the switch also holds is not an address.
		parts := strings.Split(ks, "|")
		if len(parts) != 3 || parts[2] == "" {
			continue
		}
		out[parts[1]] = append(out[parts[1]], parts[2])
	}
	for _, prefixes := range out {
		slices.Sort(prefixes)
	}
	return out, nil
}

// VirtualNetworkState reads one VLAN out of the switch.
func (d *Driver) VirtualNetworkState(ctx context.Context, vid int) (vnet.Observed, error) {
	const op = "vnet-state"
	callCtx, cancel, err := d.begin(ctx, op)
	if err != nil {
		return vnet.Observed{}, err
	}
	defer cancel()
	db := d.dbs.Config
	appl := d.dbs.Appl
	ob := vnet.Observed{}

	exists, err := d.client.Do(callCtx, db, []string{"EXISTS", vlanKey(vid)})
	if err != nil {
		return vnet.Observed{}, d.fail(ctx, callCtx, op, err)
	}
	ob.VLANExists = replyInt(exists) == 1

	memberPrefix := "VLAN_MEMBER|Vlan" + strconv.Itoa(vid) + "|"
	keys, err := d.client.Do(callCtx, db, []string{"KEYS", memberPrefix + "*"})
	if err != nil {
		return vnet.Observed{}, d.fail(ctx, callCtx, op, err)
	}
	for _, k := range replyStrings(keys) {
		ks, ok := k.(string)
		if !ok {
			continue
		}
		mode, err := d.client.Do(callCtx, db, []string{"HGET", ks, "tagging_mode"})
		if err != nil {
			return vnet.Observed{}, d.fail(ctx, callCtx, op, err)
		}
		if replyString(mode) != "untagged" {
			continue
		}
		m, ok := parseIface(strings.TrimPrefix(ks, memberPrefix))
		if !ok {
			continue
		}
		ob.Members = append(ob.Members, m)
		// The running config: APPL_DB holds a row per member the
		// switch took up.
		row, err := d.client.Do(callCtx, appl, []string{"EXISTS", "VLAN_MEMBER_TABLE:Vlan" + strconv.Itoa(vid) + ":" + m.String()})
		if err != nil {
			return vnet.Observed{}, d.fail(ctx, callCtx, op, err)
		}
		if replyInt(row) == 1 {
			ob.Propagated = append(ob.Propagated, m)
		}
	}

	gwPrefix := "VLAN_INTERFACE|Vlan" + strconv.Itoa(vid) + "|"
	gwKeys, err := d.client.Do(callCtx, db, []string{"KEYS", gwPrefix + "*"})
	if err != nil {
		return vnet.Observed{}, d.fail(ctx, callCtx, op, err)
	}
	for _, k := range replyStrings(gwKeys) {
		if ks, ok := k.(string); ok {
			ob.Gateway = strings.TrimPrefix(ks, gwPrefix)
		}
	}

	sortIface(ob.Members)
	sortIface(ob.Propagated)
	return ob, nil
}

func sortIface(is []model.InterfaceID) {
	slices.SortFunc(is, model.InterfaceID.Compare)
}

// replyInt reads a reply the redis client parses to an integer.
func replyInt(replies []any) int64 {
	if len(replies) == 0 {
		return 0
	}
	if v, ok := replies[0].(int64); ok {
		return v
	}
	return 0
}

// replyString reads a reply the redis client parses to a string.
func replyString(replies []any) string {
	if len(replies) == 0 {
		return ""
	}
	if v, ok := replies[0].(string); ok {
		return v
	}
	return ""
}

// replyStrings reads an array reply of strings.
func replyStrings(replies []any) []any {
	if len(replies) == 0 {
		return nil
	}
	if v, ok := replies[0].([]any); ok {
		return v
	}
	return nil
}

// parseIface reads a "device:name" key part back into an
// InterfaceID.
func parseIface(s string) (model.InterfaceID, bool) {
	i := strings.Index(s, ":")
	if i <= 0 || i == len(s)-1 {
		return model.InterfaceID{}, false
	}
	return model.InterfaceID{Device: model.DeviceID(s[:i]), Name: s[i+1:]}, true
}
