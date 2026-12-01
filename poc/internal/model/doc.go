// Package model holds the core Allium model: Devices, Interfaces,
// Links and the Intended, Discovered and Operational State layers.
// See doc/model/composition.md and the glossary in doc/background.md.
//
// A Topology holds the structure of a network: its Devices, their
// Interfaces and the Links between them. Intended State and
// Discovered State are each a Topology. Operational State holds the
// runtime state of each Interface: admin and oper state, speed and
// counters. State groups the three layers.
//
// The zero values of Topology and Operational are empty and ready to
// use. Types in this package are not safe for concurrent mutation.
// Callers that share them across goroutines must synchronize, or treat
// a value as immutable once shared (see Topology).
//
// This package must not depend on SONiC or any other Driver.
package model
