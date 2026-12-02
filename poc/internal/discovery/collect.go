package discovery

import (
	"context"
	"fmt"
	"sync"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
)

// Collect asks every Driver for its Interfaces and Neighbors, in
// parallel. It returns a Report for each Device that answered, and an
// error for each that did not.
//
// Interfaces are read before Neighbors, so that a link that goes down
// between the two reads is more likely to show as a stale neighbor on
// an oper-down Interface than as an up Interface with no neighbor.
func Collect(ctx context.Context, drivers []driver.Driver) (map[model.DeviceID]Report, map[model.DeviceID]error) {
	var (
		mu      sync.Mutex
		reports = map[model.DeviceID]Report{}
		errs    = map[model.DeviceID]error{}
		wg      sync.WaitGroup
	)
	for _, d := range drivers {
		wg.Go(func() {
			r, err := collectOne(ctx, d)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs[d.Device()] = err
				return
			}
			reports[d.Device()] = r
		})
	}
	wg.Wait()
	return reports, errs
}

func collectOne(ctx context.Context, d driver.Driver) (Report, error) {
	ifs, err := d.Interfaces(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("collecting from %s: %w", d.Device(), err)
	}
	nbs, err := d.Neighbors(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("collecting from %s: %w", d.Device(), err)
	}
	return Report{Interfaces: ifs, Neighbors: nbs}, nil
}
