package model

// State holds the three State layers of a network
// (doc/background.md, "Intent and Administration"):
//
//   - Intended: what the network should look like, such as the
//     planned cabling.
//   - Discovered: what Allium has observed, such as Devices and Links
//     found via LLDP.
//   - Operational: the current runtime state of each Interface.
//
// The layers are pointers so that a layer can be replaced as a whole,
// for example with a freshly built Discovered Topology (see
// Topology). Use NewState to get a State with empty layers. In a zero
// State the layers are nil: reads treat them as empty, and writes
// return an error rather than panic.
type State struct {
	Intended    *Topology
	Discovered  *Topology
	Operational *Operational
}

// NewState returns a State with all three layers empty.
func NewState() *State {
	return &State{
		Intended:    NewTopology(),
		Discovered:  NewTopology(),
		Operational: NewOperational(),
	}
}
