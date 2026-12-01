// Command allium is the Allium proof-of-concept network controller.
//
// For now it only prints its version and runs until it receives an
// interrupt or termination signal, then exits cleanly.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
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

	<-ctx.Done()
	if _, err := fmt.Fprintln(stdout, "allium: shutting down"); err != nil {
		return fmt.Errorf("writing shutdown message: %w", err)
	}
	return nil
}
