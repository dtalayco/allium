// Command allium is the Allium proof-of-concept network controller.
//
// It polls the SONiC switches given by -switches, compares what it
// finds with the Intended topology from -topology (a sonic-lab
// topology.yml), and serves the result over the northbound API
// (docs/api.md) on -listen. It also polls each switch's counters every
// -counter-poll, keeps -history of them, and computes rates over
// -rate-window, which the API serves with the topology. The API also
// streams events: the topology after each pass, and rates every
// -event-rates. It runs until it receives an interrupt or termination
// signal, then exits cleanly.
//
// With no -switches it serves an empty network. With -fixture it runs
// the same controller against an in-memory fake network (a no-lab
// demo), whose optional traffic section keeps Links busy.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dtalayco/allium/poc/internal/api"
	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/driver/fake"
	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/poller"
	"github.com/dtalayco/allium/poc/internal/telemetry"
	"github.com/dtalayco/allium/poc/internal/vnet"
	"github.com/dtalayco/allium/poc/web"
)

// version is set at build time with
// -ldflags "-X main.version=<version>".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		if errors.Is(err, errFlagParse) {
			// The FlagSet has already printed the error and usage.
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "allium: %v\n", err)
		os.Exit(2)
	}
}

// errFlagParse marks errors the FlagSet has already reported to the
// user, so main does not print them again.
var errFlagParse = errors.New("parsing flags")

// run parses args and runs the controller until ctx is done.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("allium", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print version and exit")
	// The default binds loopback only (review round 1, F5): the API
	// is a control path, and a POC on a shared network should not
	// answer every interface by default. Pass -listen :8080 to serve
	// the LAN as before.
	listen := fs.String("listen", "127.0.0.1:8080", "`address` to serve the API on")
	interval := fs.Duration("poll", poller.DefaultInterval, "topology poll `interval`")
	counterInterval := fs.Duration("counter-poll", telemetry.DefaultInterval, "counter poll `interval`, per switch")
	history := fs.Duration("history", telemetry.DefaultHistory, "how much counter `history` to keep per Interface")
	window := fs.Duration("rate-window", telemetry.DefaultWindow, "`window` that counter rates are computed over")
	eventRates := fs.Duration("event-rates", 0, "`interval` between rates events on the event stream; at least -counter-poll, which is the default")
	switches := fs.String("switches", "",
		"SONiC switches to manage, as space-separated `name=host:port` pairs (the port of each switch's Redis)")
	fixture := fs.String("fixture", "",
		"fake Driver fixture `file`: run against an in-memory network instead of switches (a no-lab demo); -switches must be empty")
	topology := fs.String("topology", "", "sonic-lab topology.yml `file` to use as the Intended topology")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %w", errFlagParse, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	if _, err := fmt.Fprintf(stdout, "allium %s\n", version); err != nil {
		return fmt.Errorf("writing version: %w", err)
	}
	if *showVersion {
		return nil
	}

	cfgs, err := parseSwitches(*switches)
	if err != nil {
		return err
	}
	var fakeNet *fake.Network
	if *fixture != "" {
		if *switches != "" {
			return errors.New("-fixture and -switches are mutually exclusive")
		}
		fakeNet, err = fake.LoadFile(*fixture)
		if err != nil {
			return err
		}
	}
	var intended *model.Topology
	var lab *intent.SonicLab
	if *topology != "" {
		var err error
		lab, err = intent.LoadSonicLab(*topology)
		if err != nil {
			return err
		}
		intended = lab.Topology
	}
	if fakeNet != nil && lab == nil {
		// The no-lab demo: the fixture's cabling is the Intended
		// topology, so Virtual Networks have something to be
		// validated against.
		lab = &intent.SonicLab{Topology: fakeNet.Cabling()}
		intended = lab.Topology
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))

	chassis := &sonic.ChassisMap{}
	var sonics []*sonic.Driver
	var drivers []driver.Driver
	prepare := func(ctx context.Context) error { return sonic.LearnChassis(ctx, chassis, sonics...) }
	defer func() {
		for _, d := range drivers {
			_ = d.Close()
		}
	}()
	if fakeNet != nil {
		for _, dev := range fakeNet.Devices() {
			d, err := fakeNet.Driver(dev)
			if err != nil {
				return err
			}
			drivers = append(drivers, d)
		}
		prepare = func(context.Context) error { return nil }
	} else {
		for _, cfg := range cfgs {
			cfg.Chassis = chassis
			d, err := sonic.New(cfg)
			if err != nil {
				return err
			}
			sonics = append(sonics, d)
			drivers = append(drivers, d)
		}
	}

	p := poller.New(poller.Config{
		Drivers:  drivers,
		Intended: intended,
		Interval: *interval,
		// The controller cannot tell when a switch has been recreated
		// with a new chassis ID, so it re-learns them on every pass.
		Prepare: prepare,
		Logger:  logger,
	})

	counters, err := telemetry.New(telemetry.Config{
		Drivers:  drivers,
		Interval: *counterInterval,
		History:  *history,
		Window:   *window,
		Logger:   logger,
	})
	if err != nil {
		return err
	}

	if *eventRates == 0 {
		*eventRates = *counterInterval
	}
	if *eventRates < *counterInterval {
		return fmt.Errorf("-event-rates %v is shorter than -counter-poll %v", *eventRates, *counterInterval)
	}
	apiSrv := api.New(api.Config{Source: p, Counters: counters, Intended: lab, RatesInterval: *eventRates, Logger: logger,
		VNet: vnet.NewStore(),
		Drivers: func(id model.DeviceID) (driver.Driver, bool) {
			for _, d := range drivers {
				if d.Device() == id {
					return d, true
				}
			}
			return nil, false
		},
	})

	// The API keeps its /api/v1 paths; everything else serves the
	// heat map. apiSrv's own mux already answers /api/ with JSON
	// errors, so mounting it under /api/ changes nothing for clients.
	root := http.NewServeMux()
	root.Handle("/api/", apiSrv)
	root.Handle("/", http.FileServerFS(web.Files))

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("listening: %w", err)
	}
	srv := &http.Server{Handler: root, ReadHeaderTimeout: 10 * time.Second}
	if _, err := fmt.Fprintf(stdout, "allium: serving the API on %s\n", ln.Addr()); err != nil {
		_ = ln.Close()
		return fmt.Errorf("writing address: %w", err)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	wg.Go(func() { _ = p.Run(ctx) })
	wg.Go(func() { _ = counters.Run(ctx) })
	if fakeNet != nil {
		wg.Go(func() { fakeNet.Run(ctx) })
	}
	// Run ends the event streams when ctx is done, which lets Shutdown
	// finish.
	wg.Go(func() { _ = apiSrv.Run(ctx) })
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case <-ctx.Done():
	case err = <-serveErr:
		err = fmt.Errorf("serving the API: %w", err)
	}
	cancel()
	shutdownCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	if serr := srv.Shutdown(shutdownCtx); serr != nil && err == nil {
		err = fmt.Errorf("shutting down the API: %w", serr)
	}
	wg.Wait()
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(stdout, "allium: shutting down"); err != nil {
		return fmt.Errorf("writing shutdown message: %w", err)
	}
	return nil
}

// parseSwitches parses -switches: "leaf1=172.18.0.8:6380 leaf2=...".
func parseSwitches(spec string) ([]sonic.Config, error) {
	var cfgs []sonic.Config
	seen := map[string]bool{}
	for _, entry := range strings.Fields(spec) {
		name, addr, ok := strings.Cut(entry, "=")
		if !ok || name == "" || addr == "" {
			return nil, fmt.Errorf("-switches: %q is not name=host:port", entry)
		}
		if seen[name] {
			return nil, fmt.Errorf("-switches: %s is listed twice", name)
		}
		seen[name] = true
		cfgs = append(cfgs, sonic.Config{Device: model.DeviceID(name), Addr: addr})
	}
	return cfgs, nil
}
