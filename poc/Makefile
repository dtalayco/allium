# Allium POC build. Run from poc/.

GOLANGCI_LINT_VERSION := v2.15.0
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: all help build test web-test lint fmt clean lab-up topo-up topo-down lab-test vn-traffic vn-matrix controller-up lab-down fake-up

all: lint test web-test build

# The list of targets, one line each. When a target is added or its
# behavior changes, change this list in the same commit.
help:
	@printf '%s\n' \
		"Allium POC targets. Run make from poc/." \
		"" \
		"Lab (needs SONIC_LAB):" \
		"  lab-up         bring up the lab and start the controller, in the background" \
		"  topo-up        bring up the sonic-lab lab" \
		"  controller-up  run the controller against the lab, in the background" \
		"  lab-down       stop the controller container, then take the lab down" \
		"  topo-down      tear the lab down, leaving the generated directory" \
		"  lab-test       run the lab integration tests (TestLab*)" \
		"  vn-traffic     a Virtual Network carries traffic end to end (M4)" \
		"  vn-matrix      the reachability matrix run (issue #59)" \
		"" \
		"No lab needed:" \
		"  fake-up        run the controller against the built-in demo network" \
		"" \
		"Checks:" \
		"  all            lint, test, web-test, build" \
		"  build          build the controller into bin/" \
		"  test           go test -race -cover ./..." \
		"  web-test       node checks of the page's JavaScript" \
		"  lint           gofmt, go vet, golangci-lint" \
		"  fmt            gofmt -w the tree" \
		"  clean          remove bin/" \
		"" \
		"  help           this list"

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

# Lab targets need SONIC_LAB (allium-defaults.conf sets it; export
# overrides). See lab/topo-up.sh for other settings.

# The main interface: the lab up, then the controller in the
# background, its output in ALLIUM_LOG_FILE.
lab-up: topo-up controller-up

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

# Run the controller against the running lab in the background, with
# its API and UI on the conf's ALLIUM_PORT (http://localhost:48080
# by default) and its output in ALLIUM_LOG_FILE. Needs the lab up:
# make lab-up runs both.
controller-up:
	./lab/controller-up.sh

# Stop what the lab flow started: the controller container first (a
# live container holds the lab's network, so it goes before the lab
# comes down), then the lab.
lab-down:
	@if docker ps -q -f name=allium-controller | grep -q .; then \
		echo "Stopping the controller (allium-controller)"; \
		docker stop allium-controller; \
	else \
		echo "No controller container is running"; \
	fi
	./lab/topo-down.sh

# Run the controller against the built-in demo network: no lab, no
# docker, the map still moves (two flows, one down Link, a bundle with
# a 70/30 split). The API and the UI are on the conf's ALLIUM_PORT
# (http://localhost:48080 by default).
fake-up: build
	./lab/fake-up.sh
