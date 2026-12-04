package telemetry

import (
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
)

// DefaultWindow is the rate window when Config.Window is zero.
const DefaultWindow = 5 * time.Second

// RefreshPeriod is how often a Device refreshes its counters. SONiC
// does so about once a second (assumption A1), and records no time,
// so a sample can be up to this old when it is read.
const RefreshPeriod = time.Second

// Rates are an Interface's counter rates over a window, per second.
// Bps counts bits, from octets; Pps counts packets.
type Rates struct {
	InBps             float64 `json:"in_bps"`
	OutBps            float64 `json:"out_bps"`
	InPps             float64 `json:"in_pps"`
	OutPps            float64 `json:"out_pps"`
	InErrorsPerSec    float64 `json:"in_errors_per_sec"`
	OutErrorsPerSec   float64 `json:"out_errors_per_sec"`
	InDiscardsPerSec  float64 `json:"in_discards_per_sec"`
	OutDiscardsPerSec float64 `json:"out_discards_per_sec"`

	// From and To are the times of the two samples the rates are
	// computed between.
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// WindowRates computes rates from h, an Interface's samples oldest
// first, over about the last window of them.
//
// The rates are the difference between two samples, divided by the
// time between them. The newer one is the newest sample, and the
// older one is the oldest sample no more than window before it. Each
// end then moves back over samples that repeat its values, as long
// as they are within refresh (with 50% slack) of it: such a repeat is
// taken to be a read that saw no counter refresh, so the earliest
// sample with the values is closest to when the Device counted them.
// This keeps a read that misses a refresh from making the rate jump.
// Over idle stretches longer than refresh the samples are kept, so
// that sparse traffic is averaged over the whole window.
//
// A sample lower than the one before it, in any counter, is a reset
// (the port was recreated, a counter wrapped, or the Device
// restarted). The window never spans a reset: rates start again from
// the first sample after it. ok is false if there are not two samples
// to compute from, so a reset gives no rate for one interval rather
// than a negative or huge one.
func WindowRates(h []model.Counters, window, refresh time.Duration) (r Rates, ok bool) {
	n := len(h) - 1
	if n < 1 {
		return Rates{}, false
	}
	// first is the first sample after the last reset.
	first := 0
	for i := n; i > 0; i-- {
		if lower(h[i], h[i-1]) {
			first = i
			break
		}
	}
	// b is the oldest sample in the window.
	b := n
	for b > first && !h[b-1].Time.Before(h[n].Time.Add(-window)) {
		b--
	}
	if b == n {
		return Rates{}, false
	}
	tol := refresh + refresh/2
	// Move each end back to the first sample with its values. Equal
	// samples are never a reset, so start stays at or after first.
	end := n
	for end-1 > b && sameCounts(h[end-1], h[n]) && h[n].Time.Sub(h[end-1].Time) <= tol {
		end--
	}
	start := b
	for start > first && sameCounts(h[start-1], h[b]) && h[b].Time.Sub(h[start-1].Time) <= tol {
		start--
	}
	s, e := h[start], h[end]
	secs := e.Time.Sub(s.Time).Seconds()
	if secs <= 0 {
		return Rates{}, false
	}
	rate := func(a, b uint64) float64 { return float64(b-a) / secs }
	return Rates{
		InBps:             8 * rate(s.InOctets, e.InOctets),
		OutBps:            8 * rate(s.OutOctets, e.OutOctets),
		InPps:             rate(s.InPackets, e.InPackets),
		OutPps:            rate(s.OutPackets, e.OutPackets),
		InErrorsPerSec:    rate(s.InErrors, e.InErrors),
		OutErrorsPerSec:   rate(s.OutErrors, e.OutErrors),
		InDiscardsPerSec:  rate(s.InDiscards, e.InDiscards),
		OutDiscardsPerSec: rate(s.OutDiscards, e.OutDiscards),
		From:              s.Time,
		To:                e.Time,
	}, true
}

// counts is a sample's counter values, without its Time.
func counts(c model.Counters) [8]uint64 {
	return [8]uint64{
		c.InOctets, c.OutOctets, c.InPackets, c.OutPackets,
		c.InErrors, c.OutErrors, c.InDiscards, c.OutDiscards,
	}
}

func sameCounts(a, b model.Counters) bool { return counts(a) == counts(b) }

// lower reports whether any counter in b is lower than in a.
func lower(b, a model.Counters) bool {
	cb, ca := counts(b), counts(a)
	for i := range cb {
		if cb[i] < ca[i] {
			return true
		}
	}
	return false
}

// Flow is the traffic in one direction of a Link, as one end counts
// it.
type Flow struct {
	Bps float64 `json:"bps"`
	Pps float64 `json:"pps"`

	// Utilization is Bps divided by the end's speed, from 0 to about
	// 1. It is nil if the speed is unknown.
	Utilization *float64 `json:"utilization"`
}

// Direction is the traffic from one end of a Link to the other.
type Direction struct {
	From model.InterfaceID `json:"from"`
	To   model.InterfaceID `json:"to"`

	// Sent is the traffic as From counts it (its out counters), and
	// Received as To counts it (its in counters). They should agree
	// within the window. Each is nil if that end has no rate.
	Sent     *Flow `json:"sent"`
	Received *Flow `json:"received"`
}

// LinkRates are a Link's rates in each direction.
type LinkRates struct {
	Link model.Link `json:"link"`
	AB   Direction  `json:"a_to_b"`
	BA   Direction  `json:"b_to_a"`
}

// LinkRates returns l's rates in each direction, with each end's
// view. op supplies oper state and speeds, normally from the latest
// topology pass. If either end is known to be not oper up, the Link
// is down and has no rates. An end with no rates (see Rates), such as
// one on an unmanaged Device or one with stale samples, has no view.
func (c *Collector) LinkRates(l model.Link, op *model.Operational) LinkRates {
	a, b := l.A(), l.B()
	lr := LinkRates{
		Link: l,
		AB:   Direction{From: a, To: b},
		BA:   Direction{From: b, To: a},
	}
	for _, end := range l.Ends() {
		if s, ok := op.Interface(end); ok && s.Oper != model.OperUp {
			return lr
		}
	}
	flow := func(i model.InterfaceID, bps, pps float64) *Flow {
		f := &Flow{Bps: bps, Pps: pps}
		if s, ok := op.Interface(i); ok && s.SpeedBps > 0 {
			u := bps / float64(s.SpeedBps)
			f.Utilization = &u
		}
		return f
	}
	if r, ok := c.Rates(a); ok {
		lr.AB.Sent = flow(a, r.OutBps, r.OutPps)
		lr.BA.Received = flow(a, r.InBps, r.InPps)
	}
	if r, ok := c.Rates(b); ok {
		lr.BA.Sent = flow(b, r.OutBps, r.OutPps)
		lr.AB.Received = flow(b, r.InBps, r.InPps)
	}
	return lr
}
