package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net/http"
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
	go func() { done <- run(ctx, []string{"-listen", "127.0.0.1:0"}, &out, &errOut) }()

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
		{"bad switch", []string{"-switches", "leaf1"}, false},
		{"empty switch address", []string{"-switches", "leaf1="}, false},
		{"duplicate switch", []string{"-switches", "leaf1=a:1 leaf1=b:1"}, false},
		{"missing topology", []string{"-topology", "testdata/nonexistent.yml"}, false},
		{"bad listen address", []string{"-listen", "256.0.0.1:x"}, false},
		{"counter poll too fast", []string{"-counter-poll", "10ms"}, false},
		{"too much history", []string{"-counter-poll", "100ms", "-history", "1h"}, false},
		{"rate window longer than history", []string{"-history", "1m", "-rate-window", "2m"}, false},
		{"rates events faster than counter polls", []string{"-counter-poll", "2s", "-event-rates", "1s"}, false},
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
			cmd := exec.Command(bin, "-listen", "127.0.0.1:0")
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

// TestRunServesAPI starts the controller with no switches and checks
// that the API answers once the first (empty) pass is done.
func TestRunServesAPI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-listen", "127.0.0.1:0", "-poll", "50ms"}, pw, io.Discard)
		_ = pw.Close()
	}()

	// Read the startup lines to find the address, then keep draining
	// stdout so run never blocks writing to it.
	r := bufio.NewReader(pr)
	var addr string
	for addr == "" {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("reading output: %v", err)
		}
		if a, ok := strings.CutPrefix(strings.TrimSpace(line), "allium: serving the API on "); ok {
			addr = a
		}
	}
	go func() { _, _ = io.Copy(io.Discard, r) }()

	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := client.Get("http://" + addr + "/api/v1/devices")
		if err != nil {
			t.Fatalf("GET /api/v1/devices: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			if !strings.Contains(string(body), `"devices": []`) {
				t.Errorf("body = %s, want no devices", body)
			}
			break
		}
		if resp.StatusCode != http.StatusServiceUnavailable || time.Now().After(deadline) {
			t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The counter Collector is wired in: /links says when its rates
	// are from.
	resp, err := client.Get("http://" + addr + "/api/v1/links")
	if err != nil {
		t.Fatalf("GET /api/v1/links: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"rates_at"`) {
		t.Errorf("GET /api/v1/links: status %d, body %s; want 200 with rates_at", resp.StatusCode, body)
	}
	// An open event stream must not hold up shutdown.
	stream, err := http.Get("http://" + addr + "/api/v1/events")
	if err != nil {
		t.Fatalf("GET /api/v1/events: %v", err)
	}
	defer func() { _ = stream.Body.Close() }()
	if line, err := bufio.NewReader(stream.Body).ReadString('\n'); err != nil || !strings.HasPrefix(line, ":") {
		t.Fatalf("event stream: read %q, %v; want a comment", line, err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after context was cancelled")
	}
}
