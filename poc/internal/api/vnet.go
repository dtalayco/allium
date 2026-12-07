package api

// The Virtual Network endpoints (issue #48): the POC's first write
// path. Create stores the Intended State and returns the plan
// without applying; apply writes the pending plan through the
// Device's Driver; delete returns the delete plan, and a separate
// apply removes the network. Status changes go on the event stream
// as "vnet" events, and every topology pass re-reads each network's
// Device (verify.go in internal/vnet does the comparison).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// EventVNet is sent when a Virtual Network's status changes, and
// once more with status "deleted" when an applied delete removes it.
const EventVNet = "vnet"

// eventStatusDeleted is the status a vnet event carries when the
// network it named was removed. It is not a Store status: a removed
// network has no entry to hold one.
const eventStatusDeleted = vnet.Status("deleted")

// VNetEvent is the data of a vnet event: the network whose status
// changed, the new status, and the differences that earned it.
type VNetEvent struct {
	Time   time.Time   `json:"time"`
	Name   string      `json:"name"`
	Status vnet.Status `json:"status"`
	Diffs  []vnet.Diff `json:"diffs"`
}

// StepResult is one plan step's outcome in an API response. The
// Driver's vnet.StepResult carries an error value; the API says the
// error as text, because JSON cannot carry a Go error.
type StepResult struct {
	Step vnet.Step `json:"step"`
	OK   bool      `json:"ok"`
	Err  string    `json:"error,omitempty"`
}

// apiResults renders the Driver's per-step results for a response.
func apiResults(results []vnet.StepResult) []StepResult {
	out := make([]StepResult, 0, len(results))
	for _, r := range results {
		sr := StepResult{Step: r.Step, OK: r.OK}
		if r.Err != nil {
			sr.Err = r.Err.Error()
		}
		out = append(out, sr)
	}
	return out
}

// VNetSummary is one Virtual Network in GET /virtual-networks: its
// Intended State and its latest verification.
type VNetSummary struct {
	VirtualNetwork model.VirtualNetwork `json:"virtual_network"`
	Status         vnet.Status          `json:"status"`
	Diffs          []vnet.Diff          `json:"diffs"`
}

// VNetListResponse is the body of GET /virtual-networks.
type VNetListResponse struct {
	VirtualNetworks []VNetSummary `json:"virtual_networks"`
}

// VNetResponse is the body of GET /virtual-networks/{name}.
type VNetResponse struct {
	VirtualNetwork model.VirtualNetwork `json:"virtual_network"`
	Status         vnet.Status          `json:"status"`
	Diffs          []vnet.Diff          `json:"diffs"`

	// Plan is the plan waiting for apply: the create's before its
	// apply, the delete's before its apply. Null when nothing waits.
	Plan *vnet.Plan `json:"plan"`

	// PendingDelete says the waiting plan is the delete: applying it
	// removes the network. A network whose apply never reached the
	// switch gets a plan of zero steps — there is nothing on it to
	// take down (review round 2, F5).
	PendingDelete bool `json:"pending_delete"`

	// Results is the last apply that reached the switch's per-step
	// results. Null before the first.
	Results []StepResult `json:"results"`

	// ApplyErr is why the last apply attempt never reached the
	// switch; the plan then still waits, ready to retry.
	ApplyErr string `json:"apply_error,omitempty"`

	// VerifyError is why the latest verification could not read the
	// switch; the status then holds from the last one that could.
	VerifyError string `json:"verify_error,omitempty"`

	UpdatedAt time.Time `json:"updated_at"`
}

// createVNetRequest is the body of POST /virtual-networks. VLANID 0
// allocates the smallest free ID on the Device.
type createVNetRequest struct {
	Name    string              `json:"name"`
	Device  model.DeviceID      `json:"device"`
	VLANID  int                 `json:"vlan_id"`
	Gateway string              `json:"gateway"`
	Members []model.InterfaceID `json:"members"`
}

// VNetCreateResponse is the body of POST /virtual-networks: what was
// stored, and the plan waiting for apply.
type VNetCreateResponse struct {
	VirtualNetwork model.VirtualNetwork `json:"virtual_network"`
	Plan           vnet.Plan            `json:"plan"`
}

// VNetDeleteResponse is the body of DELETE /virtual-networks/{name}:
// the plan whose apply removes the network. The network stays in the
// list until that apply lands.
type VNetDeleteResponse struct {
	VirtualNetwork model.VirtualNetwork `json:"virtual_network"`
	Plan           vnet.Plan            `json:"plan"`
}

// VNetApplyResponse is the body of POST /virtual-networks/{name}/apply.
type VNetApplyResponse struct {
	// Removed is true when the applied plan was the delete and it
	// landed whole: the network is gone from the list.
	Removed bool `json:"removed"`

	VirtualNetwork model.VirtualNetwork `json:"virtual_network"`
	Results        []StepResult         `json:"results"`

	// Status and Diffs are after the apply's verification. Absent
	// when removed, or when the verification could not read the
	// switch (VerifyError says why).
	Status vnet.Status `json:"status,omitempty"`
	Diffs  []vnet.Diff `json:"diffs"`

	VerifyError string `json:"verify_error,omitempty"`
}

// vnetList serves GET /virtual-networks.
func (s *Server) vnetList(w http.ResponseWriter, _ *http.Request) {
	resp := VNetListResponse{VirtualNetworks: []VNetSummary{}}
	for _, e := range s.vnet.List() {
		resp.VirtualNetworks = append(resp.VirtualNetworks, VNetSummary{
			VirtualNetwork: e.VN,
			Status:         e.Status,
			Diffs:          nonNil(e.Diffs),
		})
	}
	s.write(w, http.StatusOK, resp)
}

// vnetGet serves GET /virtual-networks/{name}.
func (s *Server) vnetGet(w http.ResponseWriter, r *http.Request) {
	e, ok := s.vnet.Get(r.PathValue("name"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "no Virtual Network named "+r.PathValue("name"))
		return
	}
	s.write(w, http.StatusOK, vnetResponse(e))
}

func vnetResponse(e vnet.Entry) VNetResponse {
	return VNetResponse{
		VirtualNetwork: e.VN,
		Status:         e.Status,
		Diffs:          nonNil(e.Diffs),
		Plan:           e.Pending,
		PendingDelete:  e.PendingDelete,
		Results:        apiResults(e.Results),
		ApplyErr:       e.ApplyErr,
		VerifyError:    e.VerifyErr,
		UpdatedAt:      e.UpdatedAt,
	}
}

// vnetCreate serves POST /virtual-networks. It stores the Intended
// State and returns the plan; nothing is written to the switch until
// apply.
func (s *Server) vnetCreate(w http.ResponseWriter, r *http.Request) {
	if s.intended == nil {
		s.writeError(w, http.StatusServiceUnavailable, "the controller has no Intended topology")
		return
	}
	if !s.sameOrigin(w, r) {
		return
	}
	// A cross-site page cannot reach the write path with a simple
	// request (review round 1, F5): a no-cors POST carries no JSON
	// content type, and a form body is not JSON either.
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		s.writeError(w, http.StatusUnsupportedMediaType, "the request must carry Content-Type: application/json")
		return
	}
	// The body is small data: cap it before decoding (F12).
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req createVNetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		// An oversized body is its own code (review round 2, F9).
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			s.writeError(w, http.StatusRequestEntityTooLarge, "request body exceeds 64 KiB")
			return
		}
		s.writeError(w, http.StatusBadRequest, "request body: "+err.Error())
		return
	}
	vn := model.VirtualNetwork{
		Name:    req.Name,
		Device:  req.Device,
		VLANID:  req.VLANID,
		Gateway: req.Gateway,
		Members: req.Members,
	}
	if _, ok := s.vnet.Get(vn.Name); ok {
		s.writeError(w, http.StatusConflict, "a Virtual Network named "+vn.Name+" already exists")
		return
	}
	d, ok := s.cfg.Drivers(vn.Device)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "no Driver for "+string(vn.Device))
		return
	}
	// The addresses the member ports hold today: the plan's first
	// steps take them, and the validation refuses a gateway that
	// overlaps one.
	addrs, err := d.Addresses(r.Context())
	if err != nil {
		s.writeError(w, http.StatusBadGateway, "reading "+string(vn.Device)+"'s addresses: "+err.Error())
		return
	}
	current := map[model.InterfaceID][]string{}
	for name, prefixes := range addrs {
		current[model.InterfaceID{Device: vn.Device, Name: name}] = prefixes
	}
	others := []model.VirtualNetwork{}
	for _, e := range s.vnet.List() {
		if e.VN.Name != vn.Name {
			others = append(others, e.VN)
		}
	}
	stored, plan, err := vnet.CreatePlan(vn, others, s.intended.Topology, current, s.intended.Hosts)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The name and the VLAN are checked against the store under one
	// lock (F9): two creates racing here cannot both land.
	if err := s.vnet.Create(vnet.Entry{VN: stored, Pending: &plan, Status: vnet.StatusPending, UpdatedAt: time.Now()}); err != nil {
		s.writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.write(w, http.StatusCreated, VNetCreateResponse{VirtualNetwork: stored, Plan: plan})
}

// sameOrigin reports whether the request may write: a browser sends
// Origin on every cross-origin request and on same-origin POSTs and
// DELETEs; a foreign Origin is another site's page reaching the API
// (review round 1, F5). An empty Origin is a non-browser client (the
// CLI, curl, the lab scripts), which the binding already bounds. It
// writes the refusal and reports false.
func (s *Server) sameOrigin(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "http://"+r.Host || origin == "https://"+r.Host {
		return true
	}
	s.writeError(w, http.StatusForbidden, "cross-origin request: the API serves "+r.Host+" only")
	return false
}

// vnetDelete serves DELETE /virtual-networks/{name}. It returns the
// delete plan; a separate apply removes the network.
func (s *Server) vnetDelete(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(w, r) {
		return
	}
	name := r.PathValue("name")
	e, ok := s.vnet.Get(name)
	if !ok {
		s.writeError(w, http.StatusNotFound, "no Virtual Network named "+name)
		return
	}
	if e.Applying {
		s.writeError(w, http.StatusConflict, "an apply is running for "+name)
		return
	}
	if e.PendingDelete {
		s.writeError(w, http.StatusConflict, "a delete is already pending for "+name+"; apply it to remove the network")
		return
	}
	// A network whose apply never reached the switch has nothing on
	// it (review round 2, F5, reopening round 1's F7): its delete is
	// a plan of zero steps whose apply only drops it from the store.
	// A full delete plan for state that never landed would spend
	// switch writes — HSETs for addresses that were never removed,
	// DELs for keys that never stood — and the image's vlanmgrd is
	// touchy about deletes of state that never landed (the milestone
	// note). Once any step of an apply landed, the delete is the
	// full plan: the switch holds part of the network.
	plan := vnet.Plan{VN: e.VN.Name, Device: e.VN.Device, Steps: []vnet.Step{}}
	if len(e.Results) > 0 {
		plan = vnet.DeletePlan(e.VN)
	}
	e.Pending = &plan
	e.PendingDelete = true
	e.UpdatedAt = time.Now()
	s.vnet.Put(e)
	s.write(w, http.StatusOK, VNetDeleteResponse{VirtualNetwork: e.VN, Plan: plan})
}

// vnetApply serves POST /virtual-networks/{name}/apply: it writes the
// pending plan through the Device's Driver, stops at the first failed
// step, verifies what landed, and reports the results. A delete that
// lands whole removes the network.
func (s *Server) vnetApply(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(w, r) {
		return
	}
	name := r.PathValue("name")
	e, ok := s.vnet.Get(name)
	if !ok {
		s.writeError(w, http.StatusNotFound, "no Virtual Network named "+name)
		return
	}
	d, ok := s.cfg.Drivers(e.VN.Device)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "no Driver for "+string(e.VN.Device))
		return
	}
	e, ok = s.vnet.BeginApply(name)
	if !ok {
		s.writeError(w, http.StatusConflict, "nothing to apply for "+name+", or an apply is already running")
		return
	}
	plan := *e.Pending
	// The apply outlives the request (review round 1, F1): a browser
	// that closes the tab or reloads mid-apply must not leave the
	// switch half-written with no record of what landed. The driver's
	// own budget still bounds the writes, and a stop mid-plan comes
	// back as results with the failed step, so FinishApply records
	// exactly what the switch holds.
	applyCtx := context.WithoutCancel(r.Context())
	results, err := d.Apply(applyCtx, plan.Steps)
	removed := e.PendingDelete && err == nil && allApplied(results, len(plan.Steps))
	s.vnet.FinishApply(name, results, removed, applyErrText(err))

	resp := VNetApplyResponse{
		Removed:        removed,
		VirtualNetwork: e.VN,
		Results:        apiResults(results),
		Diffs:          []vnet.Diff{},
	}
	switch {
	case removed:
		s.publishVNet(name, eventStatusDeleted, nil)
	case err != nil:
		// The attempt never reached the switch: the plan still
		// waits, and the error says why.
		s.write(w, http.StatusBadGateway, errorBody(err.Error()))
		return
	default:
		if e2, ok := s.vnet.Get(name); ok {
			resp.Status, resp.Diffs, resp.VerifyError = s.verifyEntry(e2)
		}
	}
	s.write(w, http.StatusOK, resp)
}

// allApplied reports whether every step landed and the plan ran to
// its end.
func allApplied(results []vnet.StepResult, want int) bool {
	if len(results) != want {
		return false
	}
	for _, r := range results {
		if !r.OK {
			return false
		}
	}
	return true
}

// applyErrText renders a Driver's top-level Apply error.
func applyErrText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// errorBody is the ErrorResponse shape for an apply that failed to
// reach the switch.
func errorBody(msg string) ErrorResponse { return ErrorResponse{Error: msg} }

// verifyVNet re-reads every Virtual Network's Device and updates the
// Store's statuses, publishing the changes. It runs after each
// topology pass (issue #47's "read back on every poll").
func (s *Server) verifyVNet(ctx context.Context) {
	if s.vnet == nil || s.cfg.Drivers == nil {
		return
	}
	for _, e := range s.vnet.List() {
		if ctx.Err() != nil {
			return
		}
		if e.Applying {
			// An apply is writing this network right now (review
			// round 2, F1): a partial observation is the plan
			// landing one step at a time, not a hand change.
			// Verifying it mid-apply made every apply log a false
			// "drifted" — the milestone's own drift-honesty
			// promise. The status holds from the last
			// verification that could, and the apply handler's own
			// verification reports the truth when the writes stop.
			continue
		}
		s.verifyEntry(e)
	}
}

// verifyEntry reads one entry's Device, updates the Store, and
// publishes a vnet event when the status changed. It returns the
// verification's outcome.
func (s *Server) verifyEntry(e vnet.Entry) (vnet.Status, []vnet.Diff, string) {
	d, ok := s.cfg.Drivers(e.VN.Device)
	if !ok {
		return e.Status, e.Diffs, e.VerifyErr
	}
	ob, err := d.VirtualNetworkState(context.Background(), e.VN.VLANID)
	if err != nil {
		s.vnet.UpdateVerify(e.VN.Name, e.Status, e.Diffs, err.Error())
		return e.Status, e.Diffs, err.Error()
	}
	st, diffs := vnet.Verify(e.VN, ob, e.Results)
	s.vnet.UpdateVerify(e.VN.Name, st, diffs, "")
	if st != e.Status {
		s.publishVNet(e.VN.Name, st, diffs)
	}
	return st, diffs, ""
}

// publishVNet sends one vnet event.
func (s *Server) publishVNet(name string, st vnet.Status, diffs []vnet.Diff) {
	s.publish(kindVNet, VNetEvent{Time: time.Now().UTC(), Name: name, Status: st, Diffs: nonNil(diffs)})
}
