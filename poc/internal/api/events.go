package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/dtalayco/allium/poc/internal/poller"
)

// Event types on GET /events.
const (
	// EventTopology is sent after each topology pass.
	EventTopology = "topology"

	// EventRates is sent every Config.RatesInterval.
	EventRates = "rates"
)

// TopologyEvent is the data of a topology event: what /links and /diff
// would return for the pass.
type TopologyEvent struct {
	Meta

	// Error is set if the pass failed as a whole. Links and Diff are
	// then absent, as /links and /diff would return 503.
	Error string         `json:"error,omitempty"`
	Links *LinksResponse `json:"links,omitempty"`
	Diff  *DiffResponse  `json:"diff,omitempty"`
}

// RatesEvent is the data of a rates event: every discovered Link in
// the latest pass, with its rates as in /links.
type RatesEvent struct {
	Meta
	RatesAt time.Time `json:"rates_at"`
	Links   []Link    `json:"links"`
}

// Run publishes events to the event stream: a topology event after
// each pass of the Source, and a rates event every RatesInterval. It
// never waits for a client. When ctx is done, Run ends every event
// stream and returns ctx's error.
func (s *Server) Run(ctx context.Context) error {
	defer s.hub.close()
	t := time.NewTicker(s.cfg.RatesInterval)
	defer t.Stop()
	var seq uint64
	for {
		// Next before Latest, so that a pass in between is not missed.
		next := s.src.Next()
		if snap := s.src.Latest(); snap != nil && snap.Seq != seq {
			seq = snap.Seq
			s.publishTopology(snap)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-next:
			if snap := s.src.Latest(); snap != nil && snap.Seq != seq {
				seq = snap.Seq
				s.publishTopology(snap)
				// Issue #47: every pass reads each Virtual
				// Network's Device back and updates its status.
				s.verifyVNet(ctx)
			}
		case <-t.C:
			if snap := s.src.Latest(); snap != nil && snap.Err == nil {
				s.publishRates(snap)
			}
		}
	}
}

func (s *Server) publishTopology(snap *poller.Snapshot) {
	ev := TopologyEvent{Meta: meta(snap)}
	if snap.Err != nil {
		ev.Error = snap.Err.Error()
	} else {
		links, diff := s.linksResponse(snap), diffResponse(snap)
		ev.Links, ev.Diff = &links, &diff
	}
	s.publish(kindTopology, ev)
}

func (s *Server) publishRates(snap *poller.Snapshot) {
	links := s.linksResponse(snap)
	s.publish(kindRates, RatesEvent{Meta: links.Meta, RatesAt: links.RatesAt, Links: links.Links})
}

func (s *Server) publish(k kind, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		s.log.Error("api: encoding event", "event", kindNames[k], "err", err)
		return
	}
	s.hub.publish(k, b)
}

// events serves GET /events as server-sent events.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	rc := http.NewResponseController(w)
	c := s.hub.subscribe()
	defer s.hub.unsubscribe(c)
	// write sends p to the client within WriteTimeout. A client that
	// does not take it in time is disconnected.
	write := func(p []byte) error {
		err := rc.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
		if err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if _, err := w.Write(p); err != nil {
			return err
		}
		return rc.Flush()
	}
	if err := write([]byte(": allium events\n\n")); err != nil {
		return
	}
	keep := time.NewTicker(s.cfg.KeepAlive)
	defer keep.Stop()
	for {
		var p []byte
		select {
		case <-r.Context().Done():
			return
		case <-s.hub.done:
			return
		case <-keep.C:
			p = []byte(": keepalive\n\n")
		case <-c.wake:
			evs, coalesced := c.take()
			if coalesced > 0 {
				s.log.Debug("api: coalesced events for a slow client", "events", coalesced, "remote", r.RemoteAddr)
			}
			for _, ev := range evs {
				p = fmt.Appendf(p, "id: %d\nevent: %s\ndata: %s\n\n", ev.id, kindNames[ev.kind], ev.data)
			}
		}
		if err := write(p); err != nil {
			s.log.Debug("api: event stream ended", "remote", r.RemoteAddr, "err", err)
			return
		}
	}
}

// kind is an event type, as an index.
type kind int

const (
	kindTopology kind = iota
	kindRates
	kindVNet
	nKinds
)

var kindNames = [nKinds]string{EventTopology, EventRates, EventVNet}

// event is one published event. data is its JSON, shared by every
// client.
type event struct {
	id   uint64
	kind kind
	data []byte
}

// hub fans events out to the clients of the event stream. Every event
// is the whole current state of its kind, so a client that has not
// taken one event of a kind before the next is published gets only the
// newer one: events are coalesced, never queued. Publishing therefore
// never waits for a client.
type hub struct {
	mu      sync.Mutex
	nextID  uint64
	latest  [nKinds]*event
	clients map[*client]struct{}
	done    chan struct{} // closed by close
	closed  bool
}

func newHub() *hub {
	return &hub{clients: map[*client]struct{}{}, done: make(chan struct{})}
}

// client is one event stream client's pending events.
type client struct {
	mu        sync.Mutex
	pending   [nKinds]*event
	coalesced int           // events replaced before being taken
	wake      chan struct{} // has a value while events are pending
}

func (h *hub) publish(k kind, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	ev := &event{id: h.nextID, kind: k, data: data}
	h.latest[k] = ev
	for c := range h.clients {
		c.offer(ev)
	}
}

// subscribe adds a client, with the latest event of each kind pending,
// so that it starts from the current state.
func (h *hub) subscribe() *client {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := &client{wake: make(chan struct{}, 1)}
	for _, ev := range h.latest {
		if ev != nil {
			c.offer(ev)
		}
	}
	h.clients[c] = struct{}{}
	return c
}

func (h *hub) unsubscribe(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, c)
}

// count returns the number of clients.
func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// close ends every event stream.
func (h *hub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		close(h.done)
		h.closed = true
	}
}

func (c *client) offer(ev *event) {
	c.mu.Lock()
	if c.pending[ev.kind] != nil {
		c.coalesced++
	}
	c.pending[ev.kind] = ev
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// take returns the pending events in the order they were published,
// and how many were coalesced since the last take.
func (c *client) take() (evs []*event, coalesced int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, ev := range c.pending {
		if ev != nil {
			evs = append(evs, ev)
			c.pending[k] = nil
		}
	}
	slices.SortFunc(evs, func(a, b *event) int { return cmp.Compare(a.id, b.id) })
	coalesced, c.coalesced = c.coalesced, 0
	return evs, coalesced
}
