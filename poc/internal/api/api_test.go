package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dtalayco/allium/poc/internal/api"
	"github.com/dtalayco/allium/poc/internal/discovery"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/fake"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/poller"
)

// The fake fixture: spine j connects to leaf i on spinej:Ethernet(4*(i-1))
// and leafi:Ethernet(4*(j-1)). Each leaf's Ethernet8 is uncabled.
const fixture = "../driver/fake/testdata/spine-leaf-2x4.yaml"

// source is an api.Source that serves a fixed Snapshot.
type source struct{ snap *poller.Snapshot }

func (s source) Latest() *poller.Snapshot { return s.snap }
func (s source) Next() <-chan struct{}    { return nil }

func ifc(dev, name string) model.InterfaceID {
	return model.InterfaceID{Device: model.DeviceID(dev), Name: name}
}

func link(t *testing.T, x, y model.InterfaceID) model.Link {
	t.Helper()
	l, err := model.NewLink(x, y)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// network returns the fake network and a poller over it, with the
// network's cabling as the Intended topology.
func network(t *testing.T) (*fake.Network, *poller.Poller) {
	t.Helper()
	n, err := fake.LoadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return n, newPoller(t, n, n.Cabling())
}

func newPoller(t *testing.T, n *fake.Network, intended *model.Topology) *poller.Poller {
	t.Helper()
	var drivers []driver.Driver
	for _, id := range n.Devices() {
		d, err := n.Driver(id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		drivers = append(drivers, d)
	}
	return poller.New(poller.Config{Drivers: drivers, Intended: intended})
}

// get serves GET path from src and returns the status and body.
func get(t *testing.T, src api.Source, method, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	api.New(api.Config{Source: src}).ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("%s %s: Content-Type = %q, want application/json", method, path, ct)
	}
	return rec.Code, rec.Body.String()
}

// getJSON serves GET path, checks for 200, and decodes the body into v.
func getJSON(t *testing.T, src api.Source, path string, v any) string {
	t.Helper()
	code, body := get(t, src, http.MethodGet, path)
	if code != http.StatusOK {
		t.Fatalf("GET %s: status %d, body %s", path, code, body)
	}
	if err := json.Unmarshal([]byte(body), v); err != nil {
		t.Fatalf("GET %s: decoding %s: %v", path, body, err)
	}
	return body
}

var endpoints = []string{"/api/v1/devices", "/api/v1/devices/leaf1", "/api/v1/links", "/api/v1/diff"}

func TestNoSnapshot(t *testing.T) {
	for _, src := range []source{
		{nil},
		{&poller.Snapshot{Seq: 1, Err: errors.New("pass 1: broken")}},
	} {
		for _, path := range endpoints {
			code, body := get(t, src, http.MethodGet, path)
			var e api.ErrorResponse
			if err := json.Unmarshal([]byte(body), &e); err != nil || e.Error == "" {
				t.Errorf("GET %s: body %s is not an ErrorResponse", path, body)
			}
			if code != http.StatusServiceUnavailable {
				t.Errorf("GET %s: status %d, want 503", path, code)
			}
		}
	}
}

func TestDevices(t *testing.T) {
	_, p := network(t)
	p.Poll(context.Background())
	var resp api.DevicesResponse
	getJSON(t, p, "/api/v1/devices", &resp)

	if resp.Seq != 1 || resp.PolledAt.IsZero() {
		t.Errorf("Meta = %+v, want seq 1 and a time", resp.Meta)
	}
	want := map[model.DeviceID][2]int{ // interfaces, links
		"leaf1": {3, 2}, "leaf2": {3, 2}, "leaf3": {3, 2}, "leaf4": {3, 2},
		"spine1": {4, 4}, "spine2": {4, 4},
	}
	if len(resp.Devices) != len(want) {
		t.Fatalf("got %d Devices, want %d: %+v", len(resp.Devices), len(want), resp.Devices)
	}
	for i, d := range resp.Devices {
		if i > 0 && resp.Devices[i-1].Name >= d.Name {
			t.Errorf("Devices not sorted: %s before %s", resp.Devices[i-1].Name, d.Name)
		}
		w := want[d.Name]
		if !d.Reachable || d.Error != "" || d.InterfaceCount != w[0] || d.LinkCount != w[1] {
			t.Errorf("%+v, want reachable with %d Interfaces and %d Links", d, w[0], w[1])
		}
	}
}

func TestDevicesUnreachable(t *testing.T) {
	n, p := network(t)
	if err := n.SetUnreachable("leaf1", true); err != nil {
		t.Fatal(err)
	}
	p.Poll(context.Background())
	var resp api.DevicesResponse
	getJSON(t, p, "/api/v1/devices", &resp)
	d := resp.Devices[0]
	if d.Name != "leaf1" || d.Reachable || !strings.Contains(d.Error, "unreachable") {
		t.Errorf("leaf1 = %+v, want unreachable with an error", d)
	}
	if d.InterfaceCount != 2 || d.LinkCount != 2 {
		t.Errorf("leaf1 = %+v, want the 2 Interfaces and 2 Links its neighbors report", d)
	}

	var dev api.DeviceResponse
	getJSON(t, p, "/api/v1/devices/leaf1", &dev)
	if len(dev.Interfaces) != 2 {
		t.Fatalf("leaf1 Interfaces = %+v, want 2", dev.Interfaces)
	}
	for _, f := range dev.Interfaces {
		if f.Oper != model.OperUnknown || f.Peer == nil {
			t.Errorf("leaf1 %+v, want unknown state and a peer", f)
		}
	}
	// The spines' one-sided reports name leaf1, so they are leaf1's
	// too.
	if len(dev.Inconsistencies) != 2 {
		t.Fatalf("leaf1 Inconsistencies = %+v, want the 2 one-sided reports naming it", dev.Inconsistencies)
	}
	for _, inc := range dev.Inconsistencies {
		if inc.Kind != discovery.OneSided || inc.Remote.Device != "leaf1" {
			t.Errorf("Inconsistency %+v, want one-sided naming leaf1", inc)
		}
	}
}

func TestDevice(t *testing.T) {
	n, p := network(t)
	down := link(t, ifc("leaf1", "Ethernet4"), ifc("spine2", "Ethernet0"))
	if err := n.SetLinkUp(down, false); err != nil {
		t.Fatal(err)
	}
	p.Poll(context.Background())
	var resp api.DeviceResponse
	body := getJSON(t, p, "/api/v1/devices/leaf1", &resp)

	if resp.Name != "leaf1" || !resp.Reachable || resp.InterfaceCount != 3 || resp.LinkCount != 1 {
		t.Errorf("summary = %+v", resp.DeviceSummary)
	}
	if len(resp.Interfaces) != 3 {
		t.Fatalf("Interfaces = %+v, want 3", resp.Interfaces)
	}
	e0, e4, e8 := resp.Interfaces[0], resp.Interfaces[1], resp.Interfaces[2]
	spine1 := ifc("spine1", "Ethernet0")
	if e0.Name != "Ethernet0" || e0.Oper != model.OperUp || e0.Admin != model.AdminUp ||
		e0.SpeedBps != 100_000_000_000 || e0.Peer == nil || *e0.Peer != spine1 ||
		e0.IntendedPeer == nil || *e0.IntendedPeer != spine1 {
		t.Errorf("Ethernet0 = %+v, want up, 100G, peer and intended peer %s", e0, spine1)
	}
	if e4.Name != "Ethernet4" || e4.Oper != model.OperDown || e4.Peer != nil ||
		e4.IntendedPeer == nil || *e4.IntendedPeer != ifc("spine2", "Ethernet0") {
		t.Errorf("Ethernet4 = %+v, want down, no peer, intended peer spine2:Ethernet0", e4)
	}
	if e8.Name != "Ethernet8" || e8.Peer != nil || e8.IntendedPeer != nil {
		t.Errorf("Ethernet8 = %+v, want no peer and no intended peer", e8)
	}
	if len(resp.Discrepancies) != 1 || resp.Discrepancies[0].Kind != intent.Down ||
		*resp.Discrepancies[0].Intended != down {
		t.Errorf("Discrepancies = %+v, want %v down", resp.Discrepancies, down)
	}
	if !strings.Contains(body, `"inconsistencies": [`) {
		t.Errorf("inconsistencies should be a list, even if empty: %s", body)
	}

	// spine1 has no Discrepancy: the down Link is on spine2.
	getJSON(t, p, "/api/v1/devices/spine1", &resp)
	if len(resp.Discrepancies) != 0 {
		t.Errorf("spine1 Discrepancies = %+v, want none", resp.Discrepancies)
	}
}

func TestDeviceInconsistencies(t *testing.T) {
	n, p := network(t)
	// leaf1 stops reporting its spine2 neighbor: spine2's claim is
	// one-sided.
	if err := n.HideNeighbor(ifc("leaf1", "Ethernet4")); err != nil {
		t.Fatal(err)
	}
	p.Poll(context.Background())
	var resp api.DeviceResponse
	getJSON(t, p, "/api/v1/devices/spine2", &resp)
	if len(resp.Inconsistencies) != 1 || resp.Inconsistencies[0].Kind != discovery.OneSided ||
		resp.Inconsistencies[0].Local != ifc("spine2", "Ethernet0") {
		t.Errorf("spine2 Inconsistencies = %+v, want one-sided on spine2:Ethernet0", resp.Inconsistencies)
	}
	// leaf1 is the remote end of spine2's report, so it sees it too.
	getJSON(t, p, "/api/v1/devices/leaf1", &resp)
	if len(resp.Inconsistencies) != 1 || resp.Inconsistencies[0].Remote != ifc("leaf1", "Ethernet4") {
		t.Errorf("leaf1 Inconsistencies = %+v, want spine2's one-sided report naming leaf1:Ethernet4", resp.Inconsistencies)
	}
	getJSON(t, p, "/api/v1/devices/spine1", &resp)
	if len(resp.Inconsistencies) != 0 {
		t.Errorf("spine1 Inconsistencies = %+v, want none", resp.Inconsistencies)
	}
}

func TestDeviceNotFound(t *testing.T) {
	_, p := network(t)
	p.Poll(context.Background())
	code, body := get(t, p, http.MethodGet, "/api/v1/devices/host1")
	if code != http.StatusNotFound || !strings.Contains(body, "host1") {
		t.Errorf("status %d, body %s; want 404 naming host1", code, body)
	}
}

func TestLinks(t *testing.T) {
	n, err := fake.LoadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	// Intend only one of the cabled Links.
	intended := model.NewTopology()
	l1 := link(t, ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0"))
	for _, end := range l1.Ends() {
		_ = intended.AddDevice(end.Device)
		if err := intended.AddInterface(end); err != nil {
			t.Fatal(err)
		}
	}
	if err := intended.AddLink(l1); err != nil {
		t.Fatal(err)
	}
	p := newPoller(t, n, intended)
	p.Poll(context.Background())

	var resp api.LinksResponse
	body := getJSON(t, p, "/api/v1/links", &resp)
	if len(resp.Links) != 8 {
		t.Fatalf("got %d Links, want 8: %+v", len(resp.Links), resp.Links)
	}
	for _, l := range resp.Links {
		got := link(t, l.A, l.B)
		if got.A() != l.A {
			t.Errorf("Link %v not in canonical order", l)
		}
		if l.Intended != (got == l1) {
			t.Errorf("%v: intended = %v", got, l.Intended)
		}
	}
	if !strings.Contains(body, `"inconsistencies": []`) {
		t.Errorf("want an empty inconsistencies list: %s", body)
	}
}

func TestDiff(t *testing.T) {
	n, p := network(t)
	if err := n.SetUnreachable("leaf1", true); err != nil {
		t.Fatal(err)
	}
	down := link(t, ifc("leaf2", "Ethernet0"), ifc("spine1", "Ethernet4"))
	if err := n.SetLinkUp(down, false); err != nil {
		t.Fatal(err)
	}
	p.Poll(context.Background())
	var resp api.DiffResponse
	getJSON(t, p, "/api/v1/diff", &resp)

	if !resp.Intended {
		t.Error("Intended = false, want true")
	}
	if len(resp.Errors) != 1 || !strings.Contains(resp.Errors["leaf1"], "unreachable") {
		t.Errorf("Errors = %v, want leaf1 unreachable", resp.Errors)
	}
	// leaf1's Links are one-sided from each spine.
	if len(resp.Inconsistencies) != 2 {
		t.Errorf("Inconsistencies = %+v, want 2 one-sided", resp.Inconsistencies)
	}
	for _, inc := range resp.Inconsistencies {
		if inc.Kind != discovery.OneSided || inc.Remote.Device != "leaf1" {
			t.Errorf("Inconsistency %+v, want one-sided naming leaf1", inc)
		}
	}
	if len(resp.Discrepancies) != 1 || resp.Discrepancies[0].Kind != intent.Down ||
		*resp.Discrepancies[0].Intended != down {
		t.Errorf("Discrepancies = %+v, want %v down", resp.Discrepancies, down)
	}
}

func TestDiffHealthy(t *testing.T) {
	_, p := network(t)
	p.Poll(context.Background())
	var resp api.DiffResponse
	body := getJSON(t, p, "/api/v1/diff", &resp)
	for _, want := range []string{`"errors": {}`, `"inconsistencies": []`, `"discrepancies": []`} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s: %s", want, body)
		}
	}
}

func TestDiffNoIntended(t *testing.T) {
	n, err := fake.LoadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	p := newPoller(t, n, nil)
	p.Poll(context.Background())
	var resp api.DiffResponse
	getJSON(t, p, "/api/v1/diff", &resp)
	if resp.Intended || len(resp.Discrepancies) != 0 {
		t.Errorf("Intended = %v, Discrepancies = %+v; want false and none", resp.Intended, resp.Discrepancies)
	}
	var links api.LinksResponse
	getJSON(t, p, "/api/v1/links", &links)
	for _, l := range links.Links {
		if l.Intended {
			t.Errorf("Link %+v intended, with no Intended topology", l)
		}
	}
}

func TestBadRequests(t *testing.T) {
	_, p := network(t)
	p.Poll(context.Background())
	tests := []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/api/v1/nope", http.StatusNotFound},
		{http.MethodGet, "/api/v2/devices", http.StatusNotFound},
		{http.MethodPost, "/api/v1/devices", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/v1/devices/leaf1", http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		code, body := get(t, p, tt.method, tt.path)
		var e api.ErrorResponse
		if code != tt.want || json.Unmarshal([]byte(body), &e) != nil || e.Error == "" {
			t.Errorf("%s %s: status %d, body %s; want %d and an ErrorResponse", tt.method, tt.path, code, body, tt.want)
		}
	}
}

const attachmentsYAML = `
topology:
  switches:
    spine1:
      ports:
        Ethernet0: {}
    leaf1:
      ports:
        Ethernet0: {}
        Ethernet8: {}
  hosts:
    host1:
      ports:
        Ethernet0: {}
  links:
    - endpoints:
        - device: spine1-linux
          port: Ethernet0
        - device: leaf1
          port: Ethernet0
    - endpoints:
        - device: leaf1
          port: Ethernet8
        - device: host1
          port: Ethernet0
`

func TestAttachments(t *testing.T) {
	lab, err := intent.ParseSonicLab([]byte(attachmentsYAML))
	if err != nil {
		t.Fatal(err)
	}
	var resp api.AttachmentsResponse
	getAttachments(t, lab, &resp)

	if len(resp.Attachments) != 1 {
		t.Fatalf("got %d attachments, want 1: %+v", len(resp.Attachments), resp.Attachments)
	}
	a := resp.Attachments[0]
	if a.Device != "host1" {
		t.Errorf("Device = %q, want host1", a.Device)
	}
	if a.Via.Device != "leaf1" || a.Via.Name != "Ethernet8" {
		t.Errorf("Via = %s, want leaf1:Ethernet8", a.Via)
	}
}

func TestAttachmentsNone(t *testing.T) {
	// No Intended topology: the endpoint is still 200, with an empty
	// list. It is not gated on a pass.
	var resp api.AttachmentsResponse
	getAttachments(t, nil, &resp)
	if len(resp.Attachments) != 0 {
		t.Errorf("got %d attachments, want 0: %+v", len(resp.Attachments), resp.Attachments)
	}
}

// getAttachments serves GET /api/v1/attachments from a server built
// with the given Intended (nil for none), checks 200 and decodes.
func getAttachments(t *testing.T, lab *intent.SonicLab, v any) {
	t.Helper()
	rec := httptest.NewRecorder()
	api.New(api.Config{Source: source{nil}, Intended: lab}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/attachments", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/attachments: status %d, body %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body.String(), err)
	}
}
