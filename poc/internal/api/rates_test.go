package api_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/api"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/fake"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/poller"
	"github.com/dtalayco/allium/poc/internal/telemetry"
)

const speed = 100_000_000_000 // the fixture's Interface speed

// clock is a fake clock that tick advances by one second.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) tick() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(time.Second)
}

// telemetryNet is the fake network on a fake clock, with a poller and
// a counter Collector over it, and the API serving both.
type telemetryNet struct {
	n   *fake.Network
	p   *poller.Poller
	c   *telemetry.Collector
	clk *clock
	h   *api.Server
}

func newTelemetryNet(t *testing.T) *telemetryNet {
	t.Helper()
	n, p := network(t)
	clk := &clock{now: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)}
	n.SetClock(clk.Now)
	var drivers []driver.Driver
	for _, id := range n.Devices() {
		d, err := n.Driver(id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		drivers = append(drivers, d)
	}
	c, err := telemetry.New(telemetry.Config{
		Drivers: drivers,
		Now:     clk.Now,
		Logger:  slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &telemetryNet{n: n, p: p, c: c, clk: clk, h: api.New(api.Config{Source: p, Counters: c})}
}

// run polls counters once, then times more, a second apart, calling
// each before every later poll. It then runs one topology pass.
func (tn *telemetryNet) run(t *testing.T, times int, each func()) {
	t.Helper()
	tn.c.Poll(context.Background())
	for range times {
		if each != nil {
			each()
		}
		tn.clk.tick()
		tn.c.Poll(context.Background())
	}
	tn.p.Poll(context.Background())
}

// get serves GET path and returns the status and body.
func (tn *telemetryNet) get(t *testing.T, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	tn.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

// getJSON serves GET path, checks for 200, and decodes the body into v.
func (tn *telemetryNet) getJSON(t *testing.T, path string, v any) string {
	t.Helper()
	code, body := tn.get(t, path)
	if code != http.StatusOK {
		t.Fatalf("GET %s: status %d, body %s", path, code, body)
	}
	if err := json.Unmarshal([]byte(body), v); err != nil {
		t.Fatalf("GET %s: decoding %s: %v", path, body, err)
	}
	return body
}

// sendSteady returns a function that sends 1000 octets and 10 packets
// out of from.
func sendSteady(t *testing.T, n *fake.Network, from model.InterfaceID) func() {
	return func() {
		if err := n.AddTraffic(from, 1000, 10); err != nil {
			t.Fatal(err)
		}
	}
}

// flowIs reports whether f is bps and pps at the fixture's speed.
func flowIs(f *telemetry.Flow, bps, pps float64) bool {
	return f != nil && f.Bps == bps && f.Pps == pps && f.Utilization != nil && *f.Utilization == bps/speed
}

func TestLinksRates(t *testing.T) {
	tn := newTelemetryNet(t)
	leaf, spine := ifc("leaf1", "Ethernet0"), ifc("spine1", "Ethernet0")
	down := link(t, ifc("leaf2", "Ethernet0"), ifc("spine1", "Ethernet4"))
	if err := tn.n.SetLinkUp(down, false); err != nil {
		t.Fatal(err)
	}
	tn.run(t, 10, sendSteady(t, tn.n, leaf))

	var resp api.LinksResponse
	body := tn.getJSON(t, "/api/v1/links", &resp)
	if !resp.RatesAt.Equal(tn.clk.Now()) {
		t.Errorf("rates_at = %v, want the counter clock's %v", resp.RatesAt, tn.clk.Now())
	}
	if resp.RatesAt.Equal(resp.PolledAt) {
		t.Errorf("rates_at and polled_at are both %v; want them from separate clocks here", resp.RatesAt)
	}
	found := map[model.Link]bool{}
	for _, l := range resp.Links {
		ll := link(t, l.A, l.B)
		found[ll] = true
		if l.AToB.From != l.A || l.AToB.To != l.B || l.BToA.From != l.B || l.BToA.To != l.A {
			t.Errorf("%v: directions %v→%v and %v→%v", ll, l.AToB.From, l.AToB.To, l.BToA.From, l.BToA.To)
		}
		switch ll {
		case link(t, leaf, spine):
			// leaf1 sorts before spine1, so a is leaf1.
			if !flowIs(l.AToB.Sent, 8000, 10) || !flowIs(l.AToB.Received, 8000, 10) {
				t.Errorf("%v a→b: sent %+v, received %+v; want 8000 b/s both", ll, l.AToB.Sent, l.AToB.Received)
			}
			if !flowIs(l.BToA.Sent, 0, 0) || !flowIs(l.BToA.Received, 0, 0) {
				t.Errorf("%v b→a: sent %+v, received %+v; want 0", ll, l.BToA.Sent, l.BToA.Received)
			}
		case down:
			t.Errorf("down Link %v is discovered", ll)
		default:
			if !flowIs(l.AToB.Sent, 0, 0) || !flowIs(l.BToA.Received, 0, 0) {
				t.Errorf("%v: %+v, want idle", ll, l)
			}
		}
	}
	if len(found) != 7 {
		t.Errorf("got %d Links, want the 7 that are up", len(found))
	}
	for _, want := range []string{`"rates_at"`, `"a_to_b"`, `"b_to_a"`, `"sent"`, `"received"`, `"utilization"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s", want)
		}
	}
}

// A stale end has no view; the other end keeps its own.
func TestLinksRatesStale(t *testing.T) {
	tn := newTelemetryNet(t)
	leaf := ifc("leaf1", "Ethernet0")
	tn.run(t, 6, sendSteady(t, tn.n, leaf))
	if err := tn.n.SetUnreachable("leaf1", true); err != nil {
		t.Fatal(err)
	}
	tn.run(t, 1, nil)

	var resp api.LinksResponse
	tn.getJSON(t, "/api/v1/links", &resp)
	l1 := link(t, leaf, ifc("spine1", "Ethernet0"))
	for _, l := range resp.Links {
		if link(t, l.A, l.B) != l1 {
			continue
		}
		if l.AToB.Sent != nil || l.BToA.Received != nil {
			t.Errorf("stale end leaf1 has a view: %+v", l)
		}
		if l.AToB.Received == nil || l.BToA.Sent == nil {
			t.Errorf("spine1 lost its view: %+v", l)
		}
		return
	}
	t.Errorf("%v not discovered (one-sided from spine1): %+v", l1, resp.Links)
}

func TestDeviceRates(t *testing.T) {
	tn := newTelemetryNet(t)
	leaf := ifc("leaf1", "Ethernet0")
	tn.run(t, 10, sendSteady(t, tn.n, leaf))

	var resp api.DeviceResponse
	body := tn.getJSON(t, "/api/v1/devices/leaf1", &resp)
	if !resp.RatesAt.Equal(tn.clk.Now()) {
		t.Errorf("rates_at = %v, want %v", resp.RatesAt, tn.clk.Now())
	}
	want := api.CounterStatus{Polled: true, LastSample: tn.clk.Now(), LastAttempt: tn.clk.Now()}
	if resp.Counters != want {
		t.Errorf("counters = %+v, want %+v", resp.Counters, want)
	}
	for _, f := range resp.Interfaces {
		if f.Rates == nil {
			t.Errorf("%s: no rates", f.Name)
			continue
		}
		wantBps := 0.0
		if f.Name == leaf.Name {
			wantBps = 8000
		}
		// On an idle Interface, To moves back over repeated values
		// (telemetry.WindowRates), so check it only on the busy one.
		if f.Rates.OutBps != wantBps || f.Rates.OutPps != wantBps/800 ||
			(wantBps > 0 && !f.Rates.To.Equal(tn.clk.Now())) {
			t.Errorf("%s: rates %+v, want %v b/s out", f.Name, *f.Rates, wantBps)
		}
	}
	if !strings.Contains(body, `"in_bps"`) {
		t.Errorf("body lacks in_bps: %s", body)
	}

	// Unreachable: stale counters, and no rates.
	if err := tn.n.SetUnreachable("leaf1", true); err != nil {
		t.Fatal(err)
	}
	tn.run(t, 1, nil)
	resp = api.DeviceResponse{}
	tn.getJSON(t, "/api/v1/devices/leaf1", &resp)
	c := resp.Counters
	if !c.Polled || !c.Stale || !strings.Contains(c.Error, "unreachable") ||
		!c.LastSample.Equal(tn.clk.Now().Add(-time.Second)) || !c.LastAttempt.Equal(tn.clk.Now()) {
		t.Errorf("counters = %+v, want stale since the read before last", c)
	}
	for _, f := range resp.Interfaces {
		if f.Rates != nil {
			t.Errorf("%s: rates %+v on an unreachable Device", f.Name, *f.Rates)
		}
	}
}

// Without a Collector there are no rates, but the fields are there.
func TestNoCounters(t *testing.T) {
	_, p := network(t)
	p.Poll(context.Background())
	src := source{p.Latest()}

	var links api.LinksResponse
	body := getJSON(t, src, "/api/v1/links", &links)
	if !strings.Contains(body, `"sent": null`) || links.RatesAt.IsZero() {
		t.Errorf("want null flows and a rates_at: %s", body)
	}
	var dev api.DeviceResponse
	body = getJSON(t, src, "/api/v1/devices/leaf1", &dev)
	if !strings.Contains(body, `"rates": null`) || dev.Counters != (api.CounterStatus{}) {
		t.Errorf("want null rates and unpolled counters: %s", body)
	}
	if strings.Contains(body, "last_sample") {
		t.Errorf("a zero last_sample is shown: %s", body)
	}
	var h api.HistoryResponse
	body = getJSON(t, src, "/api/v1/devices/leaf1/interfaces/Ethernet0/history", &h)
	if !strings.Contains(body, `"samples": []`) {
		t.Errorf("want an empty samples list: %s", body)
	}
}

func TestHistory(t *testing.T) {
	tn := newTelemetryNet(t)
	leaf := ifc("leaf1", "Ethernet0")
	path := "/api/v1/devices/leaf1/interfaces/Ethernet0/history"

	// Known from the pass, but no samples yet.
	tn.p.Poll(context.Background())
	var resp api.HistoryResponse
	body := tn.getJSON(t, path, &resp)
	if !strings.Contains(body, `"samples": []`) || !resp.Counters.Polled || !resp.Counters.Stale {
		t.Errorf("before counter polling: want no samples and stale counters: %s", body)
	}

	tn.run(t, 6, sendSteady(t, tn.n, leaf))
	resp = api.HistoryResponse{}
	body = tn.getJSON(t, path, &resp)
	if resp.Interface != leaf || resp.Seq != 2 || !resp.RatesAt.Equal(tn.clk.Now()) {
		t.Errorf("interface %v, seq %d, rates_at %v; want %v, 2, %v",
			resp.Interface, resp.Seq, resp.RatesAt, leaf, tn.clk.Now())
	}
	if len(resp.Samples) != 7 {
		t.Fatalf("%d samples, want 7: %s", len(resp.Samples), body)
	}
	if resp.Samples[0].Rates != nil {
		t.Errorf("first sample has rates %+v", *resp.Samples[0].Rates)
	}
	for i, s := range resp.Samples[1:] {
		if s.OutOctets != uint64(1000*(i+1)) || s.Rates == nil || s.Rates.OutBps != 8000 {
			t.Errorf("sample %d = %+v, rates %+v; want %d octets at 8000 b/s", i+1, s.Counters, s.Rates, 1000*(i+1))
		}
	}
	for _, want := range []string{`"out_octets"`, `"time"`, `"rates": null`, `"out_bps"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s", want)
		}
	}

	// since returns only newer samples.
	since := resp.Samples[4].Time
	resp = api.HistoryResponse{}
	tn.getJSON(t, path+"?since="+url.QueryEscape(since.Format(time.RFC3339Nano)), &resp)
	if len(resp.Samples) != 2 || !resp.Samples[0].Time.After(since) {
		t.Errorf("since %v: %d samples, want the 2 after it", since, len(resp.Samples))
	}
	resp = api.HistoryResponse{}
	tn.getJSON(t, path+"?since="+url.QueryEscape(tn.clk.Now().Format(time.RFC3339)), &resp)
	if len(resp.Samples) != 0 {
		t.Errorf("since now: %d samples, want none", len(resp.Samples))
	}
}

func TestHistoryErrors(t *testing.T) {
	tn := newTelemetryNet(t)
	tn.run(t, 2, nil)
	for _, tc := range []struct {
		path string
		want int
		in   string // the error names this
	}{
		{"/api/v1/devices/leaf9/interfaces/Ethernet0/history", http.StatusNotFound, "leaf9"},
		{"/api/v1/devices/host1/interfaces/eth0/history", http.StatusNotFound, "host1"},
		{"/api/v1/devices/leaf1/interfaces/Ethernet99/history", http.StatusNotFound, "Ethernet99"},
		{"/api/v1/devices/leaf1/interfaces/Ethernet0/history?since=yesterday", http.StatusBadRequest, "yesterday"},
		{"/api/v1/devices/leaf1/interfaces/Ethernet0", http.StatusNotFound, "endpoint"},
	} {
		code, body := tn.get(t, tc.path)
		var e api.ErrorResponse
		if code != tc.want || json.Unmarshal([]byte(body), &e) != nil || !strings.Contains(e.Error, tc.in) {
			t.Errorf("GET %s: status %d, body %s; want %d naming %s", tc.path, code, body, tc.want, tc.in)
		}
	}
}
