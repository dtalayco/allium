package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunVersionFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	// A background context never ends, so run must return on its own.
	if err := run(context.Background(), []string{"-version"}, &out, &errOut); err != nil {
		t.Fatalf("run -version: %v", err)
	}
	if got, want := out.String(), "allium "+version+"\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestRunStopsWhenContextDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var out, errOut bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, &out, &errOut) }()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after context was cancelled")
	}
	if !strings.Contains(out.String(), "shutting down") {
		t.Errorf("stdout = %q, want shutdown message", out.String())
	}
}

func TestRunBadArgs(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		wantFlagParse bool // already reported by the FlagSet
	}{
		{"unknown flag", []string{"-nope"}, true},
		{"extra argument", []string{"extra"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := run(context.Background(), tt.args, &out, &errOut)
			if err == nil {
				t.Fatal("run succeeded, want error")
			}
			if got := errors.Is(err, errFlagParse); got != tt.wantFlagParse {
				t.Errorf("errors.Is(err, errFlagParse) = %v, want %v (err = %v)", got, tt.wantFlagParse, err)
			}
		})
	}
}

func TestRunHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	err := run(context.Background(), []string{"-h"}, &out, &errOut)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("run -h: err = %v, want flag.ErrHelp", err)
	}
}

// TestBinaryExitsOnSignal builds the binary, sends it SIGINT or
// SIGTERM, and checks that it exits with status 0.
func TestBinaryExitsOnSignal(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary; skipped in -short mode")
	}
	if runtime.GOOS == "windows" {
		t.Skip("signals cannot be sent this way on Windows")
	}

	bin := filepath.Join(t.TempDir(), "allium")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			cmd := exec.Command(bin)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatalf("stdout pipe: %v", err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatalf("start: %v", err)
			}
			t.Cleanup(func() { _ = cmd.Process.Kill() })

			// Wait for the startup line so the signal handler is installed.
			line, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil || !strings.HasPrefix(line, "allium ") {
				t.Fatalf("startup output = %q, err = %v", line, err)
			}

			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatalf("signal: %v", err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("allium exited with error after %v: %v", sig, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("allium did not exit within 10s of %v", sig)
			}
		})
	}
}
