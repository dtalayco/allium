# M4: Virtual Networks

*Lessons from M4 (the first write path: a Virtual Network as Intended
State, planned, previewed, applied, verified), 2026-12-07. Lab: the
same 2-spine, 4-leaf sonic-lab, two hosts per leaf (`make topo-up`),
the controller at `http://localhost:8080`. The switch-level findings
live in `m4-vlan-check.md` and its addendum; this note is about what
the milestone taught the model and the plan.*

## Summary

M4 works end to end:

* A **Virtual Network** is Intended State: a name, a VLAN ID on one
  Device, host-facing member ports, an optional gateway. The controller
  computes the per-Device changes (`internal/vnet`), shows them as a
  plan, and writes them only when asked — create stores the intent and
  returns the plan; a separate apply writes it.
* **Apply is paced, one second per step.** The lab image's vlanmgrd
  silently drops member events written in a burst; the pacing is not a
  safety margin, it is what makes the write land (the addendum proves
  it at 1 s and 2 s, and the failures without it).
* **Verification is per pass, never a repair.** Every topology pass
  reads the switch back (CONFIG_DB keys and APPL_DB propagation) and
  reports pending / applied / partially-applied / drifted / failed with
  the differences named. The controller describes; it does not fix.
* **Delete restores.** The create records the addresses it took
  (`VirtualNetwork.Taken`); the delete plan puts them back, bare keys
  and all, because a port without its bare `INTERFACE|<port>` key is
  not a router port and the add-member guard would refuse the next
  create.
* The **API** (`internal/api/vnet.go`, `poc/docs/api.md`) serves the
  five endpoints and publishes `vnet` events on the stream; the **UI**
  (the panel's second mode) picks member ports by clicking host-facing
  nodes on the map, previews the plan in the controller's own words,
  applies, and rings the members on the map.
* The **lab scripts** close the loop: `vn-readdress.sh` moves hosts
  into and back out of the network's subnet, idempotent both ways;
  `vn-traffic.sh` (`make vn-traffic`) is the integration test — two
  hosts on the leaf reach each other over the VLAN, a host on another
  leaf keeps its lab addressing and reaches the subnet only as routed
  traffic. Two consecutive runs pass with the lab clean afterwards.
* The **attachment wires carry heat** (#53): the switch ports' counters
  color the host-facing wires in the same moving set as the fabric, so
  the first and last hop of a flow stops being cold.

## Ordering and partial failure (P-14)

P-14 — ordering and dependencies — predicted the shape of this
milestone's hardest part, and the switch confirmed it at the door:

* SONiC refuses to add a port that carries an IP address to a VLAN.
  The plan's order is therefore the switch's order: remove the member
  ports' addresses first, create the VLAN, add the members, add the
  gateway last. The driver's add-member guard refuses the reverse
  mistake while a routed port stands (bare key or prefixed address),
  so a plan that violates the order fails loudly at the step instead
  of half-landing.
* **Partial failure leaves a describable state, and that is the
  recovery.** Apply stops at the first failed step and reports which
  steps landed; verification then names the leftover: a stopped apply
  whose remainder is the plan's prefix is *partially-applied*, anything
  else is *failed*. The controller never rolls back (M4 non-goal); it
  reports, and the pending plan stays pending, ready to retry or to be
  deleted. `Taken` is what makes the retry honest: the delete plan
  restores exactly the addresses the create removed, no more.
* The image punishes deletes of state that never landed: deleting a
  member the kernel bridge never saw jams vlanmgrd's retry loop until
  it restarts, dropping every later VLAN event. Two consequences
  shipped: the driver lets the bridge settle before deletes, and
  `lab-test.sh` pre-cleans VLAN state before every run so a failed run
  cannot poison the next one.
* The lesson worth keeping: **on this platform the write path is part
  of the plan.** Ordering, pacing and settle waits belong in the plan
  package and the driver, not in the caller's hope.

## What the model needs

`doc/model/composition.md` sorts properties into local properties
(one Device), link contracts (two Devices, agreed both ends) and
overlays. M4's place in that sort:

* **A Virtual Network is a local property.** Everything in it — VLAN,
  members, gateway — lives on one Device. The model says so in one
  line (`Members` all on `Device`), and validation enforces it.
* **A network spanning leaves is a link contract, not a bigger local
  property.** M6's VN across leaves would need the VLAN agreed on both
  leaves and the trunk between them modeled as a contract with both
  ends stating it — like a Bundle, but for membership. Growing the
  local property to "members on many Devices" would lose exactly the
  agreement check that makes contracts worth having.
* **An overlay VN (VXLAN/EVPN style) is a third thing again**: the
  fabric stops carrying the membership and the edges carry it. The
  model would need an overlay level above links, and the lab has no
  such protocol today; noting it here so M6 does not mistake one for
  the other.
* What the model lacks today, named so the next milestone can price
  it: hosts are not Devices (so re-addressing lives in a lab script,
  and `Taken` is the only memory of the ports' prior state); the VLAN
  allocator is per-Device with no cluster-wide view, so two leaves can
  hand out the same ID to unrelated networks; there is no QoS/PFC
  anywhere (M4 non-goal, M6 territory).

## What managing hosts would take (S-3, P-03)

Hosts are today the lab's Intended topology: `/attachments` lists who
is wired where, the map draws the wires, and nothing else. M4 worked
around that honestly — the plan takes the switch side of a host
connection, and `vn-readdress.sh` does the host side outside the
controller. The workaround shows exactly what S-3 (a host Driver)
would buy:

* **Re-addressing becomes a plan step**, not a script: the create
  plan's `remove-address` and the delete plan's `restore-address`
  would carry the host's new address too, in the same preview, and
  `Taken` would stop being the only memory — the host Driver reads the
  host's addresses back, so verification could verify them.
* **The integration test loses its split brain**: today
  `vn-traffic.sh` asserts the switch side in Go and the host side in
  shell; with hosts as Devices both halves are the same plan and the
  same read-back.
* P-03's alternatives still stand: the host Driver is option 1 (or 2,
  read-only) dressed as a Driver — Linux `ip` and `ethtool` in the
  containers, no agent, no security footprint beyond what the lab
  already grants. M4's experience says the read-only half is where
  most of the value is: seeing the hosts' addresses and counters
  verifies flows end to end without configuring anyone.

## A recommendation for M6

1. **Spanning VNs as link contracts.** Model the trunk between two
   leaves as stating the VLAN agreement; the create plan then spans
   Devices and the verification checks both ends. Do not grow the
   local property.
2. **A cluster-wide VLAN allocator.** One view of the IDs in use, so
   the per-Device allocation M4 ships cannot collide; today's
   allocator starts at 2 per Device and two leaves can repeat an ID.
3. **S-3's host Driver, read-only first.** Addresses and counters
   before configuration: verification of the host half of a flow, and
   the delete plan's restore proven from the host side.
4. **Decide drift repair deliberately.** M4 reports drift and never
   repairs; that is right for a POC, but M6's spanning VNs multiply
   the ways a switch can drift. Either commit to repair-with-preview
   or keep reporting and say so in the docs — the half-measure is the
   expensive one.

## Where each piece lives

| Piece | File |
|---|---|
| Model | `poc/internal/model/vnet.go` |
| Plan + delete restore | `poc/internal/vnet/plan.go` |
| Verification, five statuses | `poc/internal/vnet/verify.go` |
| Store, pending plans, apply record | `poc/internal/vnet/store.go` |
| SONiC write (paced, guarded) | `poc/internal/driver/sonic/apply.go` |
| Read-back for verification | `poc/internal/driver/sonic/read.go` |
| Fake Driver, per-device CONFIG_DB | `poc/internal/driver/fake/network.go` |
| API, events | `poc/internal/api/vnet.go` |
| UI panel, member picking, wire heat | `poc/web/app.js`, `poc/web/util.js` |
| Lab scripts | `poc/lab/vn-readdress.sh`, `poc/lab/vn-traffic.sh` |
| Switch-level findings | `doc/poc-notes/m4-vlan-check.md` (+ addendum) |
| The recorded lab scenario | `doc/poc-notes/m4-api-lab-run.md` |