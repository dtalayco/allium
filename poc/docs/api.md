# Northbound API

The controller serves a small HTTP/JSON API (doc/poc.md, G-5). It has
no authentication, which is enough for the lab. M4 added the first
writes: the Virtual Network endpoints below (issue #48).

The data comes from a periodic poll of the Managed Devices (`-poll`,
default 5 s). Each poll is one pass, and every response is from the
latest completed pass:

1. Read every Managed Device's Interfaces and LLDP neighbors.
2. Build Discovered State and Operational State from them.
3. Compare the Discovered Links with the Intended topology
   (`-topology`).

A response never mixes passes, so its parts agree with each other.
Two requests can see different passes.

Counters are polled separately: each Managed Device's every
`-counter-poll` (default 1 s), keeping `-history` of samples (default
5 min). Rates are computed from that history over `-rate-window`
(default 5 s) when a request asks for them, so they are newer than
the pass they are served with. See [Rates](#rates).

## Running

```sh
allium -switches "leaf1=172.18.0.8:6380 leaf2=..." \
    -topology topology.yml -listen :8080 -poll 5s
```

| Flag | Default | Meaning |
|---|---|---|
| `-switches` | none | SONiC switches to manage: space-separated `name=host:port`, the port being each switch's Redis |
| `-topology` | none | sonic-lab `topology.yml` to use as the Intended topology |
| `-listen` | `127.0.0.1:8080` | Address to serve the API on. The default binds loopback only; pass `:8080` to serve every interface |
| `-poll` | `5s` | Poll interval |
| `-counter-poll` | `1s` | Counter poll interval, per switch |
| `-history` | `5m` | Counter history to keep per Interface |
| `-rate-window` | `5s` | Window rates are computed over; between twice `-counter-poll` and `-history` |
| `-event-rates` | `-counter-poll` | Interval between `rates` events on the event stream; at least `-counter-poll` |

Without `-topology`, nothing is compared with intent: `/diff` has
`"intended": false` and no discrepancies, and no Link is marked
intended.

Against the lab, `make controller-up` does this in a container on the
lab network, in the background, and publishes the API and the UI at
`http://localhost:48080`. Its output goes to `ALLIUM_LOG_FILE`.
`ALLIUM_PORT` (see `allium-defaults.conf`) changes the port.

## Conventions

* Every endpoint is `GET` (or `HEAD`), except the Virtual Network
  writes below. Other methods get 405.
* Responses are JSON, `Content-Type: application/json`, except the
  event stream.
* Times are RFC 3339, in UTC.
* Lists are always present, as `[]` when empty, and sorted.
* An Interface is `{"device": "leaf1", "name": "Ethernet0"}`.
* A Link is `{"a": <Interface>, "b": <Interface>}`, with `a` before `b`
  in (device, name) order.
* Every successful response has the pass it is from, except
  `/attachments`, which serves the static Intended topology:

  | Field | Meaning |
  |---|---|
  | `seq` | Pass number, from 1 |
  | `polled_at` | When the pass started (RFC 3339) |

* A response with rates also has `rates_at`: when the rates were
  computed. It is separate from `polled_at`.

### Errors

Errors have a body of `{"error": "<message>"}`.

| Status | When |
|---|---|
| 400 | A bad query parameter, such as a `since` that is not RFC 3339, or a Virtual Network the intent refuses |
| 404 | Unknown endpoint, a Device that is not managed, or an Interface it does not have |
| 405 | A method other than GET or HEAD |
| 409 | A Virtual Network name that already exists, or an apply with nothing pending or one already running |
| 502 | A Device could not be read or written for a create or an apply |
| 503 | No pass has completed yet, the latest pass failed as a whole, or there is no Driver for a Virtual Network's Device |

An unreachable Device does not make a pass fail. It is reported in
`/devices` and `/diff`.

## What can be wrong, and where it shows

There are three kinds of problem. `/diff` reports all three.

* **Device errors.** A Managed Device could not be read in this pass,
  for example because it is unreachable. Its neighbors still report
  its Links over LLDP, so those Links stay in Discovered State, as
  one-sided. **An unreachable Device does not by itself cause a
  discrepancy.** Look at `errors`.
* **Inconsistencies.** A neighbor report that did not agree with the
  rest of what was reported. Kinds:
  * `one-sided`;
  * `mismatched`;
  * `stale`;
  * `unknown-device`;
  * `unknown-interface`;
  * `conflict`.

  The rules are in the package doc of `internal/discovery`.
  `one-sided` is normal for a few seconds after a Link comes up, and
  suspect if it lasts.
* **Discrepancies.** A difference between the Intended Links and the
  Discovered Links. Kinds:

  | Kind | Meaning |
  |---|---|
  | `down` | Intended, not discovered, and an end is oper down |
  | `missing` | Intended, not discovered, and neither end is known to be down or on another Link |
  | `miswired` | Intended, but an end is on a different discovered Link |
  | `unexpected` | Discovered, not intended, and not already reported as miswired |

  Only Links with both ends on Managed Devices are compared. In
  sonic-lab, the host Links are not compared, because hosts do not
  run LLDP.

## `GET /api/v1/devices`

The inventory: every Managed Device, sorted by name.

```json
{
  "seq": 12,
  "polled_at": "2026-12-02T10:00:00Z",
  "devices": [
    {
      "name": "leaf1",
      "reachable": true,
      "interface_count": 32,
      "link_count": 2
    },
    {
      "name": "leaf2",
      "reachable": false,
      "error": "collecting from leaf2: sonic leaf2: interfaces: device unreachable: ...",
      "interface_count": 2,
      "link_count": 2
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `reachable` | Whether the Device could be read in this pass |
| `error` | Why not, if not |
| `interface_count` | Interfaces in Discovered State |
| `link_count` | Discovered Links with an end on the Device |

For an unreachable Device, the counts cover only what its neighbors
report: their one-sided Links to it, and the Interfaces those Links
name.

## `GET /api/v1/devices/{name}`

One Managed Device. It has the same fields as in `/devices`, plus the
following:

```json
{
  "seq": 12,
  "polled_at": "2026-12-02T10:00:00Z",
  "name": "leaf1",
  "reachable": true,
  "interface_count": 32,
  "link_count": 1,
  "rates_at": "2026-12-02T10:00:03.2Z",
  "counters": {
    "polled": true,
    "stale": false,
    "last_sample": "2026-12-02T10:00:03Z",
    "last_attempt": "2026-12-02T10:00:03.01Z"
  },
  "interfaces": [
    {
      "name": "Ethernet0",
      "admin": "up",
      "oper": "up",
      "speed_bps": 100000000000,
      "peer": {"device": "spine1", "name": "Ethernet0"},
      "intended_peer": {"device": "spine1", "name": "Ethernet0"},
      "rates": {
        "in_bps": 958000,
        "out_bps": 958400,
        "in_pps": 10,
        "out_pps": 10,
        "in_errors_per_sec": 0,
        "out_errors_per_sec": 0,
        "in_discards_per_sec": 0,
        "out_discards_per_sec": 0,
        "from": "2026-12-02T09:59:58Z",
        "to": "2026-12-02T10:00:03Z"
      }
    },
    {
      "name": "Ethernet4",
      "admin": "up",
      "oper": "down",
      "speed_bps": 100000000000,
      "intended_peer": {"device": "spine2", "name": "Ethernet0"},
      "rates": {"in_bps": 0, "...": "..."}
    }
  ],
  "inconsistencies": [],
  "discrepancies": [
    {
      "kind": "down",
      "intended": {
        "a": {"device": "leaf1", "name": "Ethernet4"},
        "b": {"device": "spine2", "name": "Ethernet0"}
      },
      "detail": "leaf1:Ethernet4 oper down"
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `interfaces` | The Device's Interfaces, sorted by name |
| `admin`, `oper` | `up`, `down`, or `""` if unknown |
| `speed_bps` | Speed in bits per second, 0 if unknown |
| `peer` | Far end of the Interface's discovered Link, if any |
| `intended_peer` | Far end of its Intended Link, if any |
| `rates` | The Interface's rates (see [Rates](#rates)), or `null` if it has none |
| `rates_at` | When the rates were computed |
| `counters` | The Device's counter polling, below |
| `inconsistencies` | Those with an end on this Device: its own neighbor reports, and its neighbors' reports that name it |
| `discrepancies` | Those with an end on this Device |

Names sort lexically, so `Ethernet12` comes before `Ethernet4`.

For an unreachable Device, `interfaces` has only the Interfaces its
neighbors name. Their `admin` and `oper` are `""` and their speed is 0.

`counters` is the state of the Device's counter polling:

| Field | Meaning |
|---|---|
| `polled` | Whether its counters are polled |
| `stale` | The latest read failed, or none has succeeded yet. Its Interfaces then have no rates |
| `error` | Why the latest read failed, if it did |
| `last_sample` | When the last successful read was taken; absent before one |
| `last_attempt` | When the latest read finished; absent before one |

Counter reads and topology passes fail separately, so `reachable` and
`stale` can differ for a few seconds.

## `GET /api/v1/links`

The discovered topology: every discovered Link, and the neighbor
reports that did not become Links.

```json
{
  "seq": 12,
  "polled_at": "2026-12-02T10:00:00Z",
  "rates_at": "2026-12-02T10:00:03.2Z",
  "links": [
    {
      "a": {"device": "leaf1", "name": "Ethernet0"},
      "b": {"device": "spine1", "name": "Ethernet0"},
      "intended": true,
      "a_to_b": {
        "from": {"device": "leaf1", "name": "Ethernet0"},
        "to": {"device": "spine1", "name": "Ethernet0"},
        "sent": {"bps": 958400, "pps": 10, "utilization": 9.584e-06},
        "received": {"bps": 958000, "pps": 10, "utilization": 9.58e-06}
      },
      "b_to_a": {
        "from": {"device": "spine1", "name": "Ethernet0"},
        "to": {"device": "leaf1", "name": "Ethernet0"},
        "sent": {"bps": 1200, "pps": 0.2, "utilization": 1.2e-08},
        "received": null
      }
    }
  ],
  "inconsistencies": [
    {
      "kind": "one-sided",
      "local": {"device": "spine2", "name": "Ethernet0"},
      "remote": {"device": "leaf1", "name": "Ethernet4"},
      "remote_chassis_id": "52:54:00:12:34:56",
      "detail": "leaf1 did not report"
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `links` | Sorted by `a`, then `b` |
| `intended` | Whether the Link is in the Intended topology |
| `a_to_b`, `b_to_a` | The traffic in each direction, as each end counts it |
| `sent` | As `from` counts it (its out counters), or `null` |
| `received` | As `to` counts it (its in counters), or `null` |
| `bps`, `pps` | Bits and packets per second over the rate window |
| `utilization` | `bps` / that end's `speed_bps`; `null` if the speed is unknown |
| `rates_at` | When the rates were computed |
| `inconsistencies` | Sorted by `local`, then `kind` |
| `local` | The Interface whose neighbor report this is |
| `remote` | The far end that report names; `device` is `""` for `unknown-device` |
| `remote_chassis_id` | The remote chassis ID, if the Driver gives one |

A one-sided Link is in `links` and has a `one-sided` inconsistency.

`sent` and `received` should agree within the rate window. Each is
`null` if that end has no rates: it is on a Device whose counters are
not polled, such as a host, or stale, or it has no samples yet. If
either end is oper down, the Link has no rates, and all four are
`null`.

## `GET /api/v1/devices/{name}/interfaces/{iface}/history`

An Interface's counter history: the raw samples held (`-history`),
oldest first, each with the rates over the window that ends at it.

| Parameter | Meaning |
|---|---|
| `since` | Optional RFC 3339 time. Only samples taken after it are returned |

To follow the history, pass the `time` of the newest sample you have
as `since`. URL-encode it: times are in UTC (`Z`), but an RFC 3339
offset such as `+01:00` has a `+`, which a query decodes as a space.

```json
{
  "seq": 12,
  "polled_at": "2026-12-02T10:00:00Z",
  "rates_at": "2026-12-02T10:00:03.2Z",
  "interface": {"device": "leaf1", "name": "Ethernet0"},
  "counters": {"polled": true, "stale": false, "last_sample": "...", "last_attempt": "..."},
  "samples": [
    {
      "in_octets": 1000,
      "out_octets": 2000,
      "in_packets": 10,
      "out_packets": 20,
      "in_errors": 0,
      "out_errors": 0,
      "in_discards": 0,
      "out_discards": 0,
      "time": "2026-12-02T09:55:03Z",
      "rates": null
    },
    {
      "in_octets": 120750,
      "out_octets": 121800,
      "...": "...",
      "time": "2026-12-02T09:55:04Z",
      "rates": {"in_bps": 958000, "...": "...", "from": "...", "to": "..."}
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `counters` | As in `/devices/{name}`. While `stale`, the samples stop at `last_sample` |
| `samples` | Counter values, as read, and the `time` they were read |
| `rates` | The rates as of that sample (see [Rates](#rates)); `null` for the first sample and the first after a reset |

The Interface must be in the latest pass or have samples; otherwise
the response is 404. An Interface in the pass with no samples yet has
`"samples": []`.

## Rates

Rates are computed from the counter history, over the rate window
(`-rate-window`), when a request asks for them:

* **Units.** `*_bps` counts bits, from octets. `*_pps` counts
  packets. Errors and discards are per second.
* **`from` and `to`** are the times of the two samples the rates are
  between. SONiC refreshes its counters about once a second and
  records no time, so a read that misses a refresh repeats the values
  before it. Each end of the window moves back to the first sample
  with its values, by up to 1.5 s, so that such a read does not make
  the rate jump. On an idle Interface `to` can therefore be a second
  or so before `rates_at`.
* **Resets.** A counter lower than in the sample before is a reset
  (port recreated, counter wrap, Device restart). The window never
  spans one: right after a reset there is no rate, then rates use only
  the samples since.
* **No rate** (`null`) if the Device's counters are stale, if the
  Interface was missing from its latest read, or if there are not two
  samples since the last reset.

The details are in `internal/telemetry`.

## `GET /api/v1/events`

A stream of [server-sent events][sse], so that clients need not poll.
`Content-Type` is `text/event-stream`. A browser reads it with
`EventSource`; `curl -N` shows it.

[sse]: https://html.spec.whatwg.org/multipage/server-sent-events.html

```text
: allium events

id: 41
event: topology
data: {"seq":12,"polled_at":"...","links":{...},"diff":{...}}

id: 42
event: rates
data: {"seq":12,"polled_at":"...","rates_at":"...","links":[...]}
```

| Event | When | `data` |
|---|---|---|
| `topology` | After each topology pass | `seq` and `polled_at`, then `links` and `diff`: the bodies of `/links` and `/diff` for that pass |
| `rates` | Every `-event-rates` (default 1 s) | `seq`, `polled_at` and `rates_at`, and `links`: the Links of the latest pass with their rates, as in `/links` |
| `vnet` | When a Virtual Network's status changes | `time`, `name`, `status` and `diffs`; `status` is `deleted` when an applied delete removes the network |

* **On connect**, the client first gets the current state: the latest
  `topology`, `rates` and `vnet` events, if there are any.
  Then it gets each new event.
* **A failed pass** gives a `topology` event with `error` and no
  `links` or `diff`, where `/links` and `/diff` would return 503.
* **Every event is the whole current state of its type**, never a
  change. So a client that falls behind loses nothing that matters.
  Events for it are **coalesced**: it gets only the latest event of
  each type, and the ones in between are dropped. `id` goes up by one
  for each event sent to anyone, so a gap in `id` shows how many were
  coalesced. A slow client never delays polling or other clients.
* **A client that cannot take an event within 10 s is
  disconnected**: its connection stayed full for that long. An idle
  stream gets a `: keepalive` comment every 15 s.
* Reconnecting needs no `Last-Event-ID`: the client gets the current
  state again.

## `GET /api/v1/diff`

Everything that is wrong: Device errors, inconsistencies, and
discrepancies from intent.

```json
{
  "seq": 12,
  "polled_at": "2026-12-02T10:00:00Z",
  "intended": true,
  "errors": {
    "leaf2": "collecting from leaf2: ...: device unreachable: ..."
  },
  "inconsistencies": [
    {
      "kind": "one-sided",
      "local": {"device": "spine1", "name": "Ethernet4"},
      "remote": {"device": "leaf2", "name": "Ethernet0"},
      "detail": "leaf2 did not report"
    }
  ],
  "discrepancies": [
    {
      "kind": "miswired",
      "intended": {
        "a": {"device": "leaf3", "name": "Ethernet0"},
        "b": {"device": "spine1", "name": "Ethernet8"}
      },
      "discovered": {
        "a": {"device": "leaf3", "name": "Ethernet0"},
        "b": {"device": "spine2", "name": "Ethernet8"}
      },
      "detail": "intended leaf3:Ethernet0--spine1:Ethernet8, but discovered leaf3:Ethernet0--spine2:Ethernet8"
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `intended` | Whether an Intended topology is configured |
| `errors` | Error per Managed Device that could not be read, by name |
| `inconsistencies` | As in `/links` |
| `discrepancies` | Sorted by Link, then kind |
| `intended` (in a discrepancy) | The Intended Link; absent for `unexpected` |
| `discovered` (in a discrepancy) | The discovered Link; for `miswired` and `unexpected` |

A healthy network has `{}` and `[]` for all three:

```json
{"seq": 12, "polled_at": "...", "intended": true,
 "errors": {}, "inconsistencies": [], "discrepancies": []}
```

## `GET /api/v1/attachments`

Where the fabric's hosts are wired. A host is in the Intended topology
but is not Managed: it runs no LLDP, so it is never discovered and has
no counters. This endpoint reports each host and the switch Interface
it is wired to, straight from the Intended topology.

```json
{
  "attachments": [
    {"device": "host1", "via": {"device": "leaf1", "name": "Ethernet8"}},
    {"device": "host2", "via": {"device": "leaf2", "name": "Ethernet8"}}
  ]
}
```

| Field | Meaning |
|---|---|
| `attachments` | One per host in the Intended topology, sorted by host then Interface |
| `device` | The host's name |
| `via` | The switch and Interface the host is wired to |

This is Intent, not discovery: it never changes at runtime, carries no
rates, and is not gated on a poll pass. With no Intended topology it
returns `{"attachments": []}`. It exists so a UI can draw the hosts a
fabric serves without inventing wiring the API does not back.

## Virtual Networks

The POC's first writes (M4, issue #48): VLAN-backed networks on one
Device. The flow is preview first — create stores the Intended State
and returns the plan; nothing reaches a switch until you apply it;
delete returns the reverse plan, and a separate apply removes the
network. These endpoints are not gated on a poll pass.

A Virtual Network:

| Field | Meaning |
|---|---|
| `name` | Its unique name |
| `device` | The one Device it lives on; every member is on it |
| `vlan_id` | VLAN ID, 2..4094. `0` in a create asks for the smallest free one on the Device. VLAN 1 is the bridge's default and the lab image cannot manage it cleanly, so it is refused (`doc/poc-notes/m4-vlan-check.md`, the addendum) |
| `members` | Host-facing Interfaces: no fabric Link, or a Link to a Host |
| `gateway` | The VLAN interface's prefix, optional; it must sit inside 10.0.0.0/8, so the fabric routes to it without extra config |
| `taken` | The addresses the create took from the member ports; the delete puts them back |

The controller reports drift; it does not repair it.

### Statuses

Each network carries a status, re-read from the switch on every poll
pass, with `diffs` listing each way it differs from the intent:

| Status | Meaning |
|---|---|
| `pending` | Created, never applied; the switch holds nothing |
| `applied` | The switch holds exactly the intent, and its running config has taken every member up |
| `partially-applied` | The last apply stopped partway, and the switch holds exactly that prefix of the plan |
| `drifted` | The last apply landed whole, but the switch now differs — someone changed it by hand |
| `failed` | The last apply failed, and the switch is in neither the whole nor the prefix state |

`verify_error` says why the latest verification could not read the
switch; the status then holds from the last one that could.
`apply_error` says why the last apply attempt never reached the
switch; the plan then still waits, ready to retry. A stop partway —
a failed step, or a client that went away mid-apply — is not an
`apply_error`: the apply runs on its own budget, the steps that
landed are recorded in `results` with the failed step last, and the
status reads `partially-applied`.

### `GET /api/v1/virtual-networks`

Every Virtual Network, sorted by name, with its status:

```json
{
  "virtual_networks": [
    {
      "virtual_network": {
        "name": "blue",
        "device": "leaf1",
        "vlan_id": 100,
        "members": [{"device": "leaf1", "name": "Ethernet8"}],
        "gateway": "10.1.100.1/24",
        "taken": [{"iface": {"device": "leaf1", "name": "Ethernet8"}, "prefix": "10.1.1.1/24"}]
      },
      "status": "applied",
      "diffs": []
    }
  ]
}
```

### `POST /api/v1/virtual-networks`

Create. The body is the network, with `vlan_id: 0` to allocate. The
response is 201 with what was stored and the plan waiting for apply:

```json
{
  "virtual_network": {"name": "blue", "device": "leaf1", "vlan_id": 100,
    "members": [{"device": "leaf1", "name": "Ethernet8"}], "gateway": "10.1.100.1/24"},
  "plan": {
    "vn": "blue",
    "device": "leaf1",
    "steps": [
      {"kind": "remove-address", "device": "leaf1", "vlan_id": 100,
       "port": {"device": "leaf1", "name": "Ethernet8"}, "prefix": "10.1.1.1/24"},
      {"kind": "create-vlan", "device": "leaf1", "vlan_id": 100},
      {"kind": "add-member", "device": "leaf1", "vlan_id": 100,
       "port": {"device": "leaf1", "name": "Ethernet8"}},
      {"kind": "add-gateway", "device": "leaf1", "vlan_id": 100, "prefix": "10.1.100.1/24"}
    ]
  }
}
```

The step order is the one the lab check proved
(`doc/poc-notes/m4-vlan-check.md`): a member port's addresses come
off before the port joins a VLAN, because the switch refuses a VLAN
member on a routed port. A create the intent refuses — a member on a
fabric Link, a gateway outside 10.0.0.0/8 or overlapping an address
in use, a VLAN ID already taken on the Device, a member another
network already holds, a member listed twice, a name over 64
characters or carrying `/` — is 400 with the reason, and nothing is
stored. An apply never rolls back: it stops at the first failed step
and the results say what landed. A create whose name or VLAN loses a
race with a concurrent one is 409: the store checks both under one
lock.

The write endpoints (`POST` create, `POST` apply, `DELETE`) refuse a
request whose `Origin` is another site's (403), and the create also
requires `Content-Type: application/json` (415 otherwise): a
cross-site page cannot reach the write path with a simple request.
A non-browser client sends no `Origin` and is unaffected.

### `GET /api/v1/virtual-networks/{name}`

One network: as in the list, plus `plan` (the plan waiting for
apply, or `null`), `pending_delete` (the waiting plan is the delete),
`results` (the last apply's per-step results: each `step`, `ok`, and
`error` when it failed), `apply_error`, `verify_error`, and
`updated_at`. An oversized create body is 413.

### `POST /api/v1/virtual-networks/{name}/apply`

Apply the pending plan through the Device's Driver, in order,
stopping at the first failed step. The response says what landed and
the network's status after the apply's verification:

```json
{
  "removed": false,
  "virtual_network": {"name": "blue", "...": "..."},
  "results": [
    {"step": {"kind": "remove-address", "...": "..."}, "ok": true},
    {"step": {"kind": "add-member", "...": "..."}, "ok": false, "error": "leaf1:Ethernet8 still carries an address, ..."}
  ],
  "status": "partially-applied",
  "diffs": [{"kind": "member", "detail": "member leaf1:Ethernet12 is missing"}]
}
```

When the pending plan was the delete and it landed whole, `removed`
is true and the network is gone from the list. 409 when there is
nothing pending, or an apply is already running; 502 when the Device
could not be reached at all — the plan then still waits.

### `DELETE /api/v1/virtual-networks/{name}`

The delete plan, in the reverse of the create's order: gateway off,
members out, VLAN gone, and the addresses the create took put back.
The network stays in the list, pending its apply, until that apply
lands.

A network whose apply never reached the switch has nothing on it, so
its delete is a plan of zero steps whose apply only drops it from the
list — no switch write for state that never stood. `pending_delete`
on the network says the waiting plan is the delete.

## Not yet

* Writes beyond Virtual Networks — Interface addressing outside a
  VLAN, QoS — come later (G-8). So does repairing drift: M4 reports
  it.
