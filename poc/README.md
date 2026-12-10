# Allium POC

A proof-of-concept Allium controller for a SONiC spine-leaf lab. Its
job is to test the design in `doc/` against real switches and feed
what it learns back into the design. `doc/poc.md` covers the goals,
milestones and architecture in full.

## Quick Start

All `make` commands in this README run from `poc/`, where the
Makefile is.

Allium's settings live in `poc/allium-defaults.conf`: the ports, the
sonic-lab checkout (`~/work/sonic-lab` by default), the controller's
log file. `~/.config/allium.conf` overlays it, and the environment
wins over both. `make help` lists every target.

With a sonic-lab checkout in place:

```sh
make lab-up
```

In about a minute the lab is up and the controller runs in the
background. Its output goes to the log file (`/tmp/allium.log` by
default); follow it with `tail -f`. `make lab-down` stops the
controller and takes the lab down.

Open the web interface at `http://localhost:48080`. The map draws
the network graphically: Devices, Links, live rates and the heat
ramp. The **Networks** tab creates, previews and applies Virtual
Networks, and reports each one's status and drift. See
[Controller](#controller) and `docs/api.md` for the details.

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
| M1: Read the network | Done; lessons in `doc/poc-notes/m1-read-the-network.md`. The SONiC Driver lists Interfaces (#7) and LLDP neighbors (#18), discovery builds Links from them (#8), they are compared with the Intended topology from `topology.yml` (#9), and the API serves the result (#10). |
| M2: Telemetry | Done; lessons in `doc/poc-notes/m2-telemetry.md`. The SONiC Driver reads port counters (#19), the controller polls them per switch and keeps a short history (#29), computes Interface and Link rates (#30), serves them with history (#31), and streams topology and rates as server-sent events (#32). |
| M3: Heat map | Done; lessons in `doc/poc-notes/m3-heatmap.md`. The controller serves a static heat map at its root: the discovered fabric, every Link colored by live utilization from the event stream, click-through details, and the `traffic.sh` / `flap.sh` / `demo.sh` scripts that make it move. |
| M4: Virtual Networks | Done; lessons in `doc/poc-notes/m4-virtual-networks.md`. The page creates and deletes VLANs on a leaf: the controller plans the steps, shows the plan before anything is written, applies one step per second, and verifies what landed against the switch on every pass. See [Virtual Networks](#virtual-networks). |
| M5 | Not started. |

The `allium` binary polls the switches, builds Discovered State,
compares it with intent and serves it over the API. It also polls
counters and serves rates, history and an event stream, serves the
heat map page at its root (see [Heat map](#heat-map)), and — since M4
— writes Virtual Networks to the switches through the same page (see
[Virtual Networks](#virtual-networks)).

## Layout

| Path | Contents |
|---|---|
| `cmd/allium` | Controller binary |
| `docs/api.md` | Northbound API reference |
| `internal/api` | Northbound HTTP/JSON API |
| `internal/poller` | Periodic poll: discovery and diff, published as a snapshot |
| `internal/telemetry` | Counter polling, per Device, with a short history per Interface; Interface and Link rates |
| `internal/model` | Core model, with no SONiC-specific code |
| `internal/driver` | Driver interface |
| `internal/driver/fake` | Fake Driver and YAML test fixtures |
| `internal/driver/sonic` | SONiC Driver (Redis), with recorded test data |
| `internal/driver/drivertest` | Conformance suite every Driver's tests run |
| `internal/discovery` | Discovered State: Links from LLDP, and inconsistent reports |
| `internal/intent` | Intended State from sonic-lab's `topology.yml`, and the diff against Discovered State |
| `internal/labtest` | Helpers for tests against the live lab |
| `internal/redis` | Minimal Redis client, and an in-memory test server |
| `web/` | The heat map: one static page, plain JS, a pinned CDN graph library, embedded in the binary |
| `lab/` | Scripts that wrap sonic-lab and run against it (`make lab-up`, `make topo-up`, `make controller-up`, `make lab-down`, `make topo-down`, `make lab-test`, `traffic.sh`, `flap.sh`, `demo.sh`) |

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
make help       # list the targets
```

Unit tests need no lab.

## Lab

Bring the lab up (`SONIC_LAB` comes from the conf, `~/work/sonic-lab`
by default; export it to point elsewhere):

```sh
make topo-up
```

`make lab-up` runs `topo-up` and then `controller-up`: the lab and
the controller together, the main flow.

`make topo-up`:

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
`make topo-down` removes the lab's containers and volumes.
`make lab-down` stops the controller first, then does this.

`make lab-test` runs the integration tests (`TestLab*`) against the
running lab. It builds the test binaries for Linux and runs them in a
container on the lab network.

`make controller-up` runs the controller against the running lab, in
the background. See [Controller](#controller).

Settings, all optional:

| Variable | Default | Meaning |
|---|---|---|
| `ALLIUM_LAB_NAME` | `allium-lab` | Lab directory under `$SONIC_LAB` |
| `LAB_SPINES` | 2 | Number of spines |
| `LAB_LEAVES` | 4 | Number of leaves |
| `LAB_HOSTS` | 1 | Hosts per leaf |
| `REDIS_FWD_PORT` | 6380 | TCP port for each switch's Redis forwarder |
| `COUNTER_POLL_MS` | 1000 | Port counter poll interval |

Settings resolve from config files, not only the environment:
`poc/allium-defaults.conf` holds the schema and the defaults,
`~/.config/allium.conf` overlays them, and an environment value wins
over both. It covers the controller's port (`ALLIUM_PORT`: one port
serves the API and the UI), the sonic-lab checkout (`SONIC_LAB`), the
controller's log file (`ALLIUM_LOG_FILE`) and the lab's ports. See
`allium-defaults.conf` for the full schema.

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
  run on a machine at a time. `make topo-up` stops with a message if
  another lab holds the names it needs.
* Switch MACs and LLDP chassis IDs change each time the lab is
  recreated.

`doc/poc-notes/m0-sonic-access.md` has the details and evidence.
Issue #15 lists sonic-lab changes that would lift some of these
limits.

## Controller

`make controller-up` runs the controller against the running lab
(`make lab-up` runs it after the lab). It runs in the background:

* Its output goes to the log file, `ALLIUM_LOG_FILE`
  (`/tmp/allium.log` by default); follow it with `tail -f`.
* `make lab-down` stops it, and its container is removed.

It builds the `allium` binary for Linux and runs it in a container,
`allium-controller`, on the lab network, because only that network
can reach the switches. Its settings:

* The switches' Redis addresses come from the running lab.
* The lab's `topology.yml` is the Intended topology.
* The API and the UI are published on the host at
  `http://localhost:48080`. `ALLIUM_PORT` changes the port (see
  `allium-defaults.conf`).
* Controller flags go after the script, for example
  `./lab/controller-up.sh -poll 2s`.

### What it does

The controller only reads. It changes nothing on the switches. Every
poll interval (`-poll`, 5 s by default) it makes one pass:

1. **Learn chassis IDs.** It reads each switch's LLDP chassis ID, so
   it can tell which switch a neighbor report names. It does this on
   every pass, because a recreated switch gets a new chassis ID.
2. **Read the switches.** For each switch, in parallel, it reads the
   Interfaces, with admin and oper state and speed, and the LLDP
   neighbors. It reads them from the switch's Redis databases.
3. **Build Discovered State.** A Link is two Interfaces whose
   neighbor reports agree. Reports that don't agree are kept as
   inconsistencies, such as `one-sided` or `stale`. A switch that
   can't be read is recorded as an error.
4. **Compare with intent.** It compares the discovered switch-to-
   switch Links with `topology.yml`, giving these discrepancies:
   * `down`;
   * `missing`;
   * `miswired`;
   * `unexpected`.

   Host Links are not compared, because hosts don't run LLDP.
5. **Publish.** It replaces the API's data with the new pass all at
   once, so a response never mixes two passes.

The API serves the latest pass:

| Endpoint | Contents |
|---|---|
| `/api/v1/devices` | The switches, and whether each was reachable |
| `/api/v1/devices/{name}` | One switch's Interfaces, their discovered and intended peers, and its problems |
| `/api/v1/links` | Discovered Links, and the neighbor reports that didn't become Links |
| `/api/v1/diff` | Everything wrong: switch errors, inconsistencies and discrepancies |
| `/api/v1/attachments` | Where the fabric's hosts are wired, from the Intended topology |
| `/api/v1/devices/{name}/interfaces/{iface}/history` | One Interface's counter samples, with rates |
| `/api/v1/events` | Server-sent events: the topology after each pass, and Link rates every second |

`/links` and `/devices/{name}` also carry rates (see below).
`docs/api.md` has the details.

Changes show up within a pass or two:

* A Link taken down shows as `down` on the next pass, and LLDP
  reports for it as `stale`.
* An unreachable switch shows in `errors`, and its Links as
  `one-sided`. Each pass then waits out the 5 s Driver timeout twice,
  so passes take about 10 s until the switch is back.
* Right after `make topo-up`, expect `one-sided` reports for up to
  about 30 s while LLDP starts.

### Counters

Separately from the pass, the controller reads each switch's port
counters every `-counter-poll` (1 s by default):

* Each switch is read on its own schedule, so an unreachable switch
  delays only its own samples, not the others' or the topology pass.
* It keeps the last `-history` (5 min by default) of samples per
  Interface, in memory.
* When a switch's reads fail, its samples are marked stale and the
  history stops at the last good sample. The failure and the
  recovery are each logged once.
* It computes rates per Interface (bits, packets, errors and discards
  per second, in and out) over the last `-rate-window` (5 s by
  default), and per Link in each direction, with utilization. See
  `internal/telemetry/rates.go` for how a missed SONiC counter
  refresh and a counter reset are handled. A down Link, or a switch
  with stale samples, has no rates.

The API serves the rates in `/links` and `/devices/{name}`, the
history per Interface, and Link rates on the event stream every
`-event-rates` (1 s by default). To watch the stream:

```sh
curl -N localhost:48080/api/v1/events
```

The controller keeps no state across restarts. That has one sharp
edge worth naming (review round 1, F2): the addresses a create took
from the member ports live only in that memory, so after a restart a
delete can restore nothing — the ports stay as the network left them
— and a fresh create can allocate a VLAN ID the switch still holds.
Recover a stranded switch the way the milestone note describes
(`doc/poc-notes/m4-vlan-check.md`: clear the VLAN keys, restart
vlanmgrd, re-apply the addressing).

To run it elsewhere, `make build` puts `allium` in `bin/`, and
`allium -h` lists the flags. Any host that can reach the switches'
Redis ports can run it.

## Heat map

With the controller running, the heat map is at `http://localhost:48080`
(the same process serves the API under `/api/v1/`). It is one static
page embedded in the binary: plain JS, no build step, and one pinned
CDN library (Cytoscape.js 3.33.1). The map and the heat are read-only;
the Virtual Networks panel is the exception — it plans, previews and
applies writes to the switches (see
[Virtual Networks](#virtual-networks)).

What it shows:

* The discovered fabric, laid out as a spine-leaf: spines across the
  top, leaves below, and each host under the leaf it is wired to.
  Hosts come from `GET /api/v1/attachments` (the Intended topology);
  they are drawn as attachments, with no numbers.
* Every Link's color is its current utilization, updated live from
  `GET /api/v1/events` — no reload, no polling. The edge label is the
  hotter direction's rate with an arrow for which way it runs, and the
  word "both" when both directions move within 2x of each other; the
  edges carry no arrowheads, because a Link is two-way and an arrow on
  every line would only assert one. On a narrow stage (under 520 px)
  the map drops the edge labels: at that width the edge midpoints
  collide, and the status bar plus the detail panel carry the numbers.
  The color scale is relative by default (log, across the Links moving
  right now) with an on-page toggle to absolute (fraction of port
  speed): the moving Links color low to hot, so the quietest Link that
  moves still reads as moving, and only Links that are not moving take
  the quiet color. Links moving within 2× of each other read the same
  warm color: the log rank has no spread to rank on, and the data —
  not noise — sets the color. A Link the diff says is `down`,
  `missing` or `miswired` is drawn as a magenta dashed ghost (off
  the heat ramp) from the
  diff's intended ends, because a Link that is not discovered is not
  in `/links`.
* Two or more parallel Links between the same two Devices are drawn
  as one thicker edge (a bundle), labeled with the summed rate; the
  detail panel shows each member's own rate, so an ECMP imbalance
  across a bundle is visible. `?bundles=0` draws every Link
  separately instead.
* Clicking a Link shows both directions' rates, utilization, and a
  history sparkline from the history endpoint; clicking a Device
  shows its Interfaces and problems. Clicking a host shows its
  attachment and says a host has no counters.

### No lab needed

`make fake-up` runs the same controller against a built-in demo
network: no lab, no docker, one command. The demo fabric has two
flows (one over a two-Link bundle split 70/30), a down Link, and the
hosts — so the map moves, the ghost draws, and the bundle view has
something to show, on any machine:

```sh
make fake-up            # map at http://localhost:48080, nothing else needed
```

Make it move (lab up, controller up):

```sh
lab/traffic.sh host1 host3        # ping stream; reports the Links it crossed (ECMP chooses)
lab/flap.sh leaf2-linux:Ethernet4 # flap one Link through webmesh; an interrupt restores it
lab/demo.sh                       # traffic and a flap together, with before/during/after
```

`demo.sh` is the one-command milestone demo: it brings up the lab and
controller if needed, runs traffic and a flap together, prints the
API's before/during/after, and says where to look.

### What the map cannot show

* **No counters on an unpolled Interface.** An Interface the
  controller has not yet polled shows no rate — the panel says "no
  counters at this end" rather than drawing zero, and an Interface
  with samples but no rate yet says so in the sparkline slot.
* **No data before the first pass.** Before the controller's first
  completed pass the page says "no passes yet — the controller is
  still reading the network"; the API endpoints answer 503 until
  then.
* **Lab gaps.** `docker-sonic-vs` counts every frame as unicast, so
  error/discard and non-unicast splits are not exercised; a counter
  read can be up to one refresh period (1 s) old, so a rate over a
  single interval jumps between 0 and 2× — rates are computed over a
  window. A stuck read is not marked stale until it times out.
* **Hosts carry no counters of their own.** A host runs no LLDP and
  has no counters, so no number on the page comes from a host. The
  host wires do carry heat now (#53): the color is the switch port the
  host plugs into, ranked in the same moving set as the fabric's
  Links. A port with no speed reads no data, never quiet.
* **The color is a display scale.** The relative scale ranks the
  Links moving right now; it is not a utilization measurement and
  changes as the fabric does. The numbers on the map and in the panel
  are always the absolute rates the API reports. Below 5 kb/s a Link
  is at its LLDP/BGP background and is not ranked.


## Virtual Networks

The panel's second mode (the NETWORKS button): create a VLAN-backed
network on one leaf from the map. Pick the member ports by tapping
their hosts, give the network a name, and the controller answers with
its own plan — every step it will write, in the order the switch
enforces. Nothing reaches the switch until you press APPLY, and the
apply is paced at one step per second (this image drops burst writes).
Each step reports ok or its error; a stopped apply leaves the plan's
prefix on the switch and the status says `partially-applied` with the
differences. DELETE asks for the delete plan — the reverse, including
the addresses the create took — and applying it removes the network.
A network whose apply never reached the switch is dropped with a
zero-step plan: there is nothing on it to take down.

The status is verified against the switch on every poll: `applied`,
`partially-applied`, `drifted` (changed by hand — never while an
apply is running), or `failed`. M4 reports drift; it does not repair
it. The member ports' rates in the detail come from the same counters
as the wire colors.

Two things to know before you try it on a lab:

* **State is in memory.** A controller restart forgets the networks
  and the addresses the creates took, so a delete after a restart
  restores nothing and a new create can allocate a VLAN the switch
  still holds. The recovery steps are in
  [Controller](#controller) and `doc/poc-notes/m4-vlan-check.md`.
* **The integration test carries traffic.** `make vn-traffic` (after
  `make controller-up`) creates a network, pings host to host through
  it, and deletes it again, checking the lab is clean after. The
  scenario the milestone ran is recorded in
  `doc/poc-notes/m4-api-lab-run.md`.
