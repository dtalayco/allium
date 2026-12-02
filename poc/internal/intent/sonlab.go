// Package intent holds Intended State and compares it with Discovered
// State.
//
// For the POC, the Intended topology comes from sonic-lab's
// topology.yml (doc/poc.md, G-3).
package intent

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/dtalayco/allium/poc/internal/model"
)

// SonicLab is a sonic-lab topology.yml as Intended State.
type SonicLab struct {
	// Topology holds every switch and host, the ports topology.yml
	// lists for them, and every Link.
	Topology *model.Topology

	// Switches and Hosts are the Devices of each kind, sorted.
	// Switches are the Devices Allium manages; hosts are not managed
	// (and do not run LLDP).
	Switches, Hosts []model.DeviceID
}

// sonicLabFile is the part of topology.yml that LoadSonicLab reads.
type sonicLabFile struct {
	Topology struct {
		Switches map[string]struct {
			Ports map[string]any `yaml:"ports"`
		} `yaml:"switches"`
		Hosts map[string]struct {
			Ports map[string]any `yaml:"ports"`
		} `yaml:"hosts"`
		Links []struct {
			Endpoints []struct {
				Device string `yaml:"device"`
				Port   string `yaml:"port"`
			} `yaml:"endpoints"`
		} `yaml:"links"`
	} `yaml:"topology"`
}

// LoadSonicLab reads a sonic-lab topology.yml.
func LoadSonicLab(path string) (*SonicLab, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("loading sonic-lab topology: %w", err)
	}
	lab, err := ParseSonicLab(b)
	if err != nil {
		return nil, fmt.Errorf("loading %s: %w", path, err)
	}
	return lab, nil
}

// ParseSonicLab parses the contents of a sonic-lab topology.yml.
//
// In links, tgen names a switch endpoint "<switch>-linux" (the
// container whose network namespace the switch uses), and a host
// endpoint by the host's name. Both map to the Device's name; a plain
// switch name is accepted too. Interface names are as
// topology.yml gives them: SONiC port names for switches, and the
// names topology.yml uses for hosts, which need not match the host's
// own interface names. Every link endpoint must be a listed port.
func ParseSonicLab(b []byte) (*SonicLab, error) {
	var f sonicLabFile
	if err := yaml.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("parsing sonic-lab topology: %w", err)
	}
	lab := &SonicLab{Topology: model.NewTopology()}
	add := func(name string, ports map[string]any) error {
		dev := model.DeviceID(name)
		if err := lab.Topology.AddDevice(dev); err != nil {
			return err
		}
		for port := range ports {
			if err := lab.Topology.AddInterface(model.InterfaceID{Device: dev, Name: port}); err != nil {
				return err
			}
		}
		return nil
	}
	for name, sw := range f.Topology.Switches {
		if err := add(name, sw.Ports); err != nil {
			return nil, fmt.Errorf("sonic-lab topology: switch %q: %w", name, err)
		}
		lab.Switches = append(lab.Switches, model.DeviceID(name))
	}
	for name, h := range f.Topology.Hosts {
		if _, dup := f.Topology.Switches[name]; dup {
			return nil, fmt.Errorf("sonic-lab topology: %q is both a switch and a host", name)
		}
		if err := add(name, h.Ports); err != nil {
			return nil, fmt.Errorf("sonic-lab topology: host %q: %w", name, err)
		}
		lab.Hosts = append(lab.Hosts, model.DeviceID(name))
	}
	slices.Sort(lab.Switches)
	slices.Sort(lab.Hosts)

	for n, l := range f.Topology.Links {
		if len(l.Endpoints) != 2 {
			return nil, fmt.Errorf("sonic-lab topology: link %d has %d endpoints, want 2", n+1, len(l.Endpoints))
		}
		var ends [2]model.InterfaceID
		for i, e := range l.Endpoints {
			dev := e.Device
			if sw, ok := strings.CutSuffix(dev, "-linux"); ok && slices.Contains(lab.Switches, model.DeviceID(sw)) {
				dev = sw
			}
			ends[i] = model.InterfaceID{Device: model.DeviceID(dev), Name: e.Port}
			if !lab.Topology.HasInterface(ends[i]) {
				return nil, fmt.Errorf("sonic-lab topology: link %d: %s:%s is not a listed switch or host port", n+1, e.Device, e.Port)
			}
		}
		link, err := model.NewLink(ends[0], ends[1])
		if err != nil {
			return nil, fmt.Errorf("sonic-lab topology: link %d: %w", n+1, err)
		}
		if err := lab.Topology.AddLink(link); err != nil {
			return nil, fmt.Errorf("sonic-lab topology: link %d: %w", n+1, err)
		}
	}
	return lab, nil
}
