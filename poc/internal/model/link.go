package model

import (
	"encoding/json"
	"fmt"
)

// Link connects two Interfaces. Links are bidirectional
// (doc/model/composition.md, "Links and the Network"): a Link is an
// unordered pair of Interfaces.
//
// A Link is stored in canonical order, with A before B by
// InterfaceID.Compare, so the Link between x and y has one identity
// whichever end is given first. Links are comparable with == and can
// be used as map keys. Build them with NewLink; the zero Link is not
// a valid Link.
type Link struct {
	a, b InterfaceID
}

// NewLink returns the Link between x and y. It is an error for either
// InterfaceID to be invalid, or for x and y to be the same Interface.
// Both ends may be on the same Device.
func NewLink(x, y InterfaceID) (Link, error) {
	if err := x.Validate(); err != nil {
		return Link{}, fmt.Errorf("link end: %w", err)
	}
	if err := y.Validate(); err != nil {
		return Link{}, fmt.Errorf("link end: %w", err)
	}
	switch c := x.Compare(y); {
	case c < 0:
		return Link{a: x, b: y}, nil
	case c > 0:
		return Link{a: y, b: x}, nil
	default:
		return Link{}, fmt.Errorf("link from %s to itself", x)
	}
}

// A returns the end of l that sorts first.
func (l Link) A() InterfaceID { return l.a }

// B returns the end of l that sorts second.
func (l Link) B() InterfaceID { return l.b }

// Ends returns both ends of l in canonical order.
func (l Link) Ends() [2]InterfaceID { return [2]InterfaceID{l.a, l.b} }

// Has reports whether i is one of the ends of l.
func (l Link) Has(i InterfaceID) bool { return i == l.a || i == l.b }

// Peer returns the end of l opposite i. It returns false if i is not
// an end of l.
func (l Link) Peer(i InterfaceID) (InterfaceID, bool) {
	switch i {
	case l.a:
		return l.b, true
	case l.b:
		return l.a, true
	default:
		return InterfaceID{}, false
	}
}

// String returns "a--b" in canonical order, for example
// "leaf1:Ethernet0--spine1:Ethernet4". It is suitable as a stable
// Link identifier in logs and APIs.
func (l Link) String() string {
	return fmt.Sprintf("%s--%s", l.a, l.b)
}

// Compare orders Links by A, then by B. It returns -1, 0 or +1.
func (l Link) Compare(m Link) int {
	if c := l.a.Compare(m.a); c != 0 {
		return c
	}
	return l.b.Compare(m.b)
}

type linkJSON struct {
	A InterfaceID `json:"a"`
	B InterfaceID `json:"b"`
}

// MarshalJSON encodes l as {"a": ..., "b": ...} in canonical order.
func (l Link) MarshalJSON() ([]byte, error) {
	return json.Marshal(linkJSON{A: l.a, B: l.b})
}

// UnmarshalJSON decodes {"a": ..., "b": ...}. The ends may be in
// either order; the result is canonical.
func (l *Link) UnmarshalJSON(data []byte) error {
	var j linkJSON
	if err := json.Unmarshal(data, &j); err != nil {
		return fmt.Errorf("decoding link: %w", err)
	}
	nl, err := NewLink(j.A, j.B)
	if err != nil {
		return fmt.Errorf("decoding link: %w", err)
	}
	*l = nl
	return nil
}
