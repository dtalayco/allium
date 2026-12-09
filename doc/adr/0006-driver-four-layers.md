# 0006: The Driver's four layers: model, instantiation, access, management

- Status: Proposed
- Date: 2026-12-09
- Deciders: drafted from the owner's observation while reviewing
  #71: the managed-host questions resolve better once the driver
  concept is decomposed into layers

## Context

The POC's Driver bundles four things into one package: the model
binding (which Device type), the instantiation (which interfaces the
instance has), the access method (how the controller reaches it) and
the management model (what the controller may do on it). The bundling
shows: the SONiC driver hard-wires Redis as its connection, the POC
moves hosts with lab scripts over `docker exec`, and ADR-0002 calls a
Device RO until a Driver can control it without saying what RO is.

The owner's observation, reviewing #71: there are multiple layers
here — an abstract device model (Generic Linux), an instantiation
(which indicates the known physical interfaces), an access method
(`docker exec` for containers or ssh to root, both with the same
capabilities, versus gNMI or a connection to an unprivileged user),
and a management model, where RO is just a special case of the
spectrum of what functions the controller can execute on the target.

The evidence separates the layers. A host container and a switch both
have a model type, an interface inventory, an access method and a
management spectrum; the switch's access can be Redis, gNMI or ssh
without changing what Allium exercises, and a host's access can be a
root shell today or an agent tomorrow without changing its model.

## Decision

The Driver seam has four separable layers. A Driver implementation
binds them per Device type; the core and the model keep them apart.

1. **Model.** What the Device is in Allium's abstraction: a strongly
   typed type with no strict hierarchy (Generic Linux, SONiC switch,
   DPU, appliance). Deployers define type relationships
   (`background.md`, "Devices and Interfaces").
2. **Instantiation.** The concrete Device record: its known
   interfaces, physical and logical, with addresses and state.
   Populated by discovery or by Intended attachments, with the source
   recorded per field.
3. **Access.** How the controller reaches the instance: `docker exec`,
   ssh root, ssh unprivileged, gNMI, Redis, the Allium agent. Each
   access method carries a capability envelope: the functions
   physically reachable at all.
4. **Management.** The spectrum of functions the controller executes
   on the target: read-only inspection at one end, step-based
   configuration in the middle, full control at the far end. RO is
   the bottom special case, not a property of the Device.

Three rules go with the layers:

- **The function set is an intersection.** The functions Allium may
  execute on a Device are: device traits (ADR-0004), intersected with
  the access envelope (layer 3), intersected with the exercised
  management model (layer 4).
- **Unavailable has three reasons.** A Driver reports why an
  operation is unavailable: the trait is absent, the function is
  outside the access envelope, or it is below the exercised management
  rung. `ErrUnsupported` alone conflates the three.
- **Access choice is contained to layer 3.** P-11 (southbound), P-12
  (packaging) and retiring assumption A2 change layer 3 without
  touching model, instantiation or management.

The Allium agent (#61) is an access method that narrows the envelope
and declares the management rung set as an allow-list. Unprivileged
ssh is the same shape without an agent. The agent is therefore not
merely a transport swap: it moves layer 3 and layer 4 together.

## Schemas: typing, extensibility and portability

The owner's review of #71 raised where and how schemas come into
play, and the complexity they push upward when typing outruns its
use. The discussion settled four points, recorded here so the layers
are not implemented with the wrong schema discipline.

**A schema earns its complexity where something consumes it.** Typed
keys pay for themselves when a check runs, a compiler plans, or a
reconciler compares field by field. Where there is no consumer,
typing is ceremony, and ceremony is a chore with questionable
returns. The POC lived this: the vnet model is typed because preview,
apply and verification consume every field, while `topology.yml` and
`addressing.txt` stayed loose free-form because humans author them and
scripts parse them. The rule that follows: name the consumer before
typing a schema key.

**Schemas attach per layer, not per type.** The model layer carries a
small fixed-core schema: interfaces with admin state, oper state and
counters, links, and addresses; `background.md` already sketches it.
The instantiation layer carries a loose tail of practical detail that
discovery owns: MTU, speed, VLAN membership, LLDP names. The access
layer carries envelope descriptions; a gNMI schema is a schema on the
access side. The management layer carries the rung vocabulary from
traits, not a schema. A full schema per device type was considered and
rejected: every type would need a definition, which is P-22's
administrivia warning reappearing at the schema level. Types
contribute tails, and traits carry type-level capability statements.

**Model schemas grow only on demand; instance tails grow free.** The
evolution from model to instance must not couple the two. Practical
detail discovered on a device lands in the instantiation tail and
never forces the model schema to grow, or the model accretes every
field any device happens to have. The model schema grows only when a
consumer demands a field: a check that cannot run, a compile step that
cannot plan, a reconciliation that cannot compare.

**The question is whether and how Allium can reason about networks.**
The Thesis's jobs, anticipating, detecting and responding to emergent
behavior and verifying consistency, all consume schemas: composition
checks consume the model core, drift consumes intended versus observed
field by field, admission consumes assumptions, and the compiler
consumes intent. The practical side of reasoning is portable driver
code. A driver is portable when it speaks the layer contracts: the
model core schema, the instantiation tail convention, the access
envelope and the management rungs. A driver that drags its own fully
typed device schema does not travel; the next device type gets its own
schema and the reasoning machinery stops spanning devices. With
per-layer schemas a new device type is a tail plus trait statements,
and the checks, the compiler and the reconciler keep working against
the fixed core. Portability is what lets one set of reasoning
machinery serve every Device.

## Consequences

- ADR-0002's lifecycle reads against layer 4: "managed" means the
  management model is above the read-only rung, and RO is that rung.
- ADR-0003's connection interface is layer 3, and its step-based
  writes are layer 4's exercise mechanism.
- ADR-0004's traits are device capability. They intersect with the
  access envelope rather than replacing it: a trait absent means the
  Device cannot, an access that cannot reach the function is an
  envelope limit.
- #58's host-side preview can state the envelope: root shell means
  address writes are permitted; with the agent, the allow-list only.
  (Requirements R-029, R-041.)
- #60 implements a Driver that binds all four layers for Generic
  Linux hosts: instantiation from attachments and the connection's
  reads, management rungs from traits, access as the root shell
  first.
- R-026's `ErrUnsupported` gains the three-way reason; the
  requirements stay consistent as written.
- Before typing a schema key, name its consumer. Typing without a
  consumer is ceremony, and the layers do not do it.
- A new device type is a tail plus trait statements, not a new schema.
  The reasoning machinery keeps working against the fixed core, which
  is what makes driver code portable.

## Pointers

- The owner's observation on the #71 review, 2026-12-09
- ADR-0002 (hosts are Managed Devices), ADR-0003 (connection
  interface), ADR-0004 (capability traits)
- P-11, P-12, #58, #60, #61
- The schema discussion in the #71 review, 2026-12-09
- P-22 (the administrivia warning, at the schema level)
- `model/overview.md` (Phase 3) will carry the schema detail this
  section settles
- `background.md`, "Devices and Interfaces" (strongly typed, no
  strict hierarchy)