package fake

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/dtalayco/allium/poc/internal/model"
)

// fixture is the YAML form of a fake Network. See testdata for
// examples.
//
//	defaults:            # optional; apply to every Interface
//	  speed_bps: 100000000000
//	  mtu: 9100
//	devices:
//	  - name: spine1
//	    interfaces:
//	      - name: Ethernet0
//	      - name: Ethernet4
//	        admin: down    # optional: up (default) or down
//	        speed_bps: 0   # optional overrides of defaults
//	        mtu: 1500
//	links:
//	  - a: spine1:Ethernet0
//	    b: leaf1:Ethernet0
//	    up: false          # optional; default true
//	traffic:             # optional; flows Network.Run sends continuously
//	  - from: leaf1:Ethernet0
//	    bps: 630000        # bits per second, sent out of `from`
//	    pps: 45            # optional; default 1400-byte packets
type fixture struct {
	Defaults struct {
		SpeedBps uint64 `yaml:"speed_bps"`
		MTU      uint32 `yaml:"mtu"`
	} `yaml:"defaults"`
	Devices []struct {
		Name       string `yaml:"name"`
		Interfaces []struct {
			Name     string  `yaml:"name"`
			Admin    string  `yaml:"admin"`
			SpeedBps *uint64 `yaml:"speed_bps"`
			MTU      *uint32 `yaml:"mtu"`
		} `yaml:"interfaces"`
	} `yaml:"devices"`
	Links []struct {
		A  string `yaml:"a"`
		B  string `yaml:"b"`
		Up *bool  `yaml:"up"`
	} `yaml:"links"`
	Traffic []struct {
		From string  `yaml:"from"`
		Bps  uint64  `yaml:"bps"`
		Pps  *uint64 `yaml:"pps"`
	} `yaml:"traffic"`
}

// LoadFile reads a Network from a YAML fixture file.
func LoadFile(path string) (*Network, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading fixture: %w", err)
	}
	n, err := Load(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("fixture %s: %w", path, err)
	}
	return n, nil
}

// Load reads a Network from a YAML fixture. Unknown fields, duplicate
// Devices or Interfaces, and Links to undeclared Interfaces are
// errors.
func Load(r io.Reader) (*Network, error) {
	var f fixture
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("decoding fixture: %w", err)
	}

	n := New()
	for _, d := range f.Devices {
		id := model.DeviceID(d.Name)
		if err := n.AddDevice(id); err != nil {
			return nil, err
		}
		for _, fi := range d.Interfaces {
			cfg := InterfaceConfig{
				SpeedBps: f.Defaults.SpeedBps,
				MTU:      f.Defaults.MTU,
			}
			switch fi.Admin {
			case "": // AddInterface defaults to admin up.
			case "up":
				cfg.Admin = model.AdminUp
			case "down":
				cfg.Admin = model.AdminDown
			default:
				return nil, fmt.Errorf("interface %s:%s: admin %q, want up or down", d.Name, fi.Name, fi.Admin)
			}
			if fi.SpeedBps != nil {
				cfg.SpeedBps = *fi.SpeedBps
			}
			if fi.MTU != nil {
				cfg.MTU = *fi.MTU
			}
			if err := n.AddInterface(model.InterfaceID{Device: id, Name: fi.Name}, cfg); err != nil {
				return nil, err
			}
		}
	}
	for i, fl := range f.Links {
		a, err := parseInterfaceID(fl.A)
		if err != nil {
			return nil, fmt.Errorf("link %d: %w", i, err)
		}
		b, err := parseInterfaceID(fl.B)
		if err != nil {
			return nil, fmt.Errorf("link %d: %w", i, err)
		}
		l, err := model.NewLink(a, b)
		if err != nil {
			return nil, fmt.Errorf("link %d: %w", i, err)
		}
		if err := n.AddLink(l); err != nil {
			return nil, fmt.Errorf("link %d: %w", i, err)
		}
		if fl.Up != nil && !*fl.Up {
			if err := n.SetLinkUp(l, false); err != nil {
				return nil, fmt.Errorf("link %d: %w", i, err)
			}
		}
	}
	for i, ft := range f.Traffic {
		from, err := parseInterfaceID(ft.From)
		if err != nil {
			return nil, fmt.Errorf("traffic %d: %w", i, err)
		}
		if ft.Bps == 0 {
			return nil, fmt.Errorf("traffic %d: bps must be greater than zero", i)
		}
		var pps uint64
		if ft.Pps != nil {
			pps = *ft.Pps
		} else {
			pps = ft.Bps / (8 * 1400) // 1400-byte packets
		}
		if err := n.SetTraffic(from, ft.Bps, pps); err != nil {
			return nil, fmt.Errorf("traffic %d: %w", i, err)
		}
	}
	return n, nil
}

// parseInterfaceID parses "device:name".
func parseInterfaceID(s string) (model.InterfaceID, error) {
	dev, name, ok := strings.Cut(s, ":")
	if !ok {
		return model.InterfaceID{}, fmt.Errorf("interface %q: want device:name", s)
	}
	id := model.InterfaceID{Device: model.DeviceID(dev), Name: name}
	if err := id.Validate(); err != nil {
		return model.InterfaceID{}, fmt.Errorf("interface %q: %w", s, err)
	}
	return id, nil
}
