package telemetry

import (
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
)

// Sample is one counter sample, with the rates over the window that
// ends at it.
type Sample struct {
	model.Counters

	// Rates are WindowRates over the samples up to and including this
	// one. Nil if there are none, as for the first sample and the
	// first after a reset.
	Rates *Rates `json:"rates"`
}

// SeriesRates returns, for each sample in h, WindowRates over the
// samples up to and including it: the rates as they were when that
// sample was the newest. A nil entry has no rates.
//
// Each sample looks back only window plus refresh with 50% slack,
// which is as far as WindowRates can reach, so the cost is linear in
// len(h) for a given window. This assumes sample times do not go
// backwards, which holds for one Device's reads.
func SeriesRates(h []model.Counters, window, refresh time.Duration) []*Rates {
	out := make([]*Rates, len(h))
	reach := window + refresh + refresh/2
	lo := 0
	for i := range h {
		for lo < i && h[lo].Time.Before(h[i].Time.Add(-reach)) {
			lo++
		}
		if r, ok := WindowRates(h[lo:i+1], window, refresh); ok {
			out[i] = &r
		}
	}
	return out
}

// RatedHistory returns an Interface's samples, oldest first, each with
// the rates over the Window that ends at it (see SeriesRates). It is
// empty if the Interface has no samples. As with History, check
// Status to tell whether the newest sample is current.
func (c *Collector) RatedHistory(i model.InterfaceID) []Sample {
	h := c.History(i)
	if len(h) == 0 {
		return nil
	}
	rates := SeriesRates(h, c.cfg.Window, RefreshPeriod)
	out := make([]Sample, len(h))
	for k := range h {
		out[k] = Sample{Counters: h[k], Rates: rates[k]}
	}
	return out
}

// Now returns the current time from the Collector's clock
// (Config.Now). Rates computed now are as of this time.
func (c *Collector) Now() time.Time { return c.cfg.Now() }
