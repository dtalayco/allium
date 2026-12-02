// Package discovery builds Discovered State from what Drivers report:
// Devices and Interfaces from each Device's Interface list, and Links
// from LLDP neighbor reports.
//
// A neighbor report is a claim by one end of a possible Link
// (driver.Neighbor). Build decides which claims become Links and
// reports the rest as inconsistencies (type Inconsistency), which are
// a consistency signal in their own right:
//
//   - Both ends name each other: a Link.
//   - One end names the other, and the other reports no neighbor on
//     that Interface, or did not report at all: a Link, with a
//     OneSided inconsistency. LLDP comes up a few seconds apart on the
//     two ends, so this is normal briefly, and suspect if it lasts.
//   - The ends disagree (x names y, but y names z, or y's own report
//     is unusable for one of the reasons below): no Link between x
//     and y, and a Mismatched inconsistency.
//   - Either end is oper down: no Link, and a Stale inconsistency if
//     LLDP still lists the neighbor. LLDP entries outlive a link going
//     down by up to the LLDP TTL (about two minutes on SONiC), while
//     oper state follows within a second.
//   - The remote Device is not identified, or the remote Interface is
//     not among the remote Device's Interfaces: no Link, and an
//     UnknownDevice or UnknownInterface inconsistency.
//   - x names y, and y names an unidentified Device on x's port name:
//     a Link, with a OneSided inconsistency from x and an
//     UnknownDevice one from y. This is what a stale chassis map looks
//     like (a recreated switch has a new chassis ID until it is
//     learned again), so the Link is kept, as for one-sided reports.
package discovery

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
)

// Report is what one Device's Driver reported.
type Report struct {
	Interfaces []driver.Interface
	Neighbors  []driver.Neighbor
}

// Kind classifies an Inconsistency.
type Kind string

// Kinds of inconsistency. See the package doc.
const (
	OneSided         Kind = "one-sided"
	Mismatched       Kind = "mismatched"
	Stale            Kind = "stale"
	UnknownDevice    Kind = "unknown-device"
	UnknownInterface Kind = "unknown-interface"

	// Conflict means a claim was consistent on its own but would put
	// an Interface on a second Link. It needs two one-sided claims to
	// the same Interface, so it should be rare.
	Conflict Kind = "conflict"
)

// Inconsistency is a neighbor report that does not agree with the
// rest of what was reported.
type Inconsistency struct {
	Kind Kind `json:"kind"`

	// Local is the Interface whose neighbor report this is.
	Local model.InterfaceID `json:"local"`

	// Remote is the remote end Local's report names. Its Device is
	// empty for UnknownDevice.
	Remote model.InterfaceID `json:"remote"`

	// RemoteChassisID is the remote chassis ID from the report, if
	// the Driver provides it.
	RemoteChassisID string `json:"remote_chassis_id,omitempty"`

	// Detail says what disagrees, for people.
	Detail string `json:"detail"`
}

// Result is Discovered State built from a set of Reports.
type Result struct {
	// Topology holds every reporting Device and its Interfaces, and
	// the discovered Links.
	Topology *model.Topology

	// Inconsistencies are sorted by Local, then Kind.
	Inconsistencies []Inconsistency

	// Operational holds each reported Interface's admin state, oper
	// state and speed. Counters are not collected here.
	Operational *model.Operational
}

// claim is one neighbor report that names a managed Device.
type claim struct {
	local, remote model.InterfaceID
	chassisID     string
}

// asideReport is a neighbor report that could not be a claim, and the
// kind of inconsistency it was reported as.
type asideReport struct {
	kind Kind
	claim
}

// Build builds Discovered State from reports, keyed by Device. A
// Device with no Report (it was unreachable, for example) appears in
// the result only as the far end of one-sided Links, and claims that
// name it are one-sided.
func Build(reports map[model.DeviceID]Report) (*Result, error) {
	res := &Result{Topology: model.NewTopology(), Operational: model.NewOperational()}
	oper := map[model.InterfaceID]model.OperState{}
	known := map[model.InterfaceID]bool{}
	for _, dev := range slices.Sorted(maps.Keys(reports)) {
		if err := res.Topology.AddDevice(dev); err != nil {
			return nil, fmt.Errorf("discovery: %w", err)
		}
		for _, f := range reports[dev].Interfaces {
			id := model.InterfaceID{Device: dev, Name: f.Name}
			if err := res.Topology.AddInterface(id); err != nil {
				return nil, fmt.Errorf("discovery: %w", err)
			}
			oper[id] = f.Oper
			known[id] = true
			if err := res.Operational.Set(id, model.InterfaceState{
				Admin: f.Admin, Oper: f.Oper, SpeedBps: f.SpeedBps,
			}); err != nil {
				return nil, fmt.Errorf("discovery: %w", err)
			}
		}
	}

	// Gather claims, setting aside reports that can't be a Link.
	claims := map[model.InterfaceID]claim{} // by local end
	// setAside holds the reports that could not be claims, by local
	// end, with why, so that a claim naming one of those Interfaces
	// isn't taken as one-sided.
	setAside := map[model.InterfaceID]asideReport{}
	report := func(kind Kind, c claim, detail string, args ...any) {
		res.Inconsistencies = append(res.Inconsistencies, Inconsistency{
			Kind: kind, Local: c.local, Remote: c.remote,
			RemoteChassisID: c.chassisID, Detail: fmt.Sprintf(detail, args...),
		})
	}
	aside := func(kind Kind, c claim, detail string, args ...any) {
		report(kind, c, detail, args...)
		setAside[c.local] = asideReport{kind: kind, claim: c}
	}
	for _, dev := range slices.Sorted(maps.Keys(reports)) {
		for _, nb := range reports[dev].Neighbors {
			c := claim{
				local:     model.InterfaceID{Device: dev, Name: nb.LocalInterface},
				remote:    nb.Remote(),
				chassisID: nb.RemoteChassisID,
			}
			_, remoteReported := reports[c.remote.Device]
			switch {
			case !known[c.local]:
				aside(UnknownInterface, c, "neighbor reported on %s, which %s does not list", c.local.Name, dev)
			case oper[c.local] == model.OperDown:
				aside(Stale, c, "LLDP still lists a neighbor, but %s is oper down", c.local)
			case c.remote.Device == "":
				aside(UnknownDevice, c, "neighbor is not a managed Device")
			case remoteReported && !known[c.remote]:
				aside(UnknownInterface, c, "%s does not list %s", c.remote.Device, c.remote.Name)
			case remoteReported && oper[c.remote] == model.OperDown:
				aside(Stale, c, "LLDP still lists a neighbor, but %s is oper down", c.remote)
			case c.local == c.remote:
				aside(Mismatched, c, "Interface names itself as its neighbor")
			default:
				claims[c.local] = c
			}
		}
	}

	// Decide each claim against the claim (if any) from its remote end.
	// Mutual claims go first, so that a one-sided claim can't take an
	// Interface that a confirmed Link needs.
	var mutual, oneSided []claim
	for _, local := range slices.SortedFunc(maps.Keys(claims), model.InterfaceID.Compare) {
		c := claims[local]
		back, ok := claims[c.remote]
		_, remoteReported := reports[c.remote.Device]
		switch {
		case ok && back.remote == c.local:
			if c.local.Compare(c.remote) < 0 { // once per pair
				mutual = append(mutual, c)
			}
		case ok:
			report(Mismatched, c, "%s names %s as its neighbor", c.remote, back.remote)
		case setAside[c.remote].kind == UnknownDevice && setAside[c.remote].remote.Name == c.local.Name:
			// The remote end names an unidentified Device on the right
			// port: most likely this Device, with a chassis ID the
			// chassis map doesn't have yet. Keep the Link.
			back := setAside[c.remote]
			report(OneSided, c, "%s names an unidentified Device (chassis %q) on %s; the chassis map may be stale",
				c.remote, back.chassisID, c.local.Name)
			oneSided = append(oneSided, c)
		case setAside[c.remote].kind != "":
			back := setAside[c.remote]
			report(Mismatched, c, "%s's own report is %s: it names %s", c.remote, back.kind, back.remote)
		case !remoteReported:
			report(OneSided, c, "%s did not report", c.remote.Device)
			oneSided = append(oneSided, c)
		default:
			report(OneSided, c, "%s reports no neighbor", c.remote)
			oneSided = append(oneSided, c)
		}
	}
	for _, c := range append(mutual, oneSided...) {
		l, err := model.NewLink(c.local, c.remote)
		if err != nil {
			return nil, fmt.Errorf("discovery: %w", err)
		}
		if err := res.Topology.AddLink(l); err != nil {
			report(Conflict, c, "not added: %v", err)
		}
	}

	slices.SortStableFunc(res.Inconsistencies, func(a, b Inconsistency) int {
		return cmp.Or(a.Local.Compare(b.Local), strings.Compare(string(a.Kind), string(b.Kind)))
	})
	return res, nil
}
