// Package labtest helps integration tests that run against a live
// sonic-lab. lab/lab-test.sh (make lab-test) runs them in a container
// on the lab network and sets:
//
//   - ALLIUM_LAB_SWITCHES: "leaf1=172.18.0.8:6380 leaf2=..."
//   - ALLIUM_LAB_TOPOLOGY: path to the lab's topology.yml
//
// Without them, the helpers skip the test, so lab tests are skipped
// by go test ./....
package labtest

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/model"
)

// Switches returns a SONiC Driver Config for each lab switch, or skips
// t.
func Switches(t *testing.T) []sonic.Config {
	t.Helper()
	spec := os.Getenv("ALLIUM_LAB_SWITCHES")
	if spec == "" {
		t.Skip("ALLIUM_LAB_SWITCHES not set; run 'make lab-test' with the lab up")
	}
	var cfgs []sonic.Config
	for _, entry := range strings.Fields(spec) {
		name, addr, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("bad ALLIUM_LAB_SWITCHES entry %q", entry)
		}
		cfgs = append(cfgs, sonic.Config{Device: model.DeviceID(name), Addr: addr})
	}
	return cfgs
}

// SwitchLinks returns the lab's switch-to-switch Links from its
// topology.yml, or skips t. Host Links are left out, because hosts do
// not run LLDP. In topology.yml a switch endpoint is
// "<switch>-linux".
//
// This is a minimal reader for tests. Loading topology.yml as Intended
// State is #9.
func SwitchLinks(t *testing.T) []model.Link {
	t.Helper()
	path := os.Getenv("ALLIUM_LAB_TOPOLOGY")
	if path == "" {
		t.Skip("ALLIUM_LAB_TOPOLOGY not set; run 'make lab-test' with the lab up")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var topo struct {
		Topology struct {
			Switches map[string]any `yaml:"switches"`
			Links    []struct {
				Endpoints []struct {
					Device string `yaml:"device"`
					Port   string `yaml:"port"`
				} `yaml:"endpoints"`
			} `yaml:"links"`
		} `yaml:"topology"`
	}
	if err := yaml.Unmarshal(b, &topo); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	var links []model.Link
	for _, l := range topo.Topology.Links {
		if len(l.Endpoints) != 2 {
			t.Fatalf("%s: link with %d endpoints", path, len(l.Endpoints))
		}
		var ends [2]model.InterfaceID
		ok := true
		for i, e := range l.Endpoints {
			name := strings.TrimSuffix(e.Device, "-linux")
			if _, isSwitch := topo.Topology.Switches[name]; !isSwitch {
				ok = false
			}
			ends[i] = model.InterfaceID{Device: model.DeviceID(name), Name: e.Port}
		}
		if !ok {
			continue
		}
		link, err := model.NewLink(ends[0], ends[1])
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		links = append(links, link)
	}
	return links
}
