// Package api is the northbound HTTP/JSON API (doc/poc.md, G-5). It
// serves the latest poller Snapshot. The endpoints are documented in
// poc/docs/api.md.
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/dtalayco/allium/poc/internal/discovery"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/poller"
	"github.com/dtalayco/allium/poc/internal/telemetry"
	"github.com/dtalayco/allium/poc/internal/vnet"
)

// Source supplies the Snapshot to serve. *poller.Poller is a Source.
type Source interface {
	// Latest returns the latest Snapshot, or nil if there is none yet.
	Latest() *poller.Snapshot

	// Next returns a channel that is closed when the next Snapshot is
	// published. A Source that never publishes may return nil.
	Next() <-chan struct{}
}

// Counters supplies counter rates and history. *telemetry.Collector
// is a Counters.
type Counters interface {
	// Now is the time that rates computed now are as of.
	Now() time.Time
	Status(model.DeviceID) (telemetry.Status, bool)
	Rates(model.InterfaceID) (telemetry.Rates, bool)
	LinkRates(model.Link, *model.Operational) telemetry.LinkRates
	RatedHistory(model.InterfaceID) []telemetry.Sample
}

// Config configures a Server.
type Config struct {
	// Source supplies the Snapshots to serve. Required.
	Source Source

	// Counters supplies rates and history. Nil means none: there are
	// no rates, and histories are empty.
	Counters Counters

	// Intended is the sonic-lab topology, for GET /attachments. Nil
	// means there is no Intended topology: /attachments is empty.
	Intended *intent.SonicLab

	// RatesInterval is how often the event stream sends rates. Zero
	// means DefaultRatesInterval.
	RatesInterval time.Duration

	// WriteTimeout bounds each write to an event stream client. A
	// client that does not take an event within it is disconnected.
	// Zero means DefaultWriteTimeout.
	WriteTimeout time.Duration

	// KeepAlive is how often an idle event stream gets a comment, so
	// that a client that has gone away is noticed. Zero means
	// DefaultKeepAlive.
	KeepAlive time.Duration

	// Logger receives encoding errors. Nil means slog.Default().
	Logger *slog.Logger

	// VNet is the Virtual Network store the /virtual-networks
	// endpoints serve (issue #48). Nil means the API serves no
	// Virtual Networks: those paths report no such endpoint.
	VNet *vnet.Store

	// Drivers returns the Driver for one of a Virtual Network's
	// Devices. Required when VNet is set: create reads the Device's
	// addresses through it, apply writes through it, and each pass
	// verifies through it.
	Drivers func(model.DeviceID) (driver.Driver, bool)
}

// Defaults for Config.
const (
	DefaultRatesInterval = time.Second
	DefaultWriteTimeout  = 10 * time.Second
	DefaultKeepAlive     = 15 * time.Second
)

// Server serves the API. Call Run to send events on the event stream;
// the other endpoints work without it.
type Server struct {
	src      Source
	counters Counters
	intended *intent.SonicLab
	vnet     *vnet.Store
	cfg      Config
	log      *slog.Logger
	mux      *http.ServeMux
	hub      *hub
}

// New returns a Server.
func New(cfg Config) *Server {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Counters == nil {
		cfg.Counters = noCounters{}
	}
	if cfg.RatesInterval <= 0 {
		cfg.RatesInterval = DefaultRatesInterval
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = DefaultWriteTimeout
	}
	if cfg.KeepAlive <= 0 {
		cfg.KeepAlive = DefaultKeepAlive
	}
	s := &Server{src: cfg.Source, counters: cfg.Counters, intended: cfg.Intended, vnet: cfg.VNet, cfg: cfg, log: cfg.Logger, hub: newHub()}
	mux := http.NewServeMux()
	s.mux = mux
	mux.HandleFunc("GET /api/v1/devices", s.snap(s.devices))
	mux.HandleFunc("GET /api/v1/devices/{name}", s.snap(s.device))
	mux.HandleFunc("GET /api/v1/devices/{name}/interfaces/{iface}/history", s.snap(s.history))
	mux.HandleFunc("GET /api/v1/links", s.snap(s.links))
	mux.HandleFunc("GET /api/v1/diff", s.snap(s.diff))
	mux.HandleFunc("GET /api/v1/attachments", s.attachments)
	mux.HandleFunc("GET /api/v1/events", s.events)
	if s.vnet != nil {
		mux.HandleFunc("GET /api/v1/virtual-networks", s.vnetList)
		mux.HandleFunc("POST /api/v1/virtual-networks", s.vnetCreate)
		mux.HandleFunc("GET /api/v1/virtual-networks/{name}", s.vnetGet)
		mux.HandleFunc("POST /api/v1/virtual-networks/{name}/apply", s.vnetApply)
		mux.HandleFunc("DELETE /api/v1/virtual-networks/{name}", s.vnetDelete)
	}
	// Everything else under /api/ gets a JSON error. The Virtual
	// Network endpoints are the only writes, and they are registered
	// above only when a store is set.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.writeError(w, http.StatusNotFound, "no such endpoint")
	})
	return s
}

// ServeHTTP serves the API.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// noCounters is the Counters New uses for nil: no Device is polled.
type noCounters struct{}

func (noCounters) Now() time.Time                                    { return time.Now().UTC() }
func (noCounters) Status(model.DeviceID) (telemetry.Status, bool)    { return telemetry.Status{}, false }
func (noCounters) Rates(model.InterfaceID) (telemetry.Rates, bool)   { return telemetry.Rates{}, false }
func (noCounters) RatedHistory(model.InterfaceID) []telemetry.Sample { return nil }
func (noCounters) LinkRates(l model.Link, _ *model.Operational) telemetry.LinkRates {
	return telemetry.LinkRates{
		Link: l,
		AB:   telemetry.Direction{From: l.A(), To: l.B()},
		BA:   telemetry.Direction{From: l.B(), To: l.A()},
	}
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

	// Rates are the Interface's counter rates over the rate window,
	// or nil if it has none (see telemetry.Collector.Rates).
	Rates *telemetry.Rates `json:"rates"`
}

// CounterStatus is the state of a Device's counter polling.
type CounterStatus struct {
	// Polled is false if the Device's counters are not polled.
	Polled bool `json:"polled"`

	// Stale is true if the latest read failed or none has succeeded:
	// the Device's Interfaces then have no rates, and their history
	// stops at LastSample. Error says why the latest read failed.
	Stale bool   `json:"stale"`
	Error string `json:"error,omitempty"`

	// LastSample is when the last successful read was taken, and
	// LastAttempt when the latest read finished. Absent before the
	// first.
	LastSample  time.Time `json:"last_sample,omitzero"`
	LastAttempt time.Time `json:"last_attempt,omitzero"`
}

// DeviceResponse is the body of GET /devices/{name}.
type DeviceResponse struct {
	Meta
	DeviceSummary

	// RatesAt is when the rates were computed. Rates come from the
	// counter history at request time, not from the pass.
	RatesAt  time.Time     `json:"rates_at"`
	Counters CounterStatus `json:"counters"`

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

	// AToB and BToA are the traffic in each direction, as each end
	// counts it (see telemetry.Direction).
	AToB telemetry.Direction `json:"a_to_b"`
	BToA telemetry.Direction `json:"b_to_a"`
}

// LinksResponse is the body of GET /links.
type LinksResponse struct {
	Meta

	// RatesAt is when the rates were computed (see DeviceResponse).
	RatesAt time.Time `json:"rates_at"`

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

// HistoryResponse is the body of
// GET /devices/{name}/interfaces/{iface}/history.
type HistoryResponse struct {
	Meta
	RatesAt   time.Time         `json:"rates_at"`
	Interface model.InterfaceID `json:"interface"`
	Counters  CounterStatus     `json:"counters"`

	// Samples are the history held, oldest first, each with the rates
	// over the window ending at it. With since, only the samples taken
	// after it.
	Samples []telemetry.Sample `json:"samples"`
}

// Attachment is one host connection in GET /attachments: a host in
// the Intended topology, and the switch Interface it is wired to.
// Hosts do not run LLDP, so this is Intent, not discovery: it never
// changes at runtime, and it carries no rates.
type Attachment struct {
	Device model.DeviceID    `json:"device"`
	Via    model.InterfaceID `json:"via"`
}

// AttachmentsResponse is the body of GET /attachments.
type AttachmentsResponse struct {
	Attachments []Attachment `json:"attachments"`
}

// ErrorResponse is the body of every error response.
type ErrorResponse struct {
	Error string `json:"error"`
}

// snap wraps a handler that needs a usable Snapshot.
func (s *Server) snap(h func(http.ResponseWriter, *http.Request, *poller.Snapshot)) http.HandlerFunc {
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

func (s *Server) devices(w http.ResponseWriter, _ *http.Request, snap *poller.Snapshot) {
	resp := DevicesResponse{Meta: meta(snap), Devices: []DeviceSummary{}}
	for _, id := range snap.Managed {
		resp.Devices = append(resp.Devices, summary(snap, id))
	}
	s.write(w, http.StatusOK, resp)
}

func (s *Server) device(w http.ResponseWriter, r *http.Request, snap *poller.Snapshot) {
	id := model.DeviceID(r.PathValue("name"))
	if !slices.Contains(snap.Managed, id) {
		s.writeError(w, http.StatusNotFound, "no Managed Device named "+string(id))
		return
	}
	resp := DeviceResponse{
		Meta:            meta(snap),
		DeviceSummary:   summary(snap, id),
		RatesAt:         s.counters.Now(),
		Counters:        s.counterStatus(id),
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
			if rt, ok := s.counters.Rates(ifID); ok {
				f.Rates = &rt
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

func (s *Server) links(w http.ResponseWriter, _ *http.Request, snap *poller.Snapshot) {
	s.write(w, http.StatusOK, s.linksResponse(snap))
}

func (s *Server) linksResponse(snap *poller.Snapshot) LinksResponse {
	resp := LinksResponse{
		Meta:            meta(snap),
		RatesAt:         s.counters.Now(),
		Links:           []Link{},
		Inconsistencies: nonNil(snap.Discovered.Inconsistencies),
	}
	for _, l := range snap.Discovered.Topology.Links() {
		lr := s.counters.LinkRates(l, snap.Discovered.Operational)
		resp.Links = append(resp.Links, Link{
			A: l.A(), B: l.B(), Intended: snap.Intended.HasLink(l),
			AToB: lr.AB, BToA: lr.BA,
		})
	}
	return resp
}

func (s *Server) history(w http.ResponseWriter, r *http.Request, snap *poller.Snapshot) {
	id := model.DeviceID(r.PathValue("name"))
	if !slices.Contains(snap.Managed, id) {
		s.writeError(w, http.StatusNotFound, "no Managed Device named "+string(id))
		return
	}
	var since time.Time
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "since: not an RFC 3339 time: "+v)
			return
		}
		since = t
	}
	ifID := model.InterfaceID{Device: id, Name: r.PathValue("iface")}
	resp := HistoryResponse{
		Meta:      meta(snap),
		RatesAt:   s.counters.Now(),
		Interface: ifID,
		Counters:  s.counterStatus(id),
		Samples:   []telemetry.Sample{},
	}
	h := s.counters.RatedHistory(ifID)
	if len(h) == 0 && !snap.Discovered.Topology.HasInterface(ifID) {
		s.writeError(w, http.StatusNotFound, "no Interface named "+ifID.String())
		return
	}
	for _, sample := range h {
		if sample.Time.After(since) {
			resp.Samples = append(resp.Samples, sample)
		}
	}
	s.write(w, http.StatusOK, resp)
}

func (s *Server) counterStatus(id model.DeviceID) CounterStatus {
	st, ok := s.counters.Status(id)
	if !ok {
		return CounterStatus{}
	}
	cs := CounterStatus{
		Polled:      true,
		Stale:       st.Stale(),
		LastSample:  st.LastSample,
		LastAttempt: st.LastAttempt,
	}
	if st.Err != nil {
		cs.Error = st.Err.Error()
	}
	return cs
}

func (s *Server) diff(w http.ResponseWriter, _ *http.Request, snap *poller.Snapshot) {
	s.write(w, http.StatusOK, diffResponse(snap))
}

func diffResponse(snap *poller.Snapshot) DiffResponse {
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
	return resp
}

// attachments serves GET /attachments. It is not gated on a pass:
// the data comes from the Intended topology, which is static.
func (s *Server) attachments(w http.ResponseWriter, _ *http.Request) {
	resp := AttachmentsResponse{Attachments: []Attachment{}}
	if s.intended == nil {
		s.write(w, http.StatusOK, resp)
		return
	}
	top := s.intended.Topology
	for _, h := range s.intended.Hosts {
		for _, l := range top.LinksOf(h) {
			via := l.A()
			if via.Device == h {
				via = l.B()
			}
			resp.Attachments = append(resp.Attachments, Attachment{Device: h, Via: via})
		}
	}
	slices.SortFunc(resp.Attachments, func(a, b Attachment) int {
		if a.Device != b.Device {
			return strings.Compare(string(a.Device), string(b.Device))
		}
		return strings.Compare(a.Via.String(), b.Via.String())
	})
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

func (s *Server) writeError(w http.ResponseWriter, status int, msg string) {
	s.write(w, status, ErrorResponse{Error: msg})
}

func (s *Server) write(w http.ResponseWriter, status int, v any) {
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
