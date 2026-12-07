// Package driver defines the Driver interface: the boundary between
// the Allium core and a Device's control interface.
//
// A Driver maps between Allium's abstractions and one Device's
// control interface (doc/background.md, "Devices and Interfaces").
// Device-specific code, such as the SONiC Driver, lives in its own
// package and implements Driver. Package fake provides an in-memory
// Driver for tests.
//
// The interface covers what POC milestones M1 and M2 need: listing
// Interfaces with their state, listing LLDP neighbors, and reading
// Interface counters. M4 added the write path: Apply writes one
// Virtual Network plan's steps to the Device, in order, and reports
// per-step results (issue #46).
package driver

import (
	"context"
	"errors"

	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// Driver gives access to one Device.
//
// Every implementation must meet this contract:
//
//   - It is safe for concurrent use.
//   - Lists are sorted as each method states.
//   - If the Device cannot be reached, a method returns an error
//     wrapping ErrUnreachable.
//   - If ctx is done, a method returns an error wrapping ctx.Err().
//   - After Close, every method except Device and Close returns an
//     error wrapping ErrClosed.
//   - A method the Driver does not implement yet returns an error
//     wrapping errors.ErrUnsupported. The checks above still come
//     first: a done context or a closed Driver is reported as such.
//
// Package drivertest checks this contract.
type Driver interface {
	// Device returns the ID of the Device this Driver talks to.
	Device() model.DeviceID

	// Interfaces returns the Device's Interfaces and their current
	// state, sorted by name.
	Interfaces(ctx context.Context) ([]Interface, error)

	// Neighbors returns the LLDP neighbors the Device reports, sorted
	// by local Interface name. An Interface with no neighbor is
	// absent.
	Neighbors(ctx context.Context) ([]Neighbor, error)

	// Counters returns a counter sample for each Interface, keyed by
	// Interface name. Each sample's Time is when it was read.
	Counters(ctx context.Context) (map[string]model.Counters, error)

	// Addresses returns the routed addresses the Device holds, keyed
	// by Interface name and sorted within each name. A port with no
	// address is absent. A Virtual Network's create reads this to
	// plan the addresses its member ports give up (issue #48).
	Addresses(ctx context.Context) (map[string][]string, error)

	// VirtualNetworkState returns what the Device reports about one
	// VLAN: the CONFIG_DB keys it holds, and the members its running
	// config has taken up (issue #47).
	VirtualNetworkState(ctx context.Context, vid int) (vnet.Observed, error)

	// Apply writes the plan's steps to the Device in the order given
	// and reports one result per step attempted. It stops at the
	// first failure: the steps after it are not attempted and carry
	// no result. M4 does not roll back (issue #46); the results say
	// what landed. A step for another Device fails that step.
	Apply(ctx context.Context, steps []vnet.Step) ([]vnet.StepResult, error)

	// Close releases any resources the Driver holds. After Close,
	// other methods (except Device) return an error wrapping
	// ErrClosed. Calling Close more than once is allowed.
	Close() error
}

// ErrUnreachable reports that a Driver could not reach its Device.
var ErrUnreachable = errors.New("device unreachable")

// ErrClosed reports a call on a Driver after Close.
var ErrClosed = errors.New("driver closed")

// Interface is an Interface as a Driver reports it: its name on the
// Device, and its state apart from counters.
type Interface struct {
	Name  string           `json:"name"`
	Admin model.AdminState `json:"admin"`
	Oper  model.OperState  `json:"oper"`

	// SpeedBps is the speed in bits per second, or 0 if unknown.
	SpeedBps uint64 `json:"speed_bps"`

	// MTU is the MTU in bytes, or 0 if unknown.
	MTU uint32 `json:"mtu"`
}

// Neighbor is one LLDP neighbor report: the local Interface heard
// from RemoteDevice on RemoteInterface.
//
// The Driver maps LLDP's system name and port fields to Allium's
// DeviceID and Interface name; how it does so is Driver-specific.
// The core treats a Neighbor as a claim by one end of a possible
// Link, not as a Link.
//
// RemoteDevice is empty when the Driver cannot tell which Device the
// remote end is, such as a Device Allium does not manage.
// RemoteInterface is always set.
type Neighbor struct {
	LocalInterface  string         `json:"local_interface"`
	RemoteDevice    model.DeviceID `json:"remote_device"`
	RemoteInterface string         `json:"remote_interface"`

	// RemoteChassisID is the remote end's LLDP chassis ID as reported,
	// or empty if the Driver does not provide it. It lets the core
	// name a Device it does not manage, and notice a managed Device
	// whose chassis ID has changed.
	RemoteChassisID string `json:"remote_chassis_id,omitempty"`
}

// Remote returns the InterfaceID of the reported remote end.
func (n Neighbor) Remote() model.InterfaceID {
	return model.InterfaceID{Device: n.RemoteDevice, Name: n.RemoteInterface}
}
