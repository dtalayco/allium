package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dtalayco/allium/poc/internal/api"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/fake"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// The Virtual Network endpoints against the fake Driver (issue
// #48): create stores the Intended State and previews the plan,
// apply writes it through the Driver and verifies what landed,
// delete previews the reverse, and a separate apply removes.
// Validation errors come back as the plan package states them.

// vnetNet is a fake network with the store and Drivers the API needs.
type vnetNet struct {
	n     *fake.Network
	store *vnet.Store
}

func newVNetNet(t *testing.T) *vnetNet {
	t.Helper()
	n, _ := network(t)
	return &vnetNet{n: n, store: vnet.NewStore()}
}

// server serves the API over the fake network. It does not Run: the
// handlers publish the events these tests read, and nothing needs a
// poll.
func (vn *vnetNet) server(t *testing.T) *httptest.Server {
	t.Helper()
	s := api.New(api.Config{
		Source:   source{},
		Intended: &intent.SonicLab{Topology: vn.n.Cabling()},
		VNet:     vn.store,
		Drivers:  vn.drivers(),
		Logger:   slog.New(slog.DiscardHandler),
	})
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv
}

func (vn *vnetNet) drivers() func(model.DeviceID) (driver.Driver, bool) {
	return func(id model.DeviceID) (driver.Driver, bool) {
		d, err := vn.n.Driver(id)
		if err != nil {
			return nil, false
		}
		return d, true
	}
}

// createBlue is the request body of the scenario's create: VLAN ID 0
// allocates, the gateway is the lab's.
type createBlue struct {
	Name    string              `json:"name"`
	Device  string              `json:"device"`
	Members []model.InterfaceID `json:"members"`
	Gateway string              `json:"gateway"`
	VLANID  int                 `json:"vlan_id"`
}

func blueCreate() createBlue {
	return createBlue{
		Name:    "blue",
		Device:  "leaf1",
		Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")},
		Gateway: "10.1.100.1/24",
	}
}

func postJSON(t *testing.T, srv *httptest.Server, path string, body any) *http.Response {
	t.Helper()
	var resp *http.Response
	var err error
	// The write path requires the JSON content type on a create with
	// a body (review round 1, F5); a bodyless POST (apply) needs no
	// type, and no Origin means a non-browser client.
	if body == nil {
		resp, err = srv.Client().Post(srv.URL+path, http.MethodPost, nil)
	} else {
		b, merr := json.Marshal(body)
		if merr != nil {
			t.Fatal(merr)
		}
		req, rerr := http.NewRequest(http.MethodPost, srv.URL+path, bytes.NewReader(b))
		if rerr != nil {
			t.Fatal(rerr)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err = srv.Client().Do(req)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func deleteJSON(t *testing.T, srv *httptest.Server, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func decode[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func wantStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	if resp.StatusCode != want {
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		t.Fatalf("status %d, want %d: %v", resp.StatusCode, want, body)
	}
}

func stepKinds(plan vnet.Plan) []vnet.StepKind {
	out := make([]vnet.StepKind, 0, len(plan.Steps))
	for _, s := range plan.Steps {
		out = append(out, s.Kind)
	}
	return out
}

func TestVNetCreatePreviewThenApplyThenDelete(t *testing.T) {
	vn := newVNetNet(t)
	if err := vn.n.SetAddresses(ifc("leaf1", "Ethernet8"), "10.1.1.1/24"); err != nil {
		t.Fatal(err)
	}
	srv := vn.server(t)

	// Create: stored with an allocated VLAN, the plan previews in
	// the proved order, and nothing has been written.
	resp := postJSON(t, srv, "/api/v1/virtual-networks", blueCreate())
	wantStatus(t, resp, http.StatusCreated)
	created := decode[api.VNetCreateResponse](t, resp)
	if created.VirtualNetwork.VLANID != model.MinVLANID {
		t.Errorf("stored VLAN ID = %d, want the allocated %d", created.VirtualNetwork.VLANID, model.MinVLANID)
	}
	want := []vnet.StepKind{vnet.StepRemoveAddress, vnet.StepCreateVLAN, vnet.StepAddMember, vnet.StepAddGateway}
	if kinds := stepKinds(created.Plan); !equalKinds(kinds, want) {
		t.Errorf("create plan = %v, want %v", kinds, want)
	}
	if s := created.Plan.Steps[0]; s.Prefix != "10.1.1.1/24" {
		t.Errorf("first step's prefix = %q, want the address the port held", s.Prefix)
	}

	// The list and the get show it pending, with the plan waiting.
	list := decode[api.VNetListResponse](t, mustGet(t, srv, "/api/v1/virtual-networks"))
	if len(list.VirtualNetworks) != 1 || list.VirtualNetworks[0].Status != vnet.StatusPending {
		t.Fatalf("list = %+v, want one pending network", list.VirtualNetworks)
	}
	got := decode[api.VNetResponse](t, mustGet(t, srv, "/api/v1/virtual-networks/blue"))
	if got.Plan == nil || len(got.Results) != 0 {
		t.Errorf("get: plan = %v, results = %v, want the plan and no results", got.Plan, got.Results)
	}

	// Apply: every step lands, and the verification says applied.
	resp = postJSON(t, srv, "/api/v1/virtual-networks/blue/apply", nil)
	wantStatus(t, resp, http.StatusOK)
	applied := decode[api.VNetApplyResponse](t, resp)
	if applied.Removed || len(applied.Results) != len(want) {
		t.Fatalf("apply = %+v, want %d results", applied, len(want))
	}
	for _, r := range applied.Results {
		if !r.OK || r.Err != "" {
			t.Errorf("step %s: ok=%v err=%q", r.Step.Kind, r.OK, r.Err)
		}
	}
	if applied.Status != vnet.StatusApplied || len(applied.Diffs) != 0 {
		t.Errorf("apply status = %s with %d diffs, want applied with none", applied.Status, len(applied.Diffs))
	}

	// Delete: the reverse plan, and the network stays until applied.
	resp = deleteJSON(t, srv, "/api/v1/virtual-networks/blue")
	wantStatus(t, resp, http.StatusOK)
	deleted := decode[api.VNetDeleteResponse](t, resp)
	want = []vnet.StepKind{vnet.StepRemoveGateway, vnet.StepRemoveMember, vnet.StepDeleteVLAN, vnet.StepRestoreAddress}
	if kinds := stepKinds(deleted.Plan); !equalKinds(kinds, want) {
		t.Errorf("delete plan = %v, want %v", kinds, want)
	}
	list = decode[api.VNetListResponse](t, mustGet(t, srv, "/api/v1/virtual-networks"))
	if len(list.VirtualNetworks) != 1 {
		t.Fatalf("list after delete preview = %+v, want the network still there", list.VirtualNetworks)
	}

	// The apply removes it, and the address is back on the port.
	resp = postJSON(t, srv, "/api/v1/virtual-networks/blue/apply", nil)
	wantStatus(t, resp, http.StatusOK)
	removed := decode[api.VNetApplyResponse](t, resp)
	if !removed.Removed {
		t.Errorf("apply of the delete = %+v, want removed", removed)
	}
	list = decode[api.VNetListResponse](t, mustGet(t, srv, "/api/v1/virtual-networks"))
	if len(list.VirtualNetworks) != 0 {
		t.Fatalf("list after the applied delete = %+v, want empty", list.VirtualNetworks)
	}
	d, ok := vn.drivers()("leaf1")
	if !ok {
		t.Fatal("no driver for leaf1")
	}
	addrs, err := d.Addresses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ps := addrs["Ethernet8"]; len(ps) != 1 || ps[0] != "10.1.1.1/24" {
		t.Errorf("after the delete Ethernet8 holds %v, want 10.1.1.1/24 back", ps)
	}
}

func TestVNetCreateValidation(t *testing.T) {
	tests := []struct {
		what   string
		body   createBlue
		status int
		why    string
	}{
		{"empty name", createBlue{Name: "", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}}, http.StatusBadRequest, "empty name"},
		{"no members", createBlue{Name: "blue", Device: "leaf1"}, http.StatusBadRequest, "no members"},
		{"fabric member", createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet0")}}, http.StatusBadRequest, "fabric Link"},
		{"unknown member", createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet99")}}, http.StatusBadRequest, "not in the Intended topology"},
		{"other device's member", createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf2", "Ethernet8")}}, http.StatusBadRequest, "one Device"},
		{"gateway outside 10/8", createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}, Gateway: "192.168.1.1/24"}, http.StatusBadRequest, "outside 10.0.0.0/8"},
		{"bad VLAN ID", createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}, VLANID: 5000}, http.StatusBadRequest, "VLAN ID 5000"},
		{"VLAN 1", createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}, VLANID: 1}, http.StatusBadRequest, "want 2..4094"},
		{"unknown device", createBlue{Name: "blue", Device: "leaf9", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}}, http.StatusServiceUnavailable, "no Driver"},
		{"name too long", createBlue{Name: strings.Repeat("x", 65), Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}}, http.StatusBadRequest, "limit is 64"},
		{"name with a slash", createBlue{Name: "a/b", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}}, http.StatusBadRequest, "URL path segment"},
		{"member listed twice", createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8"), ifc("leaf1", "Ethernet8")}}, http.StatusBadRequest, "twice"},
	}
	vn := newVNetNet(t)
	srv := vn.server(t)
	for _, tc := range tests {
		t.Run(tc.what, func(t *testing.T) {
			resp := postJSON(t, srv, "/api/v1/virtual-networks", tc.body)
			wantStatus(t, resp, tc.status)
			var errResp api.ErrorResponse
			_ = json.NewDecoder(resp.Body).Decode(&errResp)
			if !strings.Contains(errResp.Error, tc.why) {
				t.Errorf("error %q does not say %q", errResp.Error, tc.why)
			}
		})
	}

	// A gateway that overlaps an address the port holds is refused.
	if err := vn.n.SetAddresses(ifc("leaf1", "Ethernet8"), "10.1.100.5/24"); err != nil {
		t.Fatal(err)
	}
	resp := postJSON(t, srv, "/api/v1/virtual-networks", blueCreate())
	wantStatus(t, resp, http.StatusBadRequest)

	// The same name twice is a conflict; VLAN IDs allocate around
	// what is taken. The gateways move off the seeded subnet so the
	// overlap check above is what stands in the way, not this.
	overlap := blueCreate()
	overlap.Name = "overlap"
	overlap.Gateway = "10.2.0.1/24"
	resp = postJSON(t, srv, "/api/v1/virtual-networks", overlap)
	wantStatus(t, resp, http.StatusCreated)
	resp = postJSON(t, srv, "/api/v1/virtual-networks", overlap)
	wantStatus(t, resp, http.StatusConflict)

	// VLAN IDs allocate per Device: "overlap" holds 2 on leaf1, so
	// this one on leaf2 still lands on 2. (A member another network
	// holds, and an explicitly taken VLAN ID, are their own refusals:
	// TestVNetCreateMemberTaken and the precondition property cover
	// them — the fixture gives each leaf one host-facing port.)
	taken := blueCreate()
	taken.Name = "taken"
	taken.Device = "leaf2"
	taken.Members = []model.InterfaceID{ifc("leaf2", "Ethernet8")}
	taken.Gateway = "10.3.0.1/24"
	resp = postJSON(t, srv, "/api/v1/virtual-networks", taken)
	wantStatus(t, resp, http.StatusCreated)
	var stored api.VNetCreateResponse
	_ = json.NewDecoder(resp.Body).Decode(&stored)
	if stored.VirtualNetwork.VLANID != 2 {
		t.Errorf("leaf2 allocated VLAN %d, want 2: leaf1's 2 is another Device's", stored.VirtualNetwork.VLANID)
	}
}

func TestVNetApplyStopsAtAFailedStep(t *testing.T) {
	vn := newVNetNet(t)
	if err := vn.n.SetAddresses(ifc("leaf1", "Ethernet8"), "10.1.1.1/24"); err != nil {
		t.Fatal(err)
	}
	srv := vn.server(t)
	resp := postJSON(t, srv, "/api/v1/virtual-networks", blueCreate())
	wantStatus(t, resp, http.StatusCreated)

	// The switch fails the member step: the steps before it landed,
	// the failure is reported, and nothing after it was attempted.
	vn.n.ApplyHook = func(s vnet.Step) error {
		if s.Kind == vnet.StepAddMember {
			return errors.New("injected failure")
		}
		return nil
	}
	resp = postJSON(t, srv, "/api/v1/virtual-networks/blue/apply", nil)
	wantStatus(t, resp, http.StatusOK)
	applied := decode[api.VNetApplyResponse](t, resp)
	if len(applied.Results) != 3 {
		t.Fatalf("apply reported %d results, want 3 (2 landed + the failure)", len(applied.Results))
	}
	if !applied.Results[0].OK || !applied.Results[1].OK {
		t.Errorf("steps before the failure: %+v, want them landed", applied.Results[:2])
	}
	if applied.Results[2].OK || !strings.Contains(applied.Results[2].Err, "injected failure") {
		t.Errorf("failing step = %+v, want the injected failure", applied.Results[2])
	}
	if applied.Status != vnet.StatusPartiallyApplied {
		t.Errorf("status = %s, want partially-applied", applied.Status)
	}
	if len(applied.Diffs) == 0 {
		t.Error("partially-applied carries no diffs")
	}

	// The plan was consumed: a second apply has nothing to do.
	resp = postJSON(t, srv, "/api/v1/virtual-networks/blue/apply", nil)
	wantStatus(t, resp, http.StatusConflict)

	// The delete still works: its steps are not the failing kind.
	vn.n.ApplyHook = nil
	resp = deleteJSON(t, srv, "/api/v1/virtual-networks/blue")
	wantStatus(t, resp, http.StatusOK)
	resp = postJSON(t, srv, "/api/v1/virtual-networks/blue/apply", nil)
	wantStatus(t, resp, http.StatusOK)
	removed := decode[api.VNetApplyResponse](t, resp)
	if !removed.Removed {
		t.Errorf("delete apply = %+v, want removed", removed)
	}
}

func TestVNetEventsOnStatusChange(t *testing.T) {
	vn := newVNetNet(t)
	srv := vn.server(t)
	st := connect(t, srv)

	resp := postJSON(t, srv, "/api/v1/virtual-networks", blueCreate())
	wantStatus(t, resp, http.StatusCreated)
	resp = postJSON(t, srv, "/api/v1/virtual-networks/blue/apply", nil)
	wantStatus(t, resp, http.StatusOK)

	var ev api.VNetEvent
	if err := json.Unmarshal([]byte(st.next(t, api.EventVNet).data), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Name != "blue" || ev.Status != vnet.StatusApplied {
		t.Errorf("event = %+v, want blue applied", ev)
	}

	resp = deleteJSON(t, srv, "/api/v1/virtual-networks/blue")
	wantStatus(t, resp, http.StatusOK)
	resp = postJSON(t, srv, "/api/v1/virtual-networks/blue/apply", nil)
	wantStatus(t, resp, http.StatusOK)
	if err := json.Unmarshal([]byte(st.next(t, api.EventVNet).data), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Name != "blue" || ev.Status != vnet.Status("deleted") {
		t.Errorf("event = %+v, want blue deleted", ev)
	}
}

// mustGet GETs path and checks the status.
func mustGet(t *testing.T, srv *httptest.Server, path string) *http.Response {
	t.Helper()
	resp, err := srv.Client().Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d", path, resp.StatusCode)
	}
	return resp
}

func equalKinds(got, want []vnet.StepKind) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// TestVNetCreateMemberTaken: a member another network already holds
// is refused (review round 1, F4) — the second membership would
// half-apply, and deleting the first would put an address back on a
// port that is still a member.
func TestVNetCreateMemberTaken(t *testing.T) {
	vn := newVNetNet(t)
	srv := vn.server(t)
	resp := postJSON(t, srv, "/api/v1/virtual-networks", createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}, Gateway: "10.1.100.1/24"})
	wantStatus(t, resp, http.StatusCreated)
	resp = postJSON(t, srv, "/api/v1/virtual-networks", createBlue{Name: "red", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}})
	wantStatus(t, resp, http.StatusBadRequest)
	var errResp api.ErrorResponse
	_ = json.NewDecoder(resp.Body).Decode(&errResp)
	if !strings.Contains(errResp.Error, "already belongs to") {
		t.Errorf("error %q does not name the holder", errResp.Error)
	}
}

// TestVNetWriteGuards: the write path refuses a foreign Origin (403)
// and a create without the JSON content type (415) — a cross-site
// page cannot reach the switch with a simple request (review round
// 1, F5). Requests without an Origin (curl, the lab scripts) pass.
func TestVNetWriteGuards(t *testing.T) {
	vn := newVNetNet(t)
	srv := vn.server(t)

	t.Run("foreign origin on create", func(t *testing.T) {
		b, _ := json.Marshal(createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}})
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/virtual-networks", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://evil.example")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		wantStatus(t, resp, http.StatusForbidden)
	})

	t.Run("foreign origin on apply", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/virtual-networks/blue/apply", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "https://evil.example")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		wantStatus(t, resp, http.StatusForbidden)
	})

	t.Run("create without the JSON content type", func(t *testing.T) {
		b, _ := json.Marshal(createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}})
		resp, err := srv.Client().Post(srv.URL+"/api/v1/virtual-networks", http.MethodPost, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		wantStatus(t, resp, http.StatusUnsupportedMediaType)
	})

	// The guards did not store anything.
	list := decode[api.VNetListResponse](t, mustGet(t, srv, "/api/v1/virtual-networks"))
	if len(list.VirtualNetworks) != 0 {
		t.Errorf("the guarded requests stored %d networks", len(list.VirtualNetworks))
	}
}

// TestVNetDeleteNeverApplied: a network whose apply never reached
// the switch has nothing on it (review round 2, F5): its delete is a
// plan of zero steps whose apply only drops it from the list — no
// switch write for state that never stood.
func TestVNetDeleteNeverApplied(t *testing.T) {
	vn := newVNetNet(t)
	srv := vn.server(t)
	resp := postJSON(t, srv, "/api/v1/virtual-networks", createBlue{Name: "red", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}})
	wantStatus(t, resp, http.StatusCreated)

	resp = deleteJSON(t, srv, "/api/v1/virtual-networks/red")
	wantStatus(t, resp, http.StatusOK)
	var del api.VNetDeleteResponse
	_ = json.NewDecoder(resp.Body).Decode(&del)
	if len(del.Plan.Steps) != 0 {
		t.Errorf("the delete plan carries %d steps, want zero: the switch holds nothing", len(del.Plan.Steps))
	}

	// The apply drops it: removed, and the list is empty. The port
	// never lost an address, so none comes back.
	resp = postJSON(t, srv, "/api/v1/virtual-networks/red/apply", nil)
	wantStatus(t, resp, http.StatusOK)
	var applied api.VNetApplyResponse
	_ = json.NewDecoder(resp.Body).Decode(&applied)
	if !applied.Removed {
		t.Error("applying the zero-step delete did not remove the network")
	}
	list := decode[api.VNetListResponse](t, mustGet(t, srv, "/api/v1/virtual-networks"))
	if len(list.VirtualNetworks) != 0 {
		t.Errorf("the list still holds %d networks", len(list.VirtualNetworks))
	}

	// A network that did reach the switch keeps the full plan.
	resp = postJSON(t, srv, "/api/v1/virtual-networks", createBlue{Name: "blue", Device: "leaf1", Members: []model.InterfaceID{ifc("leaf1", "Ethernet8")}, Gateway: "10.1.100.1/24"})
	wantStatus(t, resp, http.StatusCreated)
	resp = postJSON(t, srv, "/api/v1/virtual-networks/blue/apply", nil)
	wantStatus(t, resp, http.StatusOK)
	resp = deleteJSON(t, srv, "/api/v1/virtual-networks/blue")
	wantStatus(t, resp, http.StatusOK)
	_ = json.NewDecoder(resp.Body).Decode(&del)
	if len(del.Plan.Steps) == 0 {
		t.Error("an applied network's delete carries no steps, want the full reverse plan")
	}
}

// TestVNetCreateOversizedBody: a body past the cap is 413, not a
// generic 400 (review round 2, F9).
func TestVNetCreateOversizedBody(t *testing.T) {
	vn := newVNetNet(t)
	srv := vn.server(t)
	body := `{"name":"` + strings.Repeat("x", 70<<10) + `"}`
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/virtual-networks", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	wantStatus(t, resp, http.StatusRequestEntityTooLarge)
}
