// Package telemetry polls Interface counters and keeps a short
// history of samples (doc/poc.md, G-4).
//
// Counters are polled separately from the topology pass, and each
// Device on its own schedule, so that one slow or unreachable Device
// delays only its own samples. (In M1, one unreachable switch held
// every switch's topology data back by about 10 s; see
// doc/poc-notes/m1-read-the-network.md.)
package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
)

// Defaults and limits for Config.
const (
	DefaultInterval = 1 * time.Second
	DefaultHistory  = 5 * time.Minute

	// MinInterval is the shortest Interval New accepts. SONiC
	// refreshes counters about once a second, so polling faster than
	// this gains nothing, and it bounds the history's memory.
	MinInterval = 100 * time.Millisecond

	// MaxSamples is the most samples New keeps per Interface.
	MaxSamples = 10_000
)

// Config configures a Collector.
type Config struct {
	// Drivers are the Managed Devices' Drivers. The Collector does
	// not close them.
	Drivers []driver.Driver

	// Interval is the time between the starts of two counter reads
	// of one Device. Zero means DefaultInterval. SONiC refreshes its
	// counters about once a second (assumption A1), so polling much
	// faster gains nothing.
	Interval time.Duration

	// History is how much history to keep per Interface, as a
	// duration. The Collector keeps History/Interval + 1 samples.
	// Zero means DefaultHistory.
	History time.Duration

	// Window is how far back rates look (see WindowRates). Zero
	// means DefaultWindow, or History if that is shorter. It must be
	// at least twice Interval, so that a read that runs a little late
	// still leaves two samples in it, and at most History.
	Window time.Duration

	// Logger receives a Device's read failures and recoveries, once
	// per change. Nil means slog.Default().
	Logger *slog.Logger

	// Now returns the current time, for Status.LastAttempt. Nil means
	// time.Now in UTC. Tests set it to the fake Driver's clock, so that
	// LastAttempt and LastSample come from the same clock.
	Now func() time.Time
}

// Status is the state of one Device's counter polling.
type Status struct {
	// LastSample is when the last successful read was taken (the
	// samples' Time). It is zero if no read has succeeded yet.
	LastSample time.Time `json:"last_sample"`

	// Err is the error from the latest read, or nil if it succeeded.
	// While Err is set, the Device's samples are stale: its history
	// is kept, but stops at LastSample.
	Err error `json:"-"`

	// LastAttempt is when the latest read finished, successful or
	// not. It is zero before the first read.
	LastAttempt time.Time `json:"last_attempt"`
}

// utcNow is the default clock: the time in UTC, as samples are
// stamped.
func utcNow() time.Time { return time.Now().UTC() }

// Stale reports whether the latest read failed, or none has
// succeeded yet.
func (s Status) Stale() bool { return s.Err != nil || s.LastSample.IsZero() }

// Collector polls counters and holds their history. It is safe for
// concurrent use.
type Collector struct {
	cfg     Config
	size    int // samples kept per Interface
	devices map[model.DeviceID]*device
}

// device is one Device's history and status. mu guards both, so that
// a reader sees all of one read's samples or none of them.
type device struct {
	d      driver.Driver
	mu     sync.RWMutex
	status Status
	ifs    map[string]*ring
	reads  uint64 // successful reads so far
}

// New returns a Collector. It does not start polling; call Run or
// Poll. It returns an error if Interval is below MinInterval, if
// History would need more than MaxSamples samples per Interface, or
// if Window is not between twice Interval and History.
func New(cfg Config) (*Collector, error) {
	if cfg.Interval == 0 {
		cfg.Interval = DefaultInterval
	}
	if cfg.History == 0 {
		cfg.History = DefaultHistory
	}
	if cfg.Window == 0 {
		cfg.Window = min(DefaultWindow, cfg.History)
	}
	if cfg.Interval < MinInterval {
		return nil, fmt.Errorf("telemetry: counter poll interval %v is below the minimum, %v", cfg.Interval, MinInterval)
	}
	if cfg.History < 0 {
		return nil, fmt.Errorf("telemetry: negative history %v", cfg.History)
	}
	if cfg.Window < 2*cfg.Interval || cfg.Window > cfg.History {
		return nil, fmt.Errorf("telemetry: rate window %v must be between twice the poll interval (%v) and the history (%v)",
			cfg.Window, 2*cfg.Interval, cfg.History)
	}
	size := cfg.History/cfg.Interval + 1
	if size > MaxSamples {
		return nil, fmt.Errorf("telemetry: %v of history at %v needs %d samples per Interface; the most is %d",
			cfg.History, cfg.Interval, size, MaxSamples)
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = utcNow
	}
	c := &Collector{
		cfg:     cfg,
		size:    int(size),
		devices: make(map[model.DeviceID]*device, len(cfg.Drivers)),
	}
	for _, d := range cfg.Drivers {
		c.devices[d.Device()] = &device{d: d, ifs: map[string]*ring{}}
	}
	return c, nil
}

// Run polls each Device every Interval, each in its own goroutine,
// until ctx is done. A read that overruns the Interval delays only
// that Device's next read. Run returns ctx's error once every
// Device's loop has stopped.
func (c *Collector) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	for _, dev := range c.devices {
		wg.Go(func() {
			t := time.NewTicker(c.cfg.Interval)
			defer t.Stop()
			for {
				c.read(ctx, dev)
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		})
	}
	wg.Wait()
	return ctx.Err()
}

// Poll reads every Device's counters once, in parallel, and returns
// when all reads are done. Tests use it instead of Run. It is safe to
// call concurrently with readers, but not with Run.
func (c *Collector) Poll(ctx context.Context) {
	var wg sync.WaitGroup
	for _, dev := range c.devices {
		wg.Go(func() { c.read(ctx, dev) })
	}
	wg.Wait()
}

// read reads one Device's counters and records them.
func (c *Collector) read(ctx context.Context, dev *device) {
	cs, err := dev.d.Counters(ctx)
	if ctx.Err() != nil {
		return // shutting down; not a Device failure
	}
	now := c.cfg.Now()

	dev.mu.Lock()
	defer dev.mu.Unlock()
	was := dev.status.Err
	dev.status.LastAttempt = now
	dev.status.Err = err
	switch {
	case err != nil && was == nil:
		c.cfg.Logger.Warn("telemetry: counter read failed; samples are stale",
			"device", dev.d.Device(), "err", err)
	case err == nil && was != nil:
		c.cfg.Logger.Info("telemetry: counter reads recovered", "device", dev.d.Device())
	}
	if err != nil {
		return
	}
	dev.reads++
	for name, s := range cs {
		r := dev.ifs[name]
		if r == nil {
			r = newRing(c.size)
			dev.ifs[name] = r
		}
		r.add(s)
		r.read = dev.reads
		if s.Time.After(dev.status.LastSample) {
			dev.status.LastSample = s.Time
		}
	}
}

// Devices returns the Devices being polled, sorted.
func (c *Collector) Devices() []model.DeviceID {
	return slices.Sorted(maps.Keys(c.devices))
}

// Status returns a Device's polling status. ok is false if the Device
// is not polled.
func (c *Collector) Status(id model.DeviceID) (s Status, ok bool) {
	dev := c.devices[id]
	if dev == nil {
		return Status{}, false
	}
	dev.mu.RLock()
	defer dev.mu.RUnlock()
	return dev.status, true
}

// History returns an Interface's samples, oldest first. The slice is
// a copy. It is empty if the Interface has no samples yet. Check
// Status to tell whether the newest one is current.
func (c *Collector) History(i model.InterfaceID) []model.Counters {
	dev := c.devices[i.Device]
	if dev == nil {
		return nil
	}
	dev.mu.RLock()
	defer dev.mu.RUnlock()
	return dev.ifs[i.Name].all()
}

// Latest returns an Interface's newest sample. ok is false if it has
// none.
func (c *Collector) Latest(i model.InterfaceID) (s model.Counters, ok bool) {
	dev := c.devices[i.Device]
	if dev == nil {
		return model.Counters{}, false
	}
	dev.mu.RLock()
	defer dev.mu.RUnlock()
	return dev.ifs[i.Name].latest()
}

// Rates returns an Interface's rates over the Window (see
// WindowRates). ok is false if there are none: the Device's samples
// are stale, the Interface was missing from its latest read, or there
// are not yet two samples since the Interface's counters last reset.
func (c *Collector) Rates(i model.InterfaceID) (r Rates, ok bool) {
	dev := c.devices[i.Device]
	if dev == nil {
		return Rates{}, false
	}
	dev.mu.RLock()
	defer dev.mu.RUnlock()
	ring := dev.ifs[i.Name]
	if dev.status.Stale() || ring == nil || ring.read != dev.reads {
		return Rates{}, false
	}
	// The tolerance is the Device's refresh period, not the poll
	// interval: reads further apart than that always straddle a
	// refresh, so a repeat between them means the Interface was idle.
	return WindowRates(ring.all(), c.cfg.Window, RefreshPeriod)
}

// ring is a fixed-size buffer of samples that overwrites the oldest
// once full. A nil *ring is empty.
type ring struct {
	buf  []model.Counters
	next int // where the next sample goes
	full bool
	read uint64 // the Device read that added the newest sample
}

func newRing(size int) *ring { return &ring{buf: make([]model.Counters, size)} }

func (r *ring) add(s model.Counters) {
	r.buf[r.next] = s
	r.next++
	if r.next == len(r.buf) {
		r.next = 0
		r.full = true
	}
}

// all returns the samples, oldest first, as a new slice.
func (r *ring) all() []model.Counters {
	if r == nil {
		return nil
	}
	if !r.full {
		return slices.Clone(r.buf[:r.next])
	}
	return append(slices.Clone(r.buf[r.next:]), r.buf[:r.next]...)
}

func (r *ring) latest() (model.Counters, bool) {
	if r == nil || (!r.full && r.next == 0) {
		return model.Counters{}, false
	}
	i := r.next - 1
	if i < 0 {
		i = len(r.buf) - 1
	}
	return r.buf[i], true
}
