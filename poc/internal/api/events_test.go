package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/api"
	"github.com/dtalayco/allium/poc/internal/poller"
)

// sse is one server-sent event.
type sse struct {
	id    uint64
	event string
	data  string
}

// stream is an event stream client.
type stream struct {
	events chan sse
	cancel context.CancelFunc
	done   chan struct{} // closed when the stream ends
}

// connect opens GET /events on srv and reads its events.
func connect(t *testing.T, srv *httptest.Server) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != http.StatusOK || ct != "text/event-stream" {
		t.Fatalf("GET /events: status %d, Content-Type %q", resp.StatusCode, ct)
	}
	st := &stream{events: make(chan sse, 1000), cancel: cancel, done: make(chan struct{})}
	t.Cleanup(cancel)
	go func() {
		defer close(st.done)
		defer func() { _ = resp.Body.Close() }()
		r := bufio.NewReader(resp.Body)
		var ev sse
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\n")
			switch {
			case line == "":
				if ev.event != "" {
					st.events <- ev
				}
				ev = sse{}
			case strings.HasPrefix(line, "id: "):
				ev.id, _ = strconv.ParseUint(line[4:], 10, 64)
			case strings.HasPrefix(line, "event: "):
				ev.event = line[7:]
			case strings.HasPrefix(line, "data: "):
				ev.data = line[6:]
			}
		}
	}()
	return st
}

// next returns the next event of the given type, skipping others,
// and checks that ids increase.
func (st *stream) next(t *testing.T, event string) sse {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-st.events:
			if !ok {
				t.Fatalf("stream ended waiting for %s", event)
			}
			if ev.event == event {
				return ev
			}
		case <-timeout:
			t.Fatalf("no %s event within 5 s", event)
		}
	}
}

// topology waits for a topology event of pass seq or later.
func (st *stream) topology(t *testing.T, seq uint64) api.TopologyEvent {
	t.Helper()
	for {
		var ev api.TopologyEvent
		if err := json.Unmarshal([]byte(st.next(t, api.EventTopology).data), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Seq >= seq {
			return ev
		}
	}
}

// eventually waits up to 5 s for cond.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// startEvents makes a Server over tn with cfg's timing, runs it, and
// serves it. Run stops at cleanup.
func startEvents(t *testing.T, tn *telemetryNet, cfg api.Config) (*api.Server, *httptest.Server) {
	t.Helper()
	cfg.Source, cfg.Counters = tn.p, tn.c
	s := api.New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = s.Run(ctx); close(done) }()
	srv := httptest.NewServer(s)
	t.Cleanup(func() { cancel(); <-done; srv.Close() })
	return s, srv
}

func TestEventsInitialThenUpdates(t *testing.T) {
	tn := newTelemetryNet(t)
	leaf := ifc("leaf1", "Ethernet0")
	tn.run(t, 6, sendSteady(t, tn.n, leaf))
	_, srv := startEvents(t, tn, api.Config{RatesInterval: 10 * time.Millisecond})

	st := connect(t, srv)
	// The current state first: the latest pass.
	first := st.next(t, api.EventTopology)
	var ev api.TopologyEvent
	if err := json.Unmarshal([]byte(first.data), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Seq != 1 || ev.Error != "" || ev.Links == nil || ev.Diff == nil {
		t.Fatalf("initial topology event = %s, want pass 1 with links and diff", first.data)
	}
	if len(ev.Links.Links) != 8 || ev.Links.Seq != 1 || !ev.Diff.Intended || len(ev.Diff.Discrepancies) != 0 {
		t.Errorf("initial topology: %d Links, diff %+v; want 8 and no discrepancies", len(ev.Links.Links), ev.Diff)
	}

	var rates api.RatesEvent
	r := st.next(t, api.EventRates)
	if r.id <= first.id {
		t.Errorf("rates id %d not after topology id %d", r.id, first.id)
	}
	if err := json.Unmarshal([]byte(r.data), &rates); err != nil {
		t.Fatal(err)
	}
	if rates.Seq != 1 || !rates.RatesAt.Equal(tn.clk.Now()) || len(rates.Links) != 8 {
		t.Fatalf("rates event = %s", r.data)
	}
	for _, l := range rates.Links {
		if l.A == leaf && !flowIs(l.AToB.Sent, 8000, 10) {
			t.Errorf("%v→%v sent %+v, want 8000 b/s", l.A, l.B, l.AToB.Sent)
		}
	}

	// Then changes: a Link goes down in the next pass.
	down := link(t, ifc("leaf2", "Ethernet0"), ifc("spine1", "Ethernet4"))
	if err := tn.n.SetLinkUp(down, false); err != nil {
		t.Fatal(err)
	}
	tn.p.Poll(context.Background())
	ev = st.topology(t, 2)
	if ev.Seq != 2 || len(ev.Links.Links) != 7 || len(ev.Diff.Discrepancies) != 1 {
		t.Errorf("pass 2: seq %d, %d Links, discrepancies %+v; want 7 and one down", ev.Seq, len(ev.Links.Links), ev.Diff.Discrepancies)
	}
}

// A failed pass is a topology event with an error.
func TestEventsFailedPass(t *testing.T) {
	s := api.New(api.Config{Source: source{&poller.Snapshot{Seq: 3, Err: errors.New("pass 3: broken")}}})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = s.Run(ctx) }()
	srv := httptest.NewServer(s)
	// Run must stop first: Close waits for the open stream.
	defer srv.Close()
	defer cancel()
	ev := connect(t, srv).topology(t, 3)
	if ev.Error != "pass 3: broken" || ev.Links != nil || ev.Diff != nil {
		t.Errorf("topology event %+v, want only the error", ev)
	}
}

// stuckWriter is an event stream client that takes the stream's
// first write and then never reads: every later write blocks until
// its deadline.
type stuckWriter struct {
	mu       sync.Mutex
	h        http.Header
	deadline time.Time
	writes   int
}

func (w *stuckWriter) Header() http.Header { return w.h }
func (w *stuckWriter) WriteHeader(int)     {}
func (w *stuckWriter) Flush()              {}

func (w *stuckWriter) SetWriteDeadline(t time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deadline = t
	return nil
}

func (w *stuckWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.writes++
	n, dl := w.writes, w.deadline
	w.mu.Unlock()
	if n == 1 {
		return len(p), nil
	}
	time.Sleep(time.Until(dl))
	return 0, os.ErrDeadlineExceeded
}

func TestEventsSlowClient(t *testing.T) {
	tn := newTelemetryNet(t)
	tn.run(t, 2, nil)
	s, srv := startEvents(t, tn, api.Config{RatesInterval: time.Millisecond, WriteTimeout: 300 * time.Millisecond})

	stuck := make(chan struct{})
	go func() {
		defer close(stuck)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
		s.ServeHTTP(&stuckWriter{h: http.Header{}}, req)
	}()
	eventually(t, "the stuck client to subscribe", func() bool { return api.Clients(s) == 1 })

	// While it is stuck, passes and rates go on, and a second client
	// sees every pass.
	st := connect(t, srv)
	for seq := uint64(2); seq <= 6; seq++ {
		start := time.Now()
		tn.p.Poll(context.Background())
		if ev := st.topology(t, seq); ev.Seq != seq {
			t.Errorf("got pass %d, want %d", ev.Seq, seq)
		}
		if d := time.Since(start); d > 200*time.Millisecond {
			t.Errorf("pass %d took %v to reach a client, with another client stuck", seq, d)
		}
	}
	// The stuck client is dropped after the write timeout.
	select {
	case <-stuck:
	case <-time.After(5 * time.Second):
		t.Fatal("stuck client not disconnected")
	}
	eventually(t, "only the live client to remain", func() bool { return api.Clients(s) == 1 })
}

func TestEventsDisconnect(t *testing.T) {
	tn := newTelemetryNet(t)
	tn.run(t, 1, nil)
	s, srv := startEvents(t, tn, api.Config{})
	st := connect(t, srv)
	st.next(t, api.EventTopology)
	if n := api.Clients(s); n != 1 {
		t.Fatalf("%d clients, want 1", n)
	}
	st.cancel()
	eventually(t, "the client to be removed", func() bool { return api.Clients(s) == 0 })
}

// When Run stops, every stream ends, so that the HTTP server can shut
// down.
func TestEventsEndWithRun(t *testing.T) {
	tn := newTelemetryNet(t)
	tn.run(t, 1, nil)
	s := api.New(api.Config{Source: tn.p, Counters: tn.c})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	srv := httptest.NewServer(s)
	defer srv.Close()
	st := connect(t, srv)
	st.next(t, api.EventTopology)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v, want context.Canceled", err)
	}
	select {
	case <-st.done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not end with Run")
	}
	eventually(t, "the client to be removed", func() bool { return api.Clients(s) == 0 })
}

func TestEventsKeepAliveAndHead(t *testing.T) {
	tn := newTelemetryNet(t)
	s := api.New(api.Config{Source: tn.p, KeepAlive: 10 * time.Millisecond})
	srv := httptest.NewServer(s)
	defer srv.Close()

	resp, err := srv.Client().Head(srv.URL + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("HEAD: status %d, Content-Type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// No pass yet, so no events: only comments.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events", nil)
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)
	for _, want := range []string{": allium events", "", ": keepalive", "", ": keepalive"} {
		line, err := r.ReadString('\n')
		if err != nil || strings.TrimSuffix(line, "\n") != want {
			t.Fatalf("read %q, %v; want %q", line, err, want)
		}
	}
}
