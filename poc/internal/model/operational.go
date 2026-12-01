package model

import (
	"fmt"
	"maps"
	"slices"
	"time"
)

// AdminState is the administrative state of an Interface: whether it
// is configured to be up. The zero value means unknown.
type AdminState string

// AdminState values.
const (
	AdminUnknown AdminState = ""
	AdminUp      AdminState = "up"
	AdminDown    AdminState = "down"
)

// OperState is the operational state of an Interface: whether it is
// actually up. The zero value means unknown.
type OperState string

// OperState values.
const (
	OperUnknown OperState = ""
	OperUp      OperState = "up"
	OperDown    OperState = "down"
)

// Counters is one sample of an Interface's counters. Counter values
// are cumulative, as the Device reports them.
type Counters struct {
	InOctets    uint64 `json:"in_octets"`
	OutOctets   uint64 `json:"out_octets"`
	InPackets   uint64 `json:"in_packets"`
	OutPackets  uint64 `json:"out_packets"`
	InErrors    uint64 `json:"in_errors"`
	OutErrors   uint64 `json:"out_errors"`
	InDiscards  uint64 `json:"in_discards"`
	OutDiscards uint64 `json:"out_discards"`

	// Time is when the sample was taken. Rates are computed from the
	// difference between two samples.
	Time time.Time `json:"time"`
}

// InterfaceState is the Operational State of one Interface.
type InterfaceState struct {
	Admin AdminState `json:"admin"`
	Oper  OperState  `json:"oper"`

	// SpeedBps is the Interface speed in bits per second, or 0 if
	// unknown.
	SpeedBps uint64 `json:"speed_bps"`

	Counters Counters `json:"counters"`
}

// Operational is the Operational State of a network: the runtime
// state of each Interface, as last reported. The zero value is empty
// and ready to use. Read methods also accept a nil *Operational and
// treat it as empty.
type Operational struct {
	interfaces map[InterfaceID]InterfaceState
}

// ifs returns o's map, or nil if o is nil, so that read methods treat
// a nil *Operational as empty.
func (o *Operational) ifs() map[InterfaceID]InterfaceState {
	if o == nil {
		return nil
	}
	return o.interfaces
}

// NewOperational returns an empty Operational State. It is
// equivalent to new(Operational).
func NewOperational() *Operational {
	return &Operational{}
}

// Set records the state of an Interface, replacing any earlier state.
// It returns an error if o is nil or i is invalid.
func (o *Operational) Set(i InterfaceID, s InterfaceState) error {
	if o == nil {
		return fmt.Errorf("setting state of %s: nil *Operational", i)
	}
	if err := i.Validate(); err != nil {
		return fmt.Errorf("setting interface state: %w", err)
	}
	if o.interfaces == nil {
		o.interfaces = make(map[InterfaceID]InterfaceState)
	}
	o.interfaces[i] = s
	return nil
}

// Interface returns the state of an Interface.
func (o *Operational) Interface(i InterfaceID) (InterfaceState, bool) {
	s, ok := o.ifs()[i]
	return s, ok
}

// Delete removes the state of an Interface.
func (o *Operational) Delete(i InterfaceID) {
	if o == nil {
		return
	}
	delete(o.interfaces, i)
}

// Interfaces returns the IDs of all Interfaces with state, sorted.
func (o *Operational) Interfaces() []InterfaceID {
	return slices.SortedFunc(maps.Keys(o.ifs()), InterfaceID.Compare)
}

// LinkOperUp reports whether both ends of l are known to be oper up.
func (o *Operational) LinkOperUp(l Link) bool {
	for _, end := range l.Ends() {
		if s, ok := o.ifs()[end]; !ok || s.Oper != OperUp {
			return false
		}
	}
	return true
}
