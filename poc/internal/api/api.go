// Package api is the northbound HTTP/JSON API (doc/poc.md, G-5). It
// serves the latest poller Snapshot. The endpoints are documented in
// poc/docs/api.md.
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/dtalayco/allium/poc/internal/discovery"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/poller"
)

// Source supplies the Snapshot to serve. *poller.Poller is a Source.
type Source interface {
	// Latest returns the latest Snapshot, or nil if there is none yet.
	Latest() *poller.Snapshot
}

// New returns a handler serving the API from src. A nil logger means
// slog.Default().
func New(src Source, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	s := &server{src: src, log: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/devices", s.snap(s.devices))
	mux.HandleFunc("GET /api/v1/devices/{name}", s.snap(s.device))
	mux.HandleFunc("GET /api/v1/links", s.snap(s.links))
	mux.HandleFunc("GET /api/v1/diff", s.snap(s.diff))
	// Everything else under /api/ gets a JSON error. The API is
	// read-only, so a method other than GET is never allowed.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.writeError(w, http.StatusNotFound, "no such endpoint")
	})
	return mux
}

type server struct {
	src Source
	log *slog.Logger
}

// Meta is in every successful response: which pass the data is from.
type Meta struct {
	Seq      uint64    `json:"seq"`
	PolledAt time.Time `json:"polled_at"`
}

// DeviceSummary is one Managed Device in GET /devices.
type DeviceSummary struct {
	Name model.DeviceID `json:"name"`

	// Reachable is false if the Device could not be read in the last
	// pass; Error says why.
	Reachable bool   `json:"reachable"`
	Error     string `json:"error,omitempty"`

	// InterfaceCount and LinkCount are from Discovered State. For a
	// Device that is not reachable, they count only the Links its
	// neighbors report (as one-sided) and the Interfaces those Links
	// name.
	InterfaceCount int `json:"interface_count"`
	LinkCount      int `json:"link_count"`
}

// DevicesResponse is the body of GET /devices.
type DevicesResponse struct {
	Meta
	Devices []DeviceSummary `json:"devices"`
}

// Interface is one Interface in GET /devices/{name}. Admin, Oper and
// SpeedBps are empty for an Interface known only from a neighbor's
// report, as on a Device that is not reachable.
type Interface struct {
	Name     string           `json:"name"`
	Admin    model.AdminState `json:"admin"`
	Oper     model.OperState  `json:"oper"`
	SpeedBps uint64           `json:"speed_bps"`

	// Peer is the far end of the Interface's discovered Link, if any.
	Peer *model.InterfaceID `json:"peer,omitempty"`

	// IntendedPeer is the far end of the Interface's Intended Link,
	// if any.
	IntendedPeer *model.InterfaceID `json:"intended_peer,omitempty"`
}

// DeviceResponse is the body of GET /devices/{name}.
type DeviceResponse struct {
	Meta
	DeviceSummary
	Interfaces []Interface `json:"interfaces"`

	// Inconsistencies are those with an end on this Device: its own
	// neighbor reports, and its neighbors' reports that name it. The
	// latter are all there is for a Device that is not reachable.
	Inconsistencies []discovery.Inconsistency `json:"inconsistencies"`

	// Discrepancies are those with an end on this Device.
	Discrepancies []intent.Discrepancy `json:"discrepancies"`
}

// Link is one discovered Link in GET /links.
type Link struct {
	A model.InterfaceID `json:"a"`
	B model.InterfaceID `json:"b"`

	// Intended is whether the Link is in the Intended topology.
	Intended bool `json:"intended"`
}

// LinksResponse is the body of GET /links.
type LinksResponse struct {
	Meta
	Links           []Link                    `json:"links"`
	Inconsistencies []discovery.Inconsistency `json:"inconsistencies"`
}

// DiffResponse is the body of GET /diff: everything that differs from
// intent or could not be read.
type DiffResponse struct {
	Meta

	// Intended is false if the controller has no Intended topology,
	// in which case Discrepancies is empty.
	Intended bool `json:"intended"`

	// Errors holds the error for each Managed Device that could not
	// be read. An unreachable Device does not by itself cause a
	// Discrepancy: its neighbors still report its Links.
	Errors map[model.DeviceID]string `json:"errors"`

	Inconsistencies []discovery.Inconsistency `json:"inconsistencies"`
	Discrepancies   []intent.Discrepancy      `json:"discrepancies"`
}

// ErrorResponse is the body of every error response.
type ErrorResponse struct {
	Error string `json:"error"`
}

// snap wraps a handler that needs a usable Snapshot.
func (s *server) snap(h func(http.ResponseWriter, *http.Request, *poller.Snapshot)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		snap := s.src.Latest()
		switch {
		case snap == nil:
			s.writeError(w, http.StatusServiceUnavailable, "no poll has completed yet")
		case snap.Err != nil:
			s.writeError(w, http.StatusServiceUnavailable, snap.Err.Error())
		default:
			h(w, r, snap)
		}
	}
}

func meta(snap *poller.Snapshot) Meta {
	return Meta{Seq: snap.Seq, PolledAt: snap.Time}
}

func summary(snap *poller.Snapshot, id model.DeviceID) DeviceSummary {
	d := DeviceSummary{Name: id, Reachable: true}
	if err := snap.Errors[id]; err != nil {
		d.Reachable = false
		d.Error = err.Error()
	}
	top := snap.Discovered.Topology
	if dev, ok := top.Device(id); ok {
		d.InterfaceCount = len(dev.Interfaces)
	}
	d.LinkCount = len(top.LinksOf(id))
	return d
}

func (s *server) devices(w http.ResponseWriter, _ *http.Request, snap *poller.Snapshot) {
	resp := DevicesResponse{Meta: meta(snap), Devices: []DeviceSummary{}}
	for _, id := range snap.Managed {
		resp.Devices = append(resp.Devices, summary(snap, id))
	}
	s.write(w, http.StatusOK, resp)
}

func (s *server) device(w http.ResponseWriter, r *http.Request, snap *poller.Snapshot) {
	id := model.DeviceID(r.PathValue("name"))
	if !slices.Contains(snap.Managed, id) {
		s.writeError(w, http.StatusNotFound, "no Managed Device named "+string(id))
		return
	}
	resp := DeviceResponse{
		Meta:            meta(snap),
		DeviceSummary:   summary(snap, id),
		Interfaces:      []Interface{},
		Inconsistencies: []discovery.Inconsistency{},
		Discrepancies:   []intent.Discrepancy{},
	}
	res := snap.Discovered
	if dev, ok := res.Topology.Device(id); ok {
		for _, name := range dev.Interfaces {
			ifID := model.InterfaceID{Device: id, Name: name}
			st, _ := res.Operational.Interface(ifID)
			f := Interface{Name: name, Admin: st.Admin, Oper: st.Oper, SpeedBps: st.SpeedBps}
			if p, ok := res.Topology.Peer(ifID); ok {
				f.Peer = &p
			}
			if p, ok := snap.Intended.Peer(ifID); ok {
				f.IntendedPeer = &p
			}
			resp.Interfaces = append(resp.Interfaces, f)
		}
	}
	for _, inc := range res.Inconsistencies {
		if inc.Local.Device == id || inc.Remote.Device == id {
			resp.Inconsistencies = append(resp.Inconsistencies, inc)
		}
	}
	onDevice := func(l *model.Link) bool {
		return l != nil && (l.A().Device == id || l.B().Device == id)
	}
	for _, d := range snap.Discrepancies {
		if onDevice(d.Intended) || onDevice(d.Discovered) {
			resp.Discrepancies = append(resp.Discrepancies, d)
		}
	}
	s.write(w, http.StatusOK, resp)
}

func (s *server) links(w http.ResponseWriter, _ *http.Request, snap *poller.Snapshot) {
	resp := LinksResponse{
		Meta:            meta(snap),
		Links:           []Link{},
		Inconsistencies: nonNil(snap.Discovered.Inconsistencies),
	}
	for _, l := range snap.Discovered.Topology.Links() {
		resp.Links = append(resp.Links, Link{A: l.A(), B: l.B(), Intended: snap.Intended.HasLink(l)})
	}
	s.write(w, http.StatusOK, resp)
}

func (s *server) diff(w http.ResponseWriter, _ *http.Request, snap *poller.Snapshot) {
	resp := DiffResponse{
		Meta:            meta(snap),
		Intended:        snap.Intended != nil,
		Errors:          map[model.DeviceID]string{},
		Inconsistencies: nonNil(snap.Discovered.Inconsistencies),
		Discrepancies:   nonNil(snap.Discrepancies),
	}
	for id, err := range snap.Errors {
		resp.Errors[id] = err.Error()
	}
	s.write(w, http.StatusOK, resp)
}

// nonNil returns s, or an empty slice if s is nil, so that JSON shows
// [] rather than null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (s *server) writeError(w http.ResponseWriter, status int, msg string) {
	s.write(w, status, ErrorResponse{Error: msg})
}

func (s *server) write(w http.ResponseWriter, status int, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		s.log.Error("api: encoding response", "err", err)
		http.Error(w, `{"error":"encoding response"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(append(b, '\n')); err != nil {
		s.log.Debug("api: writing response", "err", err)
	}
}
