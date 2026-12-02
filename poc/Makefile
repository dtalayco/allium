# Allium POC build. Run from poc/.

GOLANGCI_LINT_VERSION := v2.15.0
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: all build test lint fmt clean lab-up lab-down lab-test lab-run

all: lint test build

build:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

test:
	go test -race -cover ./...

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
# See lab/lab-up.sh for other settings.
lab-up:
	./lab/lab-up.sh

lab-down:
	./lab/lab-down.sh

# Integration tests against the running lab (make lab-up first).
lab-test:
	./lab/lab-test.sh

# Run the controller against the running lab, with its API on
# http://localhost:8080 (make lab-up first).
lab-run:
	./lab/lab-run.sh
