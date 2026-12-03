# Northbound API

The controller serves a small, read-only HTTP/JSON API (doc/poc.md,
G-5). It has no authentication, which is enough for the lab.

The data comes from a periodic poll of the Managed Devices (`-poll`,
default 5 s). Each poll is one pass, and every response is from the
latest completed pass:

1. Read every Managed Device's Interfaces and LLDP neighbors.
2. Build Discovered State and Operational State from them.
3. Compare the Discovered Links with the Intended topology
   (`-topology`).

A response never mixes passes, so its parts agree with each other.
Two requests can see different passes.

## Running

```sh
allium -switches "leaf1=172.18.0.8:6380 leaf2=..." \
    -topology topology.yml -listen :8080 -poll 5s
```

| Flag | Default | Meaning |
|---|---|---|
| `-switches` | none | SONiC switches to manage: space-separated `name=host:port`, the port being each switch's Redis |
| `-topology` | none | sonic-lab `topology.yml` to use as the Intended topology |
| `-listen` | `:8080` | Address to serve the API on |
| `-poll` | `5s` | Poll interval |

Without `-topology`, nothing is compared with intent: `/diff` has
`"intended": false` and no discrepancies, and no Link is marked
intended.

Against the lab, `make controller-up` does this in a container on the lab
network and publishes the API at `http://localhost:8080`.

## Conventions

* Every endpoint is `GET` (or `HEAD`). Other methods get 405.
* Responses are JSON, `Content-Type: application/json`.
* Lists are always present, as `[]` when empty, and sorted.
* An Interface is `{"device": "leaf1", "name": "Ethernet0"}`.
* A Link is `{"a": <Interface>, "b": <Interface>}`, with `a` before `b`
  in (device, name) order.
* Every successful response has the pass it is from:

  | Field | Meaning |
  |---|---|
  | `seq` | Pass number, from 1 |
  | `polled_at` | When the pass started (RFC 3339) |

### Errors

Errors have a body of `{"error": "<message>"}`.

| Status | When |
|---|---|
| 404 | Unknown endpoint, or `/devices/{name}` for a Device that is not managed |
| 405 | A method other than GET or HEAD |
| 503 | No pass has completed yet, or the latest pass failed as a whole |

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
  "interfaces": [
    {
      "name": "Ethernet0",
      "admin": "up",
      "oper": "up",
      "speed_bps": 100000000000,
      "peer": {"device": "spine1", "name": "Ethernet0"},
      "intended_peer": {"device": "spine1", "name": "Ethernet0"}
    },
    {
      "name": "Ethernet4",
      "admin": "up",
      "oper": "down",
      "speed_bps": 100000000000,
      "intended_peer": {"device": "spine2", "name": "Ethernet0"}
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
| `inconsistencies` | Those with an end on this Device: its own neighbor reports, and its neighbors' reports that name it |
| `discrepancies` | Those with an end on this Device |

Names sort lexically, so `Ethernet12` comes before `Ethernet4`.

For an unreachable Device, `interfaces` has only the Interfaces its
neighbors name. Their `admin` and `oper` are `""` and their speed is 0.

## `GET /api/v1/links`

The discovered topology: every discovered Link, and the neighbor
reports that did not become Links.

```json
{
  "seq": 12,
  "polled_at": "2026-12-02T10:00:00Z",
  "links": [
    {
      "a": {"device": "leaf1", "name": "Ethernet0"},
      "b": {"device": "spine1", "name": "Ethernet0"},
      "intended": true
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
| `inconsistencies` | Sorted by `local`, then `kind` |
| `local` | The Interface whose neighbor report this is |
| `remote` | The far end that report names; `device` is `""` for `unknown-device` |
| `remote_chassis_id` | The remote chassis ID, if the Driver gives one |

A one-sided Link is in `links` and has a `one-sided` inconsistency.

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

## Not yet

These come in later milestones:

* counters and Link utilization (M2, #19);
* an event stream (M2);
* history.

Until the event stream exists, clients poll.
