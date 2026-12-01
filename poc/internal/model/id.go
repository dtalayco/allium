package model

import (
	"cmp"
	"errors"
	"fmt"
)

// DeviceID identifies a Device. In the POC it is the Device's name,
// such as "leaf1".
type DeviceID string

// InterfaceID identifies an Interface: the Device it belongs to and
// its name on that Device, such as "Ethernet0".
type InterfaceID struct {
	Device DeviceID `json:"device"`
	Name   string   `json:"name"`
}

// String returns "device:name".
func (i InterfaceID) String() string {
	return fmt.Sprintf("%s:%s", i.Device, i.Name)
}

// Validate reports an error if either part of i is empty.
func (i InterfaceID) Validate() error {
	if i.Device == "" {
		return errors.New("interface ID has empty device")
	}
	if i.Name == "" {
		return fmt.Errorf("interface ID on device %q has empty name", i.Device)
	}
	return nil
}

// Compare orders InterfaceIDs by Device, then by Name. It returns -1,
// 0 or +1, as cmp.Compare does. The order is lexical, not natural
// ("Ethernet12" sorts before "Ethernet4"); it exists to give each
// Link one canonical form.
func (i InterfaceID) Compare(j InterfaceID) int {
	if c := cmp.Compare(i.Device, j.Device); c != 0 {
		return c
	}
	return cmp.Compare(i.Name, j.Name)
}
