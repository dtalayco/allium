# Allium POC

A proof-of-concept Allium controller for a SONiC spine-leaf lab. Its
job is to test the design in `doc/` against real switches and feed
what it learns back into the design. `doc/poc.md` covers the goals,
milestones and architecture in full.

## Quick Start

Assuming you have the sonic-lab code checked out into `~/work/sonic-lab`,
run these from the repository root:

```sh
export SONIC_LAB=~/work/sonic-lab
cd poc
make lab-up
```

All `make` commands in this README run from `poc/`, where the
Makefile is.

In about a minute, the lab containers will come up. Then run the
controller against the lab:

```sh
make lab-run
curl -s localhost:8080/api/v1/diff
```

The API is described in `docs/api.md`. Stop the controller with
Ctrl-C.

Clean up with `make lab-down`.

## Approach

* **Sample application: a Link heat map.** The controller discovers
  the topology from LLDP, polls Interface counters and shows Link
  utilization live in a browser. That exercises discovery,
  telemetry, the model and the northbound API end to end.
* **Layers.** A northbound HTTP/JSON API sits over a core model
  (Device, Interface, Link, and Intended / Discovered / Operational
  State). Under the model is a Driver interface with one Driver per
  Device.
* **Drivers.** A fake Driver (in memory, loaded from YAML) backs all
  unit tests. The SONiC Driver reads SONiC's Redis databases, through
  a forwarder the lab adds (assumption A2). gNMI is not in the
  `docker-sonic-vs` image, so Redis comes first. A conformance suite
  checks that every Driver meets the same contract.
* **Few assumptions about switches.** Everything the POC needs from a
  switch is listed as an assumption (A1, A2, ...) in
  `doc/poc-notes/m0-sonic-access.md`. Every switch change is in one
  script, `lab/switch-init.sh`. Issue #17 drafts the general question
  as proposal P-27.
* **Working method.** An executor agent and a reviewer agent work
  through GitHub issues one pull request at a time, and a human
  merges. See `CLAUDE.md` and the "Working Method" section of
  `doc/poc.md`.

## Status

| Milestone | State |
|---|---|
| M0: Skeleton | Done: build, CI, model, Driver interface, fake Driver, lab wrapper and SONiC access notes. |
| M1: Read the network | Implemented, lessons not yet written up (#25). The SONiC Driver lists Interfaces (#7) and LLDP neighbors (#18), discovery builds Links from them (#8), they are compared with the Intended topology from `topology.yml` (#9), and the API serves the result (#10). |
| M2–M5 | Not started. SONiC Driver counters are #19. |

The `allium` binary polls the switches, builds Discovered State,
compares it with intent and serves it over the API. There are no
counters or UI yet.

## Layout

| Path | Contents |
|---|---|
| `cmd/allium` | Controller binary |
| `docs/api.md` | Northbound API reference |
| `internal/api` | Northbound HTTP/JSON API |
| `internal/poller` | Periodic poll: discovery and diff, published as a snapshot |
| `internal/model` | Core model, with no SONiC-specific code |
| `internal/driver` | Driver interface |
| `internal/driver/fake` | Fake Driver and YAML test fixtures |
| `internal/driver/sonic` | SONiC Driver (Redis), with recorded test data |
| `internal/driver/drivertest` | Conformance suite every Driver's tests run |
| `internal/discovery` | Discovered State: Links from LLDP, and inconsistent reports |
| `internal/intent` | Intended State from sonic-lab's `topology.yml`, and the diff against Discovered State |
| `internal/labtest` | Helpers for tests against the live lab |
| `internal/redis` | Minimal Redis client, and an in-memory test server |
| `lab/` | Scripts that wrap sonic-lab (`make lab-up`, `make lab-down`, `make lab-test`, `make lab-run`) |

## Dependencies

To build and test:

* Go, at the version in `go.mod`.
* `make`.
* golangci-lint is run with `go run` at a pinned version, so it needs
  no separate install.

For the lab, also:

* A local checkout of
  [mestery/sonic-lab](https://github.com/mestery/sonic-lab), with its
  host requirements met. On macOS that means Docker through Colima,
  Docker Compose v2 (`docker compose`) and the `docker-sonic-vs`
  image. See sonic-lab's README.
* `python3`, used by the lab scripts to read Compose config.
* bash (macOS's bash 3.2 is fine).

## Build and Test

From `poc/`:

```sh
make            # lint, test and build
make test       # go test -race -cover ./...
make lint       # gofmt check, go vet, golangci-lint
make build      # binaries in bin/
make fmt        # gofmt -w
```

Unit tests need no lab.

## Lab

Point `SONIC_LAB` at your sonic-lab checkout and bring the lab up:

```sh
export SONIC_LAB=~/work/sonic-lab
make lab-up
```

`make lab-up`:

1. Generates a 2-spine, 4-leaf lab with one host per leaf into
   `$SONIC_LAB/allium-lab`, using sonic-lab's `tgen`. tgen requires
   the output to be inside the sonic-lab checkout.
2. Writes a `docker-compose.override.yml` there that runs
   `lab/switch-init.sh` in every SONiC container on each boot.
   sonic-lab's own files are not changed.
3. Starts the lab and waits until each switch is up, has counter
   polling enabled and has its Redis forwarder listening.
4. Prints each switch's Redis endpoint and the webmesh URL.

It takes about 40 seconds and is safe to re-run on a running lab.
`make lab-down` removes the lab's containers and volumes.

`make lab-test` runs the integration tests (`TestLab*`) against the
running lab. It builds the test binaries for Linux and runs them in a
container on the lab network.

`make lab-run` runs the controller against the running lab, the same
way. The lab's `topology.yml` is the Intended topology, and the API
is published at `http://localhost:8080` (`ALLIUM_API_PORT` changes
the port). Pass controller flags with
`./lab/lab-run.sh -poll 2s`.

Settings, all optional:

| Variable | Default | Meaning |
|---|---|---|
| `ALLIUM_LAB_NAME` | `allium-lab` | Lab directory under `$SONIC_LAB` |
| `LAB_SPINES` | 2 | Number of spines |
| `LAB_LEAVES` | 4 | Number of leaves |
| `LAB_HOSTS` | 1 | Hosts per leaf |
| `REDIS_FWD_PORT` | 6380 | TCP port for each switch's Redis forwarder |
| `COUNTER_POLL_MS` | 1000 | Port counter poll interval |

### Reaching the switches

The switches' management addresses are on the Docker network
`allium-lab_default`. The macOS host cannot route to it, so anything
that talks to a switch, including the controller, must run as a
container on that network. For example:

```sh
docker run --rm --network allium-lab_default redis:7.4.2-alpine \
    redis-cli -h <switch-ip> -p 6380 -n 4 hget 'PORT|Ethernet0' speed
```

Webmesh, which flaps Links and shapes traffic, is published on the
host at `http://localhost:8092`.

### Limits

* sonic-lab uses fixed container names, so only one sonic-lab lab can
  run on a machine at a time. `make lab-up` stops with a message if
  another lab holds the names it needs.
* Switch MACs and LLDP chassis IDs change each time the lab is
  recreated.

`doc/poc-notes/m0-sonic-access.md` has the details and evidence.
Issue #15 lists sonic-lab changes that would lift some of these
limits.
