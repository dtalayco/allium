// Package sonic implements driver.Driver for SONiC switches by
// reading SONiC's Redis databases.
//
// Reading Redis remotely is a lab-only assumption (A2 in
// doc/poc-notes/m0-sonic-access.md): production SONiC does not expose
// Redis, and the lab switches get a TCP forwarder from
// poc/lab/switch-init.sh. The access method is kept inside this
// package so it can change (to SSH or gNMI) without touching the
// core. The keys it reads are listed in that note (assumption A4).
//
// LLDP neighbors are identified by chassis ID. LLDP's system name is
// not usable in the lab, where it is a random container ID, so a
// ChassisMap shared by all SONiC Drivers maps chassis IDs to
// DeviceIDs. LearnChassis fills it.
//
// So far the Driver implements Interfaces and Neighbors. Counters
// returns an error wrapping errors.ErrUnsupported.
package sonic

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/redis"
)

// DBs are SONiC's Redis database numbers, from the switch's
// /var/run/redis/sonic-db/database_config.json. The Driver cannot
// read that file over Redis, so it takes the numbers as config.
type DBs struct {
	Appl, Counters, Config, State int
}

// DefaultDBs are the database numbers of the SONiC images in
// sonic-lab, which match SONiC's defaults.
var DefaultDBs = DBs{Appl: 0, Counters: 2, Config: 4, State: 6}

// DefaultTimeout bounds each Driver call when Config.Timeout is zero.
const DefaultTimeout = 5 * time.Second

// Config describes one SONiC switch.
type Config struct {
	// Device is the switch's DeviceID. Required.
	Device model.DeviceID

	// Addr is the "host:port" of the switch's Redis server.
	// Required.
	Addr string

	// DBs are the database numbers. The zero value means DefaultDBs.
	DBs DBs

	// Timeout bounds each call. A call that does not finish in time
	// returns an error wrapping driver.ErrUnreachable. Zero means
	// DefaultTimeout.
	Timeout time.Duration

	// Chassis maps LLDP chassis IDs to DeviceIDs, to identify
	// neighbors. It is usually shared by all SONiC Drivers and filled
	// by LearnChassis. If nil, every neighbor's RemoteDevice is empty.
	Chassis *ChassisMap
}

// Driver is a driver.Driver for one SONiC switch.
type Driver struct {
	id      model.DeviceID
	addr    string
	dbs     DBs
	timeout time.Duration
	client  *redis.Client
	chassis *ChassisMap
	closed  atomic.Bool
}

var _ driver.Driver = (*Driver)(nil)

// New returns a Driver for the switch cfg describes. It does not
// connect until the first call, so an unreachable switch is reported
// then.
func New(cfg Config) (*Driver, error) {
	if cfg.Device == "" {
		return nil, errors.New("sonic driver: empty Device")
	}
	if cfg.Addr == "" {
		return nil, fmt.Errorf("sonic driver for %s: empty Addr", cfg.Device)
	}
	if cfg.DBs == (DBs{}) {
		cfg.DBs = DefaultDBs
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	return &Driver{
		id:      cfg.Device,
		addr:    cfg.Addr,
		dbs:     cfg.DBs,
		timeout: cfg.Timeout,
		client:  redis.New(cfg.Addr),
		chassis: cfg.Chassis,
	}, nil
}

// Device returns the switch's DeviceID.
func (d *Driver) Device() model.DeviceID { return d.id }

// Close closes the connection to the switch. It may be called more
// than once.
func (d *Driver) Close() error {
	d.closed.Store(true)
	if err := d.client.Close(); err != nil {
		return fmt.Errorf("sonic device %s: %w", d.id, err)
	}
	return nil
}

// begin checks ctx and the Driver's state, then returns a context
// bounded by the Driver's timeout.
func (d *Driver) begin(ctx context.Context, op string) (context.Context, context.CancelFunc, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, fmt.Errorf("sonic device %s: %s: %w", d.id, op, err)
	}
	if d.closed.Load() {
		return nil, nil, fmt.Errorf("sonic device %s: %s: %w", d.id, op, driver.ErrClosed)
	}
	callCtx, cancel := context.WithTimeout(ctx, d.timeout)
	return callCtx, cancel, nil
}

// fail wraps err from a Redis request made with callCtx, a child of
// ctx, to meet the Driver error contract.
func (d *Driver) fail(ctx, callCtx context.Context, op string, err error) error {
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("sonic device %s: %s: %w", d.id, op, ctx.Err())
	case pastDeadline(ctx):
		// The caller's deadline passed, but its timer has not fired.
		return fmt.Errorf("sonic device %s: %s: %w", d.id, op, context.DeadlineExceeded)
	case errors.Is(err, redis.ErrClosed):
		return fmt.Errorf("sonic device %s: %s: %w", d.id, op, driver.ErrClosed)
	case callCtx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		// Our timeout, not the caller's: report it without wrapping
		// context.DeadlineExceeded, which would look like the
		// caller's.
		return fmt.Errorf("sonic device %s: %s: %w: no reply from %s within %v",
			d.id, op, driver.ErrUnreachable, d.addr, d.timeout)
	case errors.Is(err, redis.ErrConnection):
		return fmt.Errorf("sonic device %s: %s: %w: %w", d.id, op, driver.ErrUnreachable, err)
	default:
		return fmt.Errorf("sonic device %s: %s: %w", d.id, op, err)
	}
}

// pastDeadline reports whether ctx has a deadline that has passed,
// even if ctx is not yet marked done.
func pastDeadline(ctx context.Context) bool {
	dl, ok := ctx.Deadline()
	return ok && !time.Now().Before(dl)
}

const (
	configPortPrefix = "PORT|"       // CONFIG_DB PORT|<name>
	applPortPrefix   = "PORT_TABLE:" // APPL_DB PORT_TABLE:<name>
)

// Interfaces returns the switch's ports, sorted by name.
//
// The port list comes from CONFIG_DB PORT|<name>, so APPL_DB's
// non-port keys (PortConfigDone, PortInitDone) are not listed. State
// comes from APPL_DB PORT_TABLE:<name>, which reflects what SONiC has
// applied. While a port is being created it may have no APPL_DB entry
// yet; then admin state, speed and MTU come from CONFIG_DB and oper
// state is unknown. Values that are missing or do not parse are
// reported as unknown (zero).
//
// A SONiC switch always has ports, so if CONFIG_DB lists none,
// Interfaces returns an error rather than an empty list. That happens
// when Config.DBs is wrong, or before the switch has loaded its
// configuration.
func (d *Driver) Interfaces(ctx context.Context) ([]driver.Interface, error) {
	const op = "interfaces"
	callCtx, cancel, err := d.begin(ctx, op)
	if err != nil {
		return nil, err
	}
	defer cancel()

	keys, err := d.client.Scan(callCtx, d.dbs.Config, configPortPrefix+"*")
	if err != nil {
		return nil, d.fail(ctx, callCtx, op, err)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("sonic device %s: %s: no %s* keys in CONFIG_DB (database %d)",
			d.id, op, configPortPrefix, d.dbs.Config)
	}
	portNames := make([]string, len(keys))
	for i, k := range keys {
		portNames[i] = strings.TrimPrefix(k, configPortPrefix)
	}
	slices.Sort(portNames)
	portNames = slices.Compact(portNames)

	configKeys := make([]string, len(portNames))
	applKeys := make([]string, len(portNames))
	for i, n := range portNames {
		configKeys[i] = configPortPrefix + n
		applKeys[i] = applPortPrefix + n
	}
	configs, err := d.client.HGetAll(callCtx, d.dbs.Config, configKeys...)
	if err != nil {
		return nil, d.fail(ctx, callCtx, op, err)
	}
	appls, err := d.client.HGetAll(callCtx, d.dbs.Appl, applKeys...)
	if err != nil {
		return nil, d.fail(ctx, callCtx, op, err)
	}

	out := make([]driver.Interface, len(portNames))
	for i, name := range portNames {
		out[i] = toInterface(name, appls[i], configs[i])
	}
	return out, nil
}

// toInterface builds an Interface from its APPL_DB and CONFIG_DB
// hashes, preferring APPL_DB.
func toInterface(name string, appl, config map[string]string) driver.Interface {
	get := func(field string) string {
		if v, ok := appl[field]; ok {
			return v
		}
		return config[field]
	}
	f := driver.Interface{
		Name:  name,
		Admin: model.AdminState(state(get("admin_status"))),
		Oper:  model.OperState(state(appl["oper_status"])),
	}
	// The bound keeps the conversion from overflowing; it is far
	// above any real speed.
	if mbps, err := strconv.ParseUint(get("speed"), 10, 64); err == nil && mbps <= 1<<40 {
		f.SpeedBps = mbps * 1_000_000 // SONiC reports Mbps
	}
	if mtu, err := strconv.ParseUint(get("mtu"), 10, 32); err == nil {
		f.MTU = uint32(mtu)
	}
	return f
}

// state returns "up" or "down" for SONiC's status values, and "" for
// anything else.
func state(s string) string {
	switch s {
	case "up", "down":
		return s
	}
	return ""
}

// Counters is not implemented yet. It returns an error wrapping
// errors.ErrUnsupported.
func (d *Driver) Counters(ctx context.Context) (map[string]model.Counters, error) {
	return nil, d.unsupported(ctx, "counters")
}

func (d *Driver) unsupported(ctx context.Context, op string) error {
	_, cancel, err := d.begin(ctx, op)
	if err != nil {
		return err
	}
	cancel()
	return fmt.Errorf("sonic device %s: %s: %w", d.id, op, errors.ErrUnsupported)
}
