package intent

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/dtalayco/allium/poc/internal/model"
)

// Kind classifies a Discrepancy.
type Kind string

// Kinds of Discrepancy.
const (
	// Down: an Intended Link is not discovered, and at least one of
	// its ends is oper down. The cabling may be fine; the Link is not
	// up.
	Down Kind = "down"

	// Missing: an Intended Link is not discovered, and neither end is
	// known to be down, and neither end is on a different Link.
	Missing Kind = "missing"

	// Miswired: an Intended Link is not discovered, and one of its
	// ends is on a different discovered Link. There is one
	// Discrepancy for each such discovered Link.
	Miswired Kind = "miswired"

	// Unexpected: a discovered Link is not intended, and is not
	// already reported as Miswired.
	Unexpected Kind = "unexpected"
)

// Discrepancy is one difference between the Intended and Discovered
// Links.
type Discrepancy struct {
	Kind Kind `json:"kind"`

	// Intended is the Intended Link, for every Kind but Unexpected.
	Intended *model.Link `json:"intended,omitempty"`

	// Discovered is the discovered Link, for Miswired and Unexpected.
	Discovered *model.Link `json:"discovered,omitempty"`

	// Detail says what differs, for people.
	Detail string `json:"detail"`
}

// Compare compares the Intended Links with the discovered ones and
// returns the differences, sorted by Link and then Kind.
//
// Only Links with both ends on managed Devices are compared, since
// discovery cannot see the others; in sonic-lab, host Links are not
// compared. oper is the Operational State, used to tell a Link that is
// down from one that is missing. Discovery leaves oper-down Links out
// of Discovered State, so without it every flapped Link would look
// missing.
func Compare(intended, discovered *model.Topology, oper *model.Operational, managed []model.DeviceID) []Discrepancy {
	isManaged := func(l model.Link) bool {
		return slices.Contains(managed, l.A().Device) && slices.Contains(managed, l.B().Device)
	}
	var out []Discrepancy
	explained := map[model.Link]bool{} // discovered Links reported as Miswired

	for _, l := range intended.Links() {
		if !isManaged(l) || discovered.HasLink(l) {
			continue
		}
		var others []model.Link
		for _, end := range l.Ends() {
			if d, ok := discovered.LinkAt(end); ok && !slices.Contains(others, d) {
				others = append(others, d)
			}
		}
		down := downEnds(l, oper)
		switch {
		case len(others) > 0:
			for _, d := range others {
				out = append(out, Discrepancy{
					Kind: Miswired, Intended: ptr(l), Discovered: ptr(d),
					Detail: fmt.Sprintf("intended %s, but discovered %s", l, d),
				})
				explained[d] = true
			}
		case len(down) > 0:
			out = append(out, Discrepancy{
				Kind: Down, Intended: ptr(l),
				Detail: fmt.Sprintf("%s oper down", strings.Join(down, " and ")),
			})
		default:
			out = append(out, Discrepancy{
				Kind: Missing, Intended: ptr(l),
				Detail: "not discovered, and neither end is known to be down",
			})
		}
	}

	for _, d := range discovered.Links() {
		if intended.HasLink(d) || explained[d] {
			continue
		}
		out = append(out, Discrepancy{
			Kind: Unexpected, Discovered: ptr(d),
			Detail: "discovered, but not intended",
		})
	}

	slices.SortFunc(out, func(a, b Discrepancy) int {
		return cmp.Or(
			sortLink(a).Compare(sortLink(b)),
			strings.Compare(string(a.Kind), string(b.Kind)),
			cmpLinkPtr(a.Discovered, b.Discovered),
		)
	})
	return out
}

// downEnds returns the ends of l that are known to be oper down.
func downEnds(l model.Link, oper *model.Operational) []string {
	var down []string
	for _, end := range l.Ends() {
		if s, ok := oper.Interface(end); ok && s.Oper == model.OperDown {
			down = append(down, end.String())
		}
	}
	return down
}

// sortLink is the Link a Discrepancy is sorted by: the Intended one,
// or for Unexpected, the discovered one.
func sortLink(d Discrepancy) model.Link {
	if d.Intended != nil {
		return *d.Intended
	}
	return *d.Discovered
}

func cmpLinkPtr(a, b *model.Link) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return a.Compare(*b)
}

func ptr(l model.Link) *model.Link { return &l }
