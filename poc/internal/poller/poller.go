// Package poller reads the network on an interval and publishes each
// pass as a Snapshot: Discovered and Operational State from the
// Drivers, and the differences from Intended State.
package poller

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dtalayco/allium/poc/internal/discovery"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/model"
)

// DefaultInterval is the poll interval when Config.Interval is zero.
const DefaultInterval = 5 * time.Second

// Config configures a Poller.
type Config struct {
	// Drivers are the Managed Devices' Drivers. The Poller does not
	// close them.
	Drivers []driver.Driver

	// Intended is the Intended topology. If nil, passes are not
	// compared with intent, and Snapshot.Discrepancies is nil.
	Intended *model.Topology

	// Interval is the time between the starts of two passes. Zero
	// means DefaultInterval.
	Interval time.Duration

	// Prepare, if set, runs at the start of each pass, before the
	// Drivers are read. The SONiC Driver uses it to re-learn chassis
	// IDs (sonic.LearnChassis), which must follow a switch being
	// recreated. An error is logged, and the pass goes on.
	Prepare func(ctx context.Context) error

	// Logger receives Prepare errors and failed passes. Nil means
	// slog.Default().
	Logger *slog.Logger

	// Now returns the current time. Nil means time.Now in UTC. Tests
	// set it.
	Now func() time.Time
}

// Snapshot is the result of one pass. A published Snapshot is never
// changed, so readers need no locking.
type Snapshot struct {
	// Seq numbers passes from 1.
	Seq uint64

	// Time is when the pass started.
	Time time.Time

	// Managed lists the Managed Devices, sorted.
	Managed []model.DeviceID

	// Errors holds the error for each Managed Device that could not
	// be read in this pass. Such a Device is absent from
	// Discovered.Operational, and appears in Discovered.Topology only
	// as the far end of one-sided Links.
	Errors map[model.DeviceID]error

	// Discovered is Discovered and Operational State, with the
	// neighbor reports that did not become Links. Nil if Err is set.
	Discovered *discovery.Result

	// Intended is Config.Intended.
	Intended *model.Topology

	// Discrepancies are the differences between Intended and
	// Discovered, or nil if there is no Intended topology or Err is
	// set.
	Discrepancies []intent.Discrepancy

	// Err is set if the pass failed as a whole (Discovered State could
	// not be built). Per-Device failures are in Errors instead.
	Err error
}

// Poller runs passes and holds the latest Snapshot.
type Poller struct {
	cfg     Config
	managed []model.DeviceID
	latest  atomic.Pointer[Snapshot]
	seq     atomic.Uint64

	mu   sync.Mutex
	next chan struct{} // closed when the next Snapshot is published
}

// New returns a Poller. It does not start polling; call Run or Poll.
func New(cfg Config) *Poller {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	p := &Poller{cfg: cfg}
	for _, d := range cfg.Drivers {
		p.managed = append(p.managed, d.Device())
	}
	slices.Sort(p.managed)
	return p
}

// Latest returns the latest Snapshot, or nil before the first pass
// completes.
func (p *Poller) Latest() *Snapshot { return p.latest.Load() }

// Next returns a channel that is closed when the next Snapshot is
// published. To wait for a Snapshot newer than one you have, call
// Next before Latest, so that a pass in between is not missed.
func (p *Poller) Next() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.next == nil {
		p.next = make(chan struct{})
	}
	return p.next
}

// Run polls once at once, then every Interval, until ctx is done. A
// pass that overruns the Interval delays the next one; passes never
// overlap. Run returns ctx's error.
func (p *Poller) Run(ctx context.Context) error {
	t := time.NewTicker(p.cfg.Interval)
	defer t.Stop()
	for {
		p.Poll(ctx)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Poll runs one pass, publishes its Snapshot, and returns it. If ctx
// is done before or during the pass, the Snapshot records the
// Devices that could not be read as errors, like any other failure.
// Poll is safe to call concurrently with Latest, but not with itself
// or Run.
func (p *Poller) Poll(ctx context.Context) *Snapshot {
	s := &Snapshot{
		Seq:      p.seq.Add(1),
		Time:     p.cfg.Now(),
		Managed:  p.managed,
		Intended: p.cfg.Intended,
	}
	if p.cfg.Prepare != nil {
		if err := p.cfg.Prepare(ctx); err != nil {
			p.cfg.Logger.Warn("poll: prepare", "pass", s.Seq, "err", err)
		}
	}
	reports, errs := discovery.Collect(ctx, p.cfg.Drivers)
	s.Errors = errs
	res, err := discovery.Build(reports)
	if err != nil {
		s.Err = fmt.Errorf("pass %d: %w", s.Seq, err)
		p.cfg.Logger.Error("poll", "err", s.Err)
	} else {
		s.Discovered = res
		if p.cfg.Intended != nil {
			s.Discrepancies = intent.Compare(p.cfg.Intended, res.Topology, res.Operational, p.managed)
		}
	}
	p.latest.Store(s)
	p.mu.Lock()
	if p.next != nil {
		close(p.next)
		p.next = nil
	}
	p.mu.Unlock()
	return s
}
