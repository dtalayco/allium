package model_test

import (
	"encoding/json"
	"testing"

	"github.com/dtalayco/allium/poc/internal/model"
)

func ifc(dev, name string) model.InterfaceID {
	return model.InterfaceID{Device: model.DeviceID(dev), Name: name}
}

func mustLink(t *testing.T, x, y model.InterfaceID) model.Link {
	t.Helper()
	l, err := model.NewLink(x, y)
	if err != nil {
		t.Fatalf("NewLink(%s, %s): %v", x, y, err)
	}
	return l
}

func TestLinkIdentityIsUnordered(t *testing.T) {
	x := ifc("spine1", "Ethernet0")
	y := ifc("leaf1", "Ethernet4")

	ab := mustLink(t, x, y)
	ba := mustLink(t, y, x)
	if ab != ba {
		t.Fatalf("NewLink(x, y) = %v, NewLink(y, x) = %v; want equal", ab, ba)
	}
	if ab.String() != ba.String() {
		t.Errorf("String() differs: %q vs %q", ab.String(), ba.String())
	}
	if ab.A() != y || ab.B() != x {
		t.Errorf("canonical order = (%s, %s), want (%s, %s)", ab.A(), ab.B(), y, x)
	}
	if got, want := ab.String(), "leaf1:Ethernet4--spine1:Ethernet0"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}

	m := map[model.Link]int{ab: 1}
	if m[ba] != 1 {
		t.Error("B–A did not find the map entry for A–B")
	}
}

func TestLinkSameDeviceDifferentInterfaces(t *testing.T) {
	x := ifc("leaf1", "Ethernet8")
	y := ifc("leaf1", "Ethernet12")
	l := mustLink(t, x, y)
	if l != mustLink(t, y, x) {
		t.Error("loopback Link identity depends on order")
	}
	if l.A() != y {
		t.Errorf("A() = %s, want %s (lexical order)", l.A(), y)
	}
}

func TestNewLinkErrors(t *testing.T) {
	good := ifc("leaf1", "Ethernet0")
	tests := []struct {
		name string
		x, y model.InterfaceID
	}{
		{"same interface", good, good},
		{"empty device", ifc("", "Ethernet0"), good},
		{"empty name", good, ifc("spine1", "")},
		{"zero", model.InterfaceID{}, model.InterfaceID{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if l, err := model.NewLink(tt.x, tt.y); err == nil {
				t.Fatalf("NewLink(%s, %s) = %v, want error", tt.x, tt.y, l)
			}
		})
	}
}

func TestLinkPeerAndHas(t *testing.T) {
	x := ifc("spine1", "Ethernet0")
	y := ifc("leaf1", "Ethernet4")
	z := ifc("leaf2", "Ethernet4")
	l := mustLink(t, x, y)

	if p, ok := l.Peer(x); !ok || p != y {
		t.Errorf("Peer(%s) = %s, %v; want %s, true", x, p, ok, y)
	}
	if p, ok := l.Peer(y); !ok || p != x {
		t.Errorf("Peer(%s) = %s, %v; want %s, true", y, p, ok, x)
	}
	if _, ok := l.Peer(z); ok {
		t.Errorf("Peer(%s) succeeded on a Link it is not in", z)
	}
	if !l.Has(x) || !l.Has(y) || l.Has(z) {
		t.Errorf("Has: got %v %v %v, want true true false", l.Has(x), l.Has(y), l.Has(z))
	}
}

func TestLinkJSON(t *testing.T) {
	l := mustLink(t, ifc("spine1", "Ethernet0"), ifc("leaf1", "Ethernet4"))
	data, err := json.Marshal(l)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	want := `{"a":{"device":"leaf1","name":"Ethernet4"},"b":{"device":"spine1","name":"Ethernet0"}}`
	if string(data) != want {
		t.Errorf("Marshal = %s, want %s", data, want)
	}

	// Ends in non-canonical order decode to the same Link.
	reversed := `{"a":{"device":"spine1","name":"Ethernet0"},"b":{"device":"leaf1","name":"Ethernet4"}}`
	var got model.Link
	if err := json.Unmarshal([]byte(reversed), &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got != l {
		t.Errorf("Unmarshal = %v, want %v", got, l)
	}

	for _, bad := range []string{
		`{"a":{"device":"leaf1","name":"Ethernet4"},"b":{"device":"leaf1","name":"Ethernet4"}}`,
		`{"a":{"device":"leaf1","name":"Ethernet4"}}`,
		`[]`,
	} {
		var l model.Link
		if err := json.Unmarshal([]byte(bad), &l); err == nil {
			t.Errorf("Unmarshal(%s) succeeded, want error", bad)
		}
	}
}
