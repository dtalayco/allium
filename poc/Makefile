# Allium POC build. Run from poc/.

GOLANGCI_LINT_VERSION := v2.15.0
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: all build test web-test lint fmt clean topo-up topo-down lab-test controller-up fake-up

all: lint test web-test build

build:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

test:
	go test -race -cover ./...

# The page's shared computation (web/util.js) checked under node,
# plus a syntax check of the page modules. The planted case lives in
# web/util.test.mjs; it must pass wherever the page runs.
web-test:
	node --check web/app.js
	node --check web/util.js
	node web/util.test.mjs

lint:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt needed on:"; echo "$$unformatted"; exit 1; \
	fi
	go vet ./...
	$(GOLANGCI_LINT) run ./...

fmt:
	gofmt -w .

clean:
	rm -rf bin/

# Lab targets need SONIC_LAB set to a checkout of mestery/sonic-lab.
# See lab/topo-up.sh for other settings.
topo-up:
	./lab/topo-up.sh

topo-down:
	./lab/topo-down.sh

# Integration tests against the running lab (make topo-up first).
lab-test:
	./lab/lab-test.sh

# The M4 integration test against the lab: a Virtual Network carries
# traffic end to end, hosts in and back out (make controller-up first;
# the run cleans the lab up even when a check fails).
vn-traffic:
	./lab/vn-traffic.sh

# The reachability matrix (issue #59): Virtual Networks on two
# leaves plus a one-member scene, fifteen measured ping cells, and
# the lab verified back at baseline (make controller-up first; the
# run cleans up even when a cell fails — a failing cell is data for
# doc/poc-notes/m4-vlan-matrix.md, not a stopped run).
vn-matrix:
	./lab/vn-matrix.sh

# Run the controller against the running lab, with its API and UI on
# the conf's ALLIUM_PORT (http://localhost:48080 by default; make
# topo-up first).
controller-up:
	./lab/controller-up.sh

# Run the controller against the built-in demo network: no lab, no
# docker, the map still moves (two flows, one down Link, a bundle with
# a 70/30 split). The API and the UI are on the conf's ALLIUM_PORT
# (http://localhost:48080 by default).
fake-up: build
	./lab/fake-up.sh
